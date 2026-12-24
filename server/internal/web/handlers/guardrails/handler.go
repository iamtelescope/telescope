package guardrails

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	guardrailsdomain "github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/web/weblist"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

const maxBodyBytes = 16 * 1024

type Handler struct {
	svc guardrailsdomain.Service
}

func NewHandler(svc guardrailsdomain.Service) *Handler {
	return &Handler{svc: svc}
}

func (h *Handler) RegisterRoutes(r gin.IRouter) {
	r.GET("/ui/v1/connections/:slug/guardrails", h.getConnection)
	r.PATCH("/ui/v1/connections/:slug/guardrails", h.patchConnection)
	r.POST("/ui/v1/connections/:slug/guardrails/unmanage", h.unmanage(guardrailsdomain.ResourceConnection))
	r.GET("/ui/v1/sources/:slug/guardrails", h.getSource)
	r.PATCH("/ui/v1/sources/:slug/guardrails", h.patchSource)
	r.POST("/ui/v1/sources/:slug/guardrails/unmanage", h.unmanage(guardrailsdomain.ResourceSource))
	r.GET("/ui/v1/sources/:slug/quota", h.getQuota)
	r.GET("/ui/v1/guardrails/usage", h.getUsage)
	r.GET("/ui/v1/guardrails", h.getConfigured)
	h.registerOverrideRoutes(r)
	h.registerSystemRoutes(r)
}

func (h *Handler) caller(c *gin.Context) (model.Principal, bool) {
	info, ok := common.UserInfoFromContext(c.Request.Context())
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, response.New().MarkFailedMessage("authentication required"))
		return model.Principal{}, false
	}
	return model.PrincipalFrom(info), true
}

func (h *Handler) fail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, guardrailsdomain.ErrNotFound):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("not found"))
	case errors.Is(err, guardrailsdomain.ErrInsufficientPermissions):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
	case weblist.RespondInvalid(c, err):
	default:
		webresp.Internal(c, err)
	}
}

type rateJSON struct {
	Requests int   `json:"requests"`
	PeriodMS int64 `json:"period_ms"`
}

type limitsJSON struct {
	MaxConcurrent        *int       `json:"max_concurrent"`
	MaxConcurrentPerUser *int       `json:"max_concurrent_per_user"`
	Rate                 *rateJSON  `json:"rate"`
	RatePerUser          *rateJSON  `json:"rate_per_user"`
	TimeoutMS            int64      `json:"timeout_ms"`
	MaxTimeRangeMS       *int64     `json:"max_time_range_ms"`
	MCPLogsMaxRows       *int       `json:"mcp_logs_max_rows"`
	MCPLogsMaxBytes      *int       `json:"mcp_logs_max_bytes"`
	MaxStreams           *int       `json:"max_streams"`
	MaxStreamsPerUser    *int       `json:"max_streams_per_user"`
	MaxStreamBytesPerMin *int       `json:"max_stream_bytes_per_minute"`
	MaxStreamTargets     *int       `json:"max_stream_targets"`
	UpdateTime           *time.Time `json:"update_time,omitempty"`
	Manager              string     `json:"manager,omitempty"`
}

type resourceJSON struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type effectiveCountJSON struct {
	Value int          `json:"value"`
	From  resourceJSON `json:"from"`
}

type effectiveRateJSON struct {
	Value rateJSON     `json:"value"`
	From  resourceJSON `json:"from"`
}

type effectiveDurationJSON struct {
	ValueMS int64        `json:"value_ms"`
	From    resourceJSON `json:"from"`
}

type effectiveCeilingJSON struct {
	Value int           `json:"value"`
	From  *resourceJSON `json:"from"`
}

type effectiveJSON struct {
	MaxConcurrent        *effectiveCountJSON    `json:"max_concurrent"`
	MaxConcurrentPerUser *effectiveCountJSON    `json:"max_concurrent_per_user"`
	Rate                 *effectiveRateJSON     `json:"rate"`
	RatePerUser          *effectiveRateJSON     `json:"rate_per_user"`
	Timeout              effectiveDurationJSON  `json:"timeout"`
	MaxTimeRange         *effectiveDurationJSON `json:"max_time_range"`
	MCPLogsMaxRows       effectiveCeilingJSON   `json:"mcp_logs_max_rows"`
	MCPLogsMaxBytes      effectiveCeilingJSON   `json:"mcp_logs_max_bytes"`
	MaxStreams           *effectiveCountJSON    `json:"max_streams"`
	MaxStreamsPerUser    *effectiveCountJSON    `json:"max_streams_per_user"`
	MaxStreamBytesPerMin *effectiveCountJSON    `json:"max_stream_bytes_per_minute"`
	MaxStreamTargets     *effectiveCountJSON    `json:"max_stream_targets"`
}

