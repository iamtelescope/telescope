package sources

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

const (
	maxFetchBodyBytes = 256 * 1024
	readWriteGrace    = 30 * time.Second
)

type readBody struct {
	Columns         string          `json:"columns"`
	Query           string          `json:"query"`
	RawQuery        string          `json:"raw_query"`
	From            json.RawMessage `json:"from"`
	To              json.RawMessage `json:"to"`
	Limit           int             `json:"limit"`
	GroupBy         string          `json:"group_by"`
	ContextColumns  map[string]any  `json:"context_columns"`
	StepFrom        int64           `json:"step_from"`
	StepTo          int64           `json:"step_to"`
	FacetColumns    []string        `json:"facet_columns"`
	FacetLimit      int             `json:"facet_limit"`
	NarrowQuery     string          `json:"narrow_query"`
	FacetKey        *string         `json:"facet_key"`
	FacetSearch     string          `json:"facet_search"`
	FacetSearchMode string          `json:"facet_search_mode"`
	FacetWindows    bool            `json:"facet_windows"`
	FacetAnchor     int64           `json:"facet_anchor"`
	RowFacets       bool            `json:"row_facets"`
	PageToken       string          `json:"page_token"`
	PageSize        int             `json:"page_size"`
}

func (h *Handler) readBody(c *gin.Context) (string, readBody, bool) {
	slug, body, ok := h.readFetchBody(c)
	if !ok {
		return "", readBody{}, false
	}
	if len(body) == 0 {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("empty request body"))
		return "", readBody{}, false
	}
	var b readBody
	if err := json.Unmarshal(body, &b); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body: "+err.Error()))
		return "", readBody{}, false
	}
	return slug, b, true
}

func (h *Handler) readInput(c *gin.Context) (string, sourcesdomain.ReadInput, map[string]string, bool) {
	slug, b, ok := h.readBody(c)
	if !ok {
		return "", sourcesdomain.ReadInput{}, nil, false
	}
	window, timeErrs := sourcesdomain.ParseTimeRange(b.From, b.To, time.Now())
	if b.FacetSearchMode != "" && b.FacetSearchMode != "contains" && b.FacetSearchMode != "like" {
		if timeErrs == nil {
			timeErrs = map[string]string{}
		}
		timeErrs["facet_search_mode"] = `Expected "contains" or "like".`
	}
	var anchor time.Time
	if b.FacetAnchor > 0 {
		anchor = time.UnixMilli(b.FacetAnchor).UTC()
	}
	return slug, sourcesdomain.ReadInput{
		Columns:         b.Columns,
		Query:           b.Query,
		RawQuery:        b.RawQuery,
		Range:           window,
		Limit:           b.Limit,
		GroupBy:         b.GroupBy,
		MaxGroups:       sourcesdomain.MaxHistogramGroups,
		ContextColumns:  b.ContextColumns,
		Step:            sourcesdomain.StepOf(b.StepFrom, b.StepTo),
		FacetColumns:    b.FacetColumns,
		FacetLimit:      b.FacetLimit,
		NarrowQuery:     b.NarrowQuery,
		FacetKey:        b.FacetKey,
		FacetSearch:     b.FacetSearch,
		FacetSearchLike: b.FacetSearchMode == "like",
		AllFacetValues:  true,
		FacetWindows:    b.FacetWindows,
		FacetAnchor:     anchor,
		RowFacets:       b.RowFacets,
	}, timeErrs, true
}

func (h *Handler) postFetchData(c *gin.Context) {
	extendWriteDeadline(c)
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug, in, inputErrs, ok := h.readInput(c)
	if !ok {
		return
	}
	data, fieldErrs, err := h.svc.FetchData(c.Request.Context(), u, slug, in, inputErrs)
	if err != nil && len(data.Windows) > 0 {
		h.writeReadErr(c, err, explorerWindowsView(data.Windows))
		return
	}
	view := explorerView(data)
	view.NextPageToken = firstPageToken(slug, in, data.Next)
	h.writeFetch(c, view, fieldErrs, err)
}

func logQuery(columns, query, rawQuery string, contextColumns map[string]any) *querydomain.LogQuery {
	return &querydomain.LogQuery{Query: query, RawQuery: rawQuery, Columns: &columns, ContextValues: contextColumns}
}

