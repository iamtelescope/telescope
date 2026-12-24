package guardrails

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	guardrailsdomain "github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/web/weblist"
)

func (h *Handler) registerOverrideRoutes(r gin.IRouter) {
	for _, e := range []struct {
		path string
		kind guardrailsdomain.ResourceKind
	}{
		{"/ui/v1/connections/:slug/guardrails/overrides", guardrailsdomain.ResourceConnection},
		{"/ui/v1/sources/:slug/guardrails/overrides", guardrailsdomain.ResourceSource},
	} {
		kind := e.kind
		r.GET(e.path, func(c *gin.Context) { h.listEntityOverrides(c, kind) })
		r.POST(e.path, func(c *gin.Context) { h.createOverride(c, kind) })
		r.PATCH(e.path+"/:subject", func(c *gin.Context) { h.updateOverride(c, kind) })
		r.DELETE(e.path+"/:subject", func(c *gin.Context) { h.deleteOverride(c, kind) })
		r.POST(e.path+"/:subject/unmanage", h.unmanageOverride(kind))
	}
	r.GET("/ui/v1/rbac/users/:username/guardrail-overrides", func(c *gin.Context) {
		h.listSubjectOverrides(c, guardrailsdomain.Subject{Kind: store.UserKindUser, Name: c.Param("username")})
	})
	r.GET("/ui/v1/service-accounts/:slug/guardrail-overrides", func(c *gin.Context) {
		h.listSubjectOverrides(c, guardrailsdomain.Subject{Kind: store.UserKindServiceAccount, Name: c.Param("slug")})
	})
}

type overrideJSON struct {
	Resource             resourceJSON `json:"resource"`
	Name                 string       `json:"name"`
	Subject              subjectJSON  `json:"subject"`
	MaxConcurrentPerUser *int         `json:"max_concurrent_per_user"`
	RatePerUser          *rateJSON    `json:"rate_per_user"`
	TimeoutMS            *int64       `json:"timeout_ms"`
	MaxTimeRangeMS       *int64       `json:"max_time_range_ms"`
	BypassShared         bool         `json:"bypass_shared"`
	MCPLogsMaxRows       *int         `json:"mcp_logs_max_rows"`
	MCPLogsMaxBytes      *int         `json:"mcp_logs_max_bytes"`
	MaxStreamsPerUser    *int         `json:"max_streams_per_user"`
	MaxStreamBytesPerMin *int         `json:"max_stream_bytes_per_minute"`
	MaxStreamTargets     *int         `json:"max_stream_targets"`
	CreateTime           time.Time    `json:"create_time"`
	UpdateTime           time.Time    `json:"update_time"`
	Manager              string       `json:"manager,omitempty"`
}

type overrideBody struct {
	Subject              string    `json:"subject"`
	SubjectKind          string    `json:"subject_kind"`
	MaxConcurrentPerUser *int      `json:"max_concurrent_per_user"`
	RatePerUser          *rateJSON `json:"rate_per_user"`
	TimeoutMS            *int64    `json:"timeout_ms"`
	MaxTimeRangeMS       *int64    `json:"max_time_range_ms"`
	BypassShared         bool      `json:"bypass_shared"`
	MCPLogsMaxRows       *int      `json:"mcp_logs_max_rows"`
	MCPLogsMaxBytes      *int      `json:"mcp_logs_max_bytes"`
	MaxStreamsPerUser    *int      `json:"max_streams_per_user"`
	MaxStreamBytesPerMin *int      `json:"max_stream_bytes_per_minute"`
	MaxStreamTargets     *int      `json:"max_stream_targets"`
}

func durationIn(v *int64) *time.Duration {
	if v == nil {
		return nil
	}
	d := time.Duration(*v) * time.Millisecond
	return &d
}

func (b overrideBody) limits() guardrailsdomain.OverrideLimits {
	return guardrailsdomain.OverrideLimits{
		MaxConcurrentPerUser: b.MaxConcurrentPerUser,
		RatePerUser:          rateIn(b.RatePerUser),
		Timeout:              durationIn(b.TimeoutMS),
		MaxTimeRange:         durationIn(b.MaxTimeRangeMS),
		BypassShared:         b.BypassShared,
		MCPLogsMaxRows:       b.MCPLogsMaxRows,
		MCPLogsMaxBytes:      b.MCPLogsMaxBytes,
		MaxStreamsPerUser:    b.MaxStreamsPerUser,
		MaxStreamBytesPerMin: b.MaxStreamBytesPerMin,
		MaxStreamTargets:     b.MaxStreamTargets,
	}
}