type sourceLimitsJSON struct {
	Limits    limitsJSON    `json:"guardrails"`
	Effective effectiveJSON `json:"effective"`
}

type counterJSON struct {
	Resource  resourceJSON `json:"resource"`
	Counter   string       `json:"counter"`
	Used      int          `json:"used"`
	Limit     int          `json:"limit"`
	PeriodMS  *int64       `json:"period_ms"`
	ResetInMS *int64       `json:"reset_in_ms"`
}

type quotaJSON struct {
	TimeoutMS        int64               `json:"timeout_ms"`
	TimeoutFrom      resourceJSON        `json:"timeout_from"`
	MaxTimeRangeMS   *int64              `json:"max_time_range_ms"`
	MaxTimeRangeFrom *resourceJSON       `json:"max_time_range_from"`
	MCPLogsMaxRows   int                 `json:"mcp_logs_max_rows"`
	MCPLogsMaxBytes  int                 `json:"mcp_logs_max_bytes"`
	StreamBytes      *effectiveCountJSON `json:"max_stream_bytes_per_minute"`
	StreamTargets    *effectiveCountJSON `json:"max_stream_targets"`
	Counters         []counterJSON       `json:"counters"`
	Personal         []resourceJSON      `json:"personal"`
}

type subjectJSON struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type usageJSON struct {
	Resource        resourceJSON `json:"resource"`
	Counter         string       `json:"counter"`
	Subject         *subjectJSON `json:"subject"`
	TokenSlugs      []string     `json:"token_slugs"`
	Used            int          `json:"used"`
	Limit           int          `json:"limit"`
	PeriodMS        *int64       `json:"period_ms"`
	OldestStartTime *time.Time   `json:"oldest_start_time"`
	ResetTime       *time.Time   `json:"reset_time"`
	HasOverride     bool         `json:"has_override"`
}

func ms(d time.Duration) int64 { return int64(d / time.Millisecond) }

func msPtr(d *time.Duration) *int64 {
	if d == nil {
		return nil
	}
	v := ms(*d)
	return &v
}

func positiveMS(d time.Duration) *int64 {
	if d <= 0 {
		return nil
	}
	v := ms(d)
	return &v
}

func resourceOut(r guardrailsdomain.Resource) resourceJSON {
	return resourceJSON{Kind: string(r.Kind), Name: r.Name}
}

func resourcePtr(r *guardrailsdomain.Resource) *resourceJSON {
	if r == nil {
		return nil
	}
	out := resourceOut(*r)
	return &out
}

func rateOut(r *guardrailsdomain.Rate) *rateJSON {
	if r == nil {
		return nil
	}
	return &rateJSON{Requests: r.Requests, PeriodMS: ms(r.Period)}
}

func rateIn(r *rateJSON) *guardrailsdomain.Rate {
	if r == nil {
		return nil
	}
	return &guardrailsdomain.Rate{Requests: r.Requests, Period: time.Duration(r.PeriodMS) * time.Millisecond}
}

func limitsOut(l guardrailsdomain.Limits) limitsJSON {
	out := limitsJSON{
		MaxConcurrent:        l.MaxConcurrent,
		MaxConcurrentPerUser: l.MaxConcurrentPerUser,
		Rate:                 rateOut(l.Rate),
		RatePerUser:          rateOut(l.RatePerUser),
		TimeoutMS:            ms(l.Timeout),
		MaxTimeRangeMS:       msPtr(l.MaxTimeRange),
		MCPLogsMaxRows:       l.MCPLogsMaxRows,
		MCPLogsMaxBytes:      l.MCPLogsMaxBytes,
		MaxStreams:           l.MaxStreams,
		MaxStreamsPerUser:    l.MaxStreamsPerUser,
		MaxStreamBytesPerMin: l.MaxStreamBytesPerMin,
		MaxStreamTargets:     l.MaxStreamTargets,
		Manager:              managed.Initial(l.ManagedBy),
	}
	if !l.UpdateTime.IsZero() {
		t := l.UpdateTime
		out.UpdateTime = &t
	}
	return out
}