func firstPageToken(slug string, in sourcesdomain.ReadInput, next *sourcesdomain.Position) string {
	if next == nil {
		return ""
	}
	fingerprint := querydomain.Fingerprint(querydomain.PageRequest{
		Source: slug, Query: logQuery(in.Columns, in.Query, in.RawQuery, in.ContextColumns),
	})
	return querydomain.EncodePageToken(&querydomain.Resume{Window: in.Range, Before: next.Before}, fingerprint)
}

func (h *Handler) postFetchDataNext(c *gin.Context) {
	extendWriteDeadline(c)
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug, b, ok := h.readBody(c)
	if !ok {
		return
	}
	query := logQuery(b.Columns, b.Query, b.RawQuery, b.ContextColumns)
	fingerprint := querydomain.Fingerprint(querydomain.PageRequest{Source: slug, Query: query})
	resume, err := querydomain.DecodePageToken(b.PageToken, fingerprint)
	if err != nil {
		h.writeFetch(c, nil, map[string]string{"page_token": err.Error()}, nil)
		return
	}
	page, fieldErrs, err := h.logs.ReadLogs(c.Request.Context(), u, querydomain.LogsRequest{
		Source: slug, Query: query, PageSize: b.PageSize, Resume: resume, WholeRows: true,
	})
	if err != nil || len(fieldErrs) > 0 {
		h.writeFetch(c, nil, fieldErrs, err)
		return
	}
	read := explorerView(page.Read)
	h.writeFetch(c, explorerPage{
		Columns:       read.Columns,
		Rows:          read.Rows,
		Warnings:      read.Warnings,
		Stopped:       read.Stopped,
		NextPageToken: querydomain.EncodePageToken(page.Next, fingerprint),
	}, nil, nil)
}

func (h *Handler) postFetchGraphData(c *gin.Context) {
	extendWriteDeadline(c)
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug, in, inputErrs, ok := h.readInput(c)
	if !ok {
		return
	}
	data, fieldErrs, err := h.svc.FetchGraphData(c.Request.Context(), u, slug, in, inputErrs)
	if err != nil && len(data.Queries) > 0 {
		h.writeReadErr(c, err, explorerQueriesView(data.Queries))
		return
	}
	h.writeFetch(c, explorerGraphView(data, in.Range), fieldErrs, err)
}

func (h *Handler) postAutocomplete(c *gin.Context) {
	extendWriteDeadline(c)
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug, body, ok := h.readFetchBody(c)
	if !ok {
		return
	}
	data, fieldErrs, err := h.svc.Autocomplete(c.Request.Context(), u, slug, body)
	h.writeFetch(c, data, fieldErrs, err)
}

func (h *Handler) postJSONKeys(c *gin.Context) {
	extendWriteDeadline(c)
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug, body, ok := h.readFetchBody(c)
	if !ok {
		return
	}
	data, fieldErrs, err := h.svc.DiscoverJSONKeys(c.Request.Context(), u, slug, body)
	h.writeFetch(c, data, fieldErrs, err)
}

func (h *Handler) postFetchDataAndGraph(c *gin.Context) {
	extendWriteDeadline(c)
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug, in, inputErrs, ok := h.readInput(c)
	if !ok {
		return
	}
	data, fieldErrs, err := h.svc.FetchDataAndGraph(c.Request.Context(), u, slug, in, inputErrs)
	view := explorerDataAndGraph{explorerData: explorerView(data.Read), Graph: explorerGraphView(data.Graph, in.Range)}
	view.NextPageToken = firstPageToken(slug, in, data.Read.Next)
	if data.Facets != nil {
		f := explorerFacetsView(*data.Facets)
		view.Facets = &f
	}
	h.writeFetch(c, view, fieldErrs, err)
}

type scopeValuesBody struct {
	Field    string         `json:"field"`
	Search   string         `json:"search"`
	Selected map[string]any `json:"selected"`
}

func (h *Handler) postScopeValues(c *gin.Context) {
	extendWriteDeadline(c)
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug, body, ok := h.readFetchBody(c)
	if !ok {
		return
	}
	var in scopeValuesBody
	if err := json.Unmarshal(body, &in); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body: "+err.Error()))
		return
	}
	data, fieldErrs, err := h.svc.ScopeValues(c.Request.Context(), u, slug, sourcesdomain.ScopeValuesRequest{
		Field: in.Field, Search: in.Search, Selected: in.Selected,
	})
	h.writeFetch(c, data, fieldErrs, err)
}

