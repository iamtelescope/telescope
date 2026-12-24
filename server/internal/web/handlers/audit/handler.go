package audit

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	domainaudit "github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/auditlog"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/web/weblist"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

type Handler struct {
	svc auditlog.Service
}

func NewHandler(svc auditlog.Service) *Handler {
	return &Handler{svc: svc}
}

func (h *Handler) RegisterRoutes(r gin.IRouter) {
	r.GET("/ui/v1/audit", h.list)
	r.GET("/ui/v1/audit/mine", h.mine)
	r.GET("/ui/v1/audit/schema", h.schema)
	r.GET("/ui/v1/audit/history/:kind/:name", h.history)
}

func caller(c *gin.Context) (model.Principal, bool) {
	info, ok := common.UserInfoFromContext(c.Request.Context())
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, response.New().MarkFailedMessage("authentication required"))
		return model.Principal{}, false
	}
	return model.PrincipalFrom(info), true
}

func timeParam(c *gin.Context, name string) (time.Time, error) {
	raw := c.Query(name)
	if raw == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, listing.Invalid(name, "must be an RFC 3339 time")
	}
	return t, nil
}

func parseQuery(c *gin.Context) (auditlog.Query, error) {
	q := auditlog.Query{
		Filter:      c.Query("filter"),
		Settled:     c.Query("settled") == "true",
		OldestFirst: c.Query("order") == "oldest",
		Counted:     true,
		OrderBy:     c.Query("sort"),
	}
	if q.OrderBy != "" {
		switch c.Query("order") {
		case "", "asc":
		case "desc":
			q.OrderBy += " desc"
		default:
			return q, listing.Invalid("order", "must be asc or desc")
		}
	}
	var err error
	if q.From, err = timeParam(c, "start_time"); err != nil {
		return q, err
	}
	if q.To, err = timeParam(c, "end_time"); err != nil {
		return q, err
	}
	if raw := c.Query("offset"); raw != "" {
		if q.Offset, err = strconv.Atoi(raw); err != nil {
			return q, listing.Invalid("offset", "must be an integer")
		}
	}
	if raw := c.Query("page_size"); raw != "" {
		if q.PageSize, err = strconv.Atoi(raw); err != nil {
			return q, listing.Invalid("page_size", "must be an integer")
		}
	}
	return q, nil
}

func (h *Handler) schema(c *gin.Context) {
	if _, ok := caller(c); !ok {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(gin.H{"fields": domainaudit.FilterSchema()}))
}

func (h *Handler) list(c *gin.Context) {
	h.respond(c, func(u model.Principal, q auditlog.Query) (auditlog.Page, error) {
		return h.svc.List(c.Request.Context(), u, q)
	})
}

func (h *Handler) mine(c *gin.Context) {
	h.respond(c, func(u model.Principal, q auditlog.Query) (auditlog.Page, error) {
		return h.svc.Mine(c.Request.Context(), u, q)
	})
}

func (h *Handler) history(c *gin.Context) {
	obj := auditlog.Object{Kind: c.Param("kind"), Name: c.Param("name")}
	h.respond(c, func(u model.Principal, q auditlog.Query) (auditlog.Page, error) {
		return h.svc.History(c.Request.Context(), u, obj, q)
	})
}

func (h *Handler) respond(c *gin.Context, run func(model.Principal, auditlog.Query) (auditlog.Page, error)) {
	u, ok := caller(c)
	if !ok {
		return
	}
	q, err := parseQuery(c)
	if err != nil {
		weblist.RespondInvalid(c, err)
		return
	}
	page, err := run(u, q)
	switch {
	case errors.Is(err, auditlog.ErrNotFound):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("not found"))
		return
	case errors.Is(err, auditlog.ErrForbidden):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
		return
	case err != nil:
		if !weblist.RespondInvalid(c, err) {
			webresp.Internal(c, err)
		}
		return
	}
	items := make([]eventJSON, 0, len(page.Events))
	for i, e := range page.Events {
		item := eventOut(e)
		item.ActorLink, item.TargetLink, item.SubjectLink = page.Links[i].Actor, page.Links[i].Target, page.Links[i].Subject
		items = append(items, item)
	}
	c.JSON(http.StatusOK, response.New().WithData(pageJSON{Items: items, Total: page.Total}))
}

type pageJSON struct {
	Items []eventJSON `json:"items"`
	Total int         `json:"total"`
}

type eventJSON struct {
	ID          int64           `json:"id"`
	Time        time.Time       `json:"time"`
	Action      string          `json:"action"`
	Category    string          `json:"category"`
	Outcome     string          `json:"outcome"`
	Reason      *string         `json:"reason"`
	ActorKind   string          `json:"actor_kind"`
	ActorID     *int64          `json:"actor_id"`
	ActorName   string          `json:"actor_name"`
	TokenSlug   *string         `json:"token_slug"`
	TokenPrefix *string         `json:"token_prefix"`
	Via         string          `json:"via"`
	IP          *string         `json:"ip"`
	UserAgent   *string         `json:"user_agent"`
	RequestID   *string         `json:"request_id"`
	TargetKind  string          `json:"target_kind"`
	TargetID    *int64          `json:"target_id"`
	TargetSlug  string          `json:"target_slug"`
	SubjectKind *string         `json:"subject_kind"`
	SubjectID   *int64          `json:"subject_id"`
	SubjectName *string         `json:"subject_name"`
	Changes     json.RawMessage `json:"changes"`
	Details     json.RawMessage `json:"details"`
	ActorLink   bool            `json:"actor_link"`
	TargetLink  bool            `json:"target_link"`
	SubjectLink bool            `json:"subject_link"`
}

func rawOrNull(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("null")
	}
	return raw
}

func eventOut(e store.AuditEvent) eventJSON {
	return eventJSON{
		ID: e.ID, Time: e.Time, Action: e.Action, Category: e.Category, Outcome: e.Outcome, Reason: e.Reason,
		ActorKind: e.ActorKind, ActorID: e.ActorID, ActorName: e.ActorName,
		TokenSlug: e.TokenSlug, TokenPrefix: e.TokenPrefix, Via: e.Via, IP: e.IP, UserAgent: e.UserAgent,
		RequestID: e.RequestID, TargetKind: e.TargetKind, TargetID: e.TargetID, TargetSlug: e.TargetSlug,
		SubjectKind: e.SubjectKind, SubjectID: e.SubjectID, SubjectName: e.SubjectName,
		Changes: rawOrNull(e.Changes), Details: rawOrNull(e.Details),
	}
}