func limitsIn(b limitsJSON) guardrailsdomain.Limits {
	out := guardrailsdomain.Limits{
		MaxConcurrent:        b.MaxConcurrent,
		MaxConcurrentPerUser: b.MaxConcurrentPerUser,
		Rate:                 rateIn(b.Rate),
		RatePerUser:          rateIn(b.RatePerUser),
		Timeout:              time.Duration(b.TimeoutMS) * time.Millisecond,
		MCPLogsMaxRows:       b.MCPLogsMaxRows,
		MCPLogsMaxBytes:      b.MCPLogsMaxBytes,
		MaxStreams:           b.MaxStreams,
		MaxStreamsPerUser:    b.MaxStreamsPerUser,
		MaxStreamBytesPerMin: b.MaxStreamBytesPerMin,
		MaxStreamTargets:     b.MaxStreamTargets,
	}
	if b.MaxTimeRangeMS != nil {
		d := time.Duration(*b.MaxTimeRangeMS) * time.Millisecond
		out.MaxTimeRange = &d
	}
	return out
}

func countOut(c *guardrailsdomain.EffectiveCount) *effectiveCountJSON {
	if c == nil {
		return nil
	}
	return &effectiveCountJSON{Value: c.Value, From: resourceOut(c.From)}
}

func effectiveOut(e guardrailsdomain.Effective) effectiveJSON {
	count := countOut
	rate := func(r *guardrailsdomain.EffectiveRate) *effectiveRateJSON {
		if r == nil {
			return nil
		}
		return &effectiveRateJSON{Value: *rateOut(&r.Value), From: resourceOut(r.From)}
	}
	out := effectiveJSON{
		MaxConcurrent:        count(e.MaxConcurrent),
		MaxConcurrentPerUser: count(e.MaxConcurrentPerUser),
		Rate:                 rate(e.Rate),
		RatePerUser:          rate(e.RatePerUser),
		Timeout:              effectiveDurationJSON{ValueMS: ms(e.Timeout.Value), From: resourceOut(e.Timeout.From)},
		MCPLogsMaxRows:       effectiveCeilingJSON{Value: e.MCPLogs.MaxRows, From: resourcePtr(e.MCPLogs.MaxRowsFrom)},
		MCPLogsMaxBytes:      effectiveCeilingJSON{Value: e.MCPLogs.MaxBytes, From: resourcePtr(e.MCPLogs.MaxBytesFrom)},
		MaxStreams:           count(e.MaxStreams),
		MaxStreamsPerUser:    count(e.MaxStreamsPerUser),
		MaxStreamBytesPerMin: count(e.MaxStreamBytesPerMin),
		MaxStreamTargets:     count(e.MaxStreamTargets),
	}
	if e.MaxTimeRange != nil {
		out.MaxTimeRange = &effectiveDurationJSON{ValueMS: ms(e.MaxTimeRange.Value), From: resourceOut(e.MaxTimeRange.From)}
	}
	return out
}

func (h *Handler) get(c *gin.Context, kind guardrailsdomain.ResourceKind) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	l, err := h.svc.Get(c.Request.Context(), u, guardrailsdomain.Resource{Kind: kind, Name: c.Param("slug")})
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(limitsOut(l)))
}

func (h *Handler) patch(c *gin.Context, kind guardrailsdomain.ResourceKind) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, maxBodyBytes))
	if err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("cannot read request body"))
		return
	}
	var body limitsJSON
	if err := json.Unmarshal(raw, &body); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body: "+err.Error()))
		return
	}
	l, fieldErrs, err := h.svc.Update(c.Request.Context(), u, guardrailsdomain.Resource{Kind: kind, Name: c.Param("slug")}, limitsIn(body), nil)
	if err != nil {
		h.fail(c, err)
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(limitsOut(l)))
}