func overrideOut(o guardrailsdomain.Override) overrideJSON {
	return overrideJSON{
		Resource:             resourceOut(o.Resource),
		Name:                 o.Name,
		Subject:              subjectJSON{Kind: o.SubjectKind, Name: o.Subject},
		MaxConcurrentPerUser: o.Limits.MaxConcurrentPerUser,
		RatePerUser:          rateOut(o.Limits.RatePerUser),
		TimeoutMS:            msPtr(o.Limits.Timeout),
		MaxTimeRangeMS:       msPtr(o.Limits.MaxTimeRange),
		BypassShared:         o.Limits.BypassShared,
		MCPLogsMaxRows:       o.Limits.MCPLogsMaxRows,
		MCPLogsMaxBytes:      o.Limits.MCPLogsMaxBytes,
		MaxStreamsPerUser:    o.Limits.MaxStreamsPerUser,
		MaxStreamBytesPerMin: o.Limits.MaxStreamBytesPerMin,
		MaxStreamTargets:     o.Limits.MaxStreamTargets,
		CreateTime:           o.CreateTime,
		UpdateTime:           o.UpdateTime,
		Manager:              managed.Initial(o.Limits.ManagedBy),
	}
}

func pathSubject(c *gin.Context) guardrailsdomain.Subject {
	return guardrailsdomain.Subject{Kind: c.Query("subject_kind"), Name: c.Param("subject")}
}

func (h *Handler) readOverrideBody(c *gin.Context) (overrideBody, bool) {
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, maxBodyBytes))
	if err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("cannot read request body"))
		return overrideBody{}, false
	}
	var body overrideBody
	if err := json.Unmarshal(raw, &body); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body: "+err.Error()))
		return overrideBody{}, false
	}
	return body, true
}

func (h *Handler) respondOverrides(c *gin.Context, q guardrailsdomain.OverridesQuery) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	params, err := weblist.Parse(c)
	if err != nil {
		weblist.RespondInvalid(c, err)
		return
	}
	q.Search, q.Page = params.Search, params.Page
	res, err := h.svc.ListOverrides(c.Request.Context(), u, q)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(res, overrideOut)))
}

func (h *Handler) listEntityOverrides(c *gin.Context, kind guardrailsdomain.ResourceKind) {
	r := guardrailsdomain.Resource{Kind: kind, Name: c.Param("slug")}
	h.respondOverrides(c, guardrailsdomain.OverridesQuery{Resource: &r})
}

func (h *Handler) listSubjectOverrides(c *gin.Context, subject guardrailsdomain.Subject) {
	h.respondOverrides(c, guardrailsdomain.OverridesQuery{Subject: subject})
}

func (h *Handler) createOverride(c *gin.Context, kind guardrailsdomain.ResourceKind) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	body, ok := h.readOverrideBody(c)
	if !ok {
		return
	}
	o, fieldErrs, err := h.svc.CreateOverride(c.Request.Context(), u, guardrailsdomain.Resource{Kind: kind, Name: c.Param("slug")},
		guardrailsdomain.Subject{Kind: body.SubjectKind, Name: body.Subject}, body.limits())
	if err != nil {
		h.fail(c, err)
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(overrideOut(o)))
}

func (h *Handler) updateOverride(c *gin.Context, kind guardrailsdomain.ResourceKind) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	body, ok := h.readOverrideBody(c)
	if !ok {
		return
	}
	o, fieldErrs, err := h.svc.UpdateOverride(c.Request.Context(), u, guardrailsdomain.Resource{Kind: kind, Name: c.Param("slug")}, pathSubject(c), body.limits(), nil)
	if err != nil {
		h.fail(c, err)
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(overrideOut(o)))
}

func (h *Handler) deleteOverride(c *gin.Context, kind guardrailsdomain.ResourceKind) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	if err := h.svc.DeleteOverride(c.Request.Context(), u, guardrailsdomain.Resource{Kind: kind, Name: c.Param("slug")}, pathSubject(c), ""); err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New())
}