func (h *Handler) postContextColumnData(c *gin.Context) {
	extendWriteDeadline(c)
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug, body, ok := h.readFetchBody(c)
	if !ok {
		return
	}
	data, fieldErrs, err := h.svc.GetContextColumnData(c.Request.Context(), u, slug, body)
	if err != nil {
		h.writeFetchErr(c, err)
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}

	c.JSON(http.StatusOK, response.New().WithData(data))
}

func (h *Handler) getContextColumnsData(c *gin.Context) {
	extendWriteDeadline(c)
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug := c.Param("slug")
	if slug == "" {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid slug"))
		return
	}
	data, err := h.svc.GetAllContextColumnsData(c.Request.Context(), u, slug)
	if err != nil {
		h.writeFetchErr(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(data))
}

func (h *Handler) getMetadataStatus(c *gin.Context) {
	extendWriteDeadline(c)
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug := c.Param("slug")
	if slug == "" {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid slug"))
		return
	}
	data, err := h.svc.GetMetadataStatus(c.Request.Context(), u, slug)
	if err != nil {
		h.writeFetchErr(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(data))
}

func (h *Handler) getStatus(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	data, err := h.svc.GetStatus(c.Request.Context(), u, c.Param("slug"))
	if err != nil {
		h.writeFetchErr(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(data))
}

func (h *Handler) readFetchBody(c *gin.Context) (string, []byte, bool) {
	slug := c.Param("slug")
	if slug == "" {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid slug"))
		return "", nil, false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxFetchBodyBytes)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("request body too large or unreadable"))
		return "", nil, false
	}
	return slug, body, true
}

func (h *Handler) writeFetch(c *gin.Context, data any, fieldErrs map[string]string, err error) {
	if err != nil {
		h.writeFetchErr(c, err)
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(data))
}

type limitReached struct {
	Kind         string `json:"kind"`
	Name         string `json:"name"`
	Counter      string `json:"counter"`
	Limit        int    `json:"limit"`
	PeriodMS     int64  `json:"period_ms"`
	RetryAfterMS int64  `json:"retry_after_ms"`
}

func extendWriteDeadline(c *gin.Context) {
	if err := http.NewResponseController(c.Writer).SetWriteDeadline(time.Now().Add(guardrails.MaxTimeout + readWriteGrace)); err != nil {
		slog.Default().LogAttrs(c.Request.Context(), slog.LevelWarn, "cannot extend the write deadline of a read",
			slog.String("path", c.Request.URL.Path), slog.String("error", err.Error()))
	}
}

func (h *Handler) writeFetchErr(c *gin.Context, err error) {
	h.writeReadErr(c, err, nil)
}

func (h *Handler) writeReadErr(c *gin.Context, err error, data any) {
	var quota *guardrails.QuotaError
	if errors.As(err, &quota) {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(quota.Error()).WithData(gin.H{"limit": limitReached{
			Kind:         string(quota.Resource.Kind),
			Name:         quota.Resource.Name,
			Counter:      string(quota.Counter),
			Limit:        quota.Limit,
			PeriodMS:     quota.Period.Milliseconds(),
			RetryAfterMS: quota.RetryAfter.Milliseconds(),
		}}))
		return
	}
	var timeout *guardrails.TimeoutError
	if errors.As(err, &timeout) {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(timeout.Error()).WithData(data))
		return
	}
	if errors.Is(err, sourcesdomain.ErrNotFound) {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(sourcesdomain.NotFoundMessage))
		return
	}
	if errors.Is(err, sourcesdomain.ErrInsufficientPermissions) {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
		return
	}
	if errors.Is(err, sourcesdomain.ErrNotLogs) {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(sourcesdomain.NotLogsMessage))
		return
	}
	var uk *sourcesdomain.UnsupportedKindError
	if errors.As(err, &uk) {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("Unsupported source kind: "+uk.Kind))
		return
	}
	var invalid *querydomain.InvalidQueryError
	if errors.As(err, &invalid) {
		fields := map[string]string{}
		for _, d := range invalid.Diagnostics {
			if _, given := fields[d.Field]; !given {
				fields[d.Field] = d.Message
			}
		}
		c.JSON(http.StatusOK, response.New().MarkInvalid(fields, nil))
		return
	}
	var dsErr *sourcesdomain.DataSourceError
	if errors.As(err, &dsErr) {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(dsErr.Error()).WithData(data))
		return
	}
	webresp.Internal(c, err)
}