func (h *Handler) getConnection(c *gin.Context)   { h.get(c, guardrailsdomain.ResourceConnection) }
func (h *Handler) patchConnection(c *gin.Context) { h.patch(c, guardrailsdomain.ResourceConnection) }
func (h *Handler) patchSource(c *gin.Context)     { h.patch(c, guardrailsdomain.ResourceSource) }

func (h *Handler) getSource(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	l, e, err := h.svc.SourceLimits(c.Request.Context(), u, c.Param("slug"))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(sourceLimitsJSON{Limits: limitsOut(l), Effective: effectiveOut(e)}))
}

func (h *Handler) getQuota(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	q, err := h.svc.Quota(c.Request.Context(), u, c.Param("slug"))
	if err != nil {
		h.fail(c, err)
		return
	}
	out := quotaJSON{
		TimeoutMS:       ms(q.Timeout),
		TimeoutFrom:     resourceOut(q.TimeoutFrom),
		MaxTimeRangeMS:  msPtr(q.MaxTimeRange),
		MCPLogsMaxRows:  q.MCPLogs.MaxRows,
		MCPLogsMaxBytes: q.MCPLogs.MaxBytes,
		StreamBytes:     countOut(q.StreamBytes),
		StreamTargets:   countOut(q.StreamTargets),
		Counters:        make([]counterJSON, 0, len(q.Counters)),
		Personal:        make([]resourceJSON, 0, len(q.Personal)),
	}
	for _, r := range q.Personal {
		out.Personal = append(out.Personal, resourceOut(r))
	}
	if q.MaxTimeRangeFrom != nil {
		r := resourceOut(*q.MaxTimeRangeFrom)
		out.MaxTimeRangeFrom = &r
	}
	for _, qc := range q.Counters {
		cj := counterJSON{Resource: resourceOut(qc.Resource), Counter: string(qc.Counter), Used: qc.Used, Limit: qc.Limit}
		if qc.Period > 0 {
			cj.PeriodMS = positiveMS(qc.Period)
			reset := ms(qc.ResetIn)
			cj.ResetInMS = &reset
		}
		out.Counters = append(out.Counters, cj)
	}
	c.JSON(http.StatusOK, response.New().WithData(out))
}

func (h *Handler) getUsage(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	params, err := weblist.Parse(c)
	if err != nil {
		weblist.RespondInvalid(c, err)
		return
	}
	res, err := h.svc.ListUsage(c.Request.Context(), u, guardrailsdomain.UsageQuery{
		Kind:    guardrailsdomain.ResourceKind(c.Query("kind")),
		Name:    c.Query("name"),
		Subject: c.Query("subject"),
		Search:  params.Search,
		Page:    params.Page,
	})
	if errors.Is(err, guardrailsdomain.ErrInvalidResource) {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("kind must be connection or source"))
		return
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(res, func(us guardrailsdomain.Usage) usageJSON {
		out := usageJSON{
			Resource:        resourceOut(us.Resource),
			Counter:         string(us.Counter),
			TokenSlugs:      us.TokenSlugs,
			Used:            us.Used,
			Limit:           us.Limit,
			PeriodMS:        positiveMS(us.Period),
			OldestStartTime: us.OldestStart,
			ResetTime:       us.ResetTime,
			HasOverride:     us.HasOverride,
		}
		if us.Subject != "" {
			out.Subject = &subjectJSON{Kind: us.SubjectKind, Name: us.Subject}
		}
		return out
	})))
}

type configuredJSON struct {
	Resource resourceJSON `json:"resource"`
	Name     string       `json:"name"`
	Limits   limitsJSON   `json:"guardrails"`
}

func (h *Handler) getConfigured(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	params, err := weblist.Parse(c)
	if err != nil {
		weblist.RespondInvalid(c, err)
		return
	}
	res, err := h.svc.ListLimits(c.Request.Context(), u, guardrailsdomain.LimitsQuery{
		Kind:   guardrailsdomain.ResourceKind(c.Query("kind")),
		Search: params.Search,
		Page:   params.Page,
	})
	if errors.Is(err, guardrailsdomain.ErrInvalidResource) {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("kind must be connection or source"))
		return
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(res, func(cl guardrailsdomain.Configured) configuredJSON {
		return configuredJSON{Resource: resourceOut(cl.Resource), Name: cl.Name, Limits: limitsOut(cl.Limits)}
	})))
}
