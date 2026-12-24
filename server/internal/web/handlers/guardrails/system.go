package guardrails

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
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

const apiPathPrefix = "/ui/v1/"

type limitReachedJSON struct {
	Kind         string `json:"kind"`
	Name         string `json:"name"`
	Counter      string `json:"counter"`
	Limit        int    `json:"limit"`
	PeriodMS     int64  `json:"period_ms"`
	RetryAfterMS int64  `json:"retry_after_ms"`
}

func (h *Handler) APIRateLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !strings.HasPrefix(c.Request.URL.Path, apiPathPrefix) {
			c.Next()
			return
		}
		info, ok := common.UserInfoFromContext(c.Request.Context())
		if !ok {
			c.Next()
			return
		}
		err := h.svc.AcquireSystem(c.Request.Context(), model.PrincipalFrom(info), guardrailsdomain.SystemOperationAPI)
		if err == nil {
			c.Next()
			return
		}
		var quota *guardrailsdomain.QuotaError
		if !errors.As(err, &quota) {
			webresp.AbortInternal(c, err)
			return
		}
		c.AbortWithStatusJSON(http.StatusOK, response.New().MarkFailedMessage(quota.Error()).WithData(gin.H{"limit": limitReachedJSON{
			Kind:         string(quota.Resource.Kind),
			Name:         quota.Resource.Name,
			Counter:      string(quota.Counter),
			Limit:        quota.Limit,
			PeriodMS:     quota.Period.Milliseconds(),
			RetryAfterMS: quota.RetryAfter.Milliseconds(),
		}}))
	}
}

func (h *Handler) registerSystemRoutes(r gin.IRouter) {
	r.GET("/ui/v1/guardrails/system", h.getSystem)
	r.PATCH("/ui/v1/guardrails/system", h.patchSystem)
	r.POST("/ui/v1/guardrails/system/unmanage", h.unmanageSystem)
	r.GET("/ui/v1/guardrails/system/quota", h.getSystemQuota)
	r.GET("/ui/v1/guardrails/system/overrides", h.listSystemOverrides)
	r.POST("/ui/v1/guardrails/system/overrides", h.createSystemOverride)
	r.GET("/ui/v1/guardrails/system/overrides/:kind/:name", h.getSystemOverride)
	r.PATCH("/ui/v1/guardrails/system/overrides/:kind/:name", h.updateSystemOverride)
	r.DELETE("/ui/v1/guardrails/system/overrides/:kind/:name", h.deleteSystemOverride)
	r.POST("/ui/v1/guardrails/system/overrides/:kind/:name/unmanage", h.unmanageSystemOverride)
}

type systemLimitsJSON struct {
	APIRatePerUser *rateJSON  `json:"api_rate_per_user"`
	MCPRatePerUser *rateJSON  `json:"mcp_rate_per_user"`
	UpdateTime     *time.Time `json:"update_time,omitempty"`
	Manager        string     `json:"manager,omitempty"`
}

type systemOverrideJSON struct {
	Subject        subjectJSON `json:"subject"`
	APIRatePerUser *rateJSON   `json:"api_rate_per_user"`
	MCPRatePerUser *rateJSON   `json:"mcp_rate_per_user"`
	CreateTime     time.Time   `json:"create_time"`
	UpdateTime     time.Time   `json:"update_time"`
	Manager        string      `json:"manager,omitempty"`
}

type systemOverrideBody struct {
	Subject        string    `json:"subject"`
	SubjectKind    string    `json:"subject_kind"`
	APIRatePerUser *rateJSON `json:"api_rate_per_user"`
	MCPRatePerUser *rateJSON `json:"mcp_rate_per_user"`
}

type systemCounterJSON struct {
	Operation string `json:"operation"`
	Used      int    `json:"used"`
	Limit     int    `json:"limit"`
	PeriodMS  int64  `json:"period_ms"`
	ResetInMS int64  `json:"reset_in_ms"`
	Personal  bool   `json:"personal"`
}

type systemQuotaJSON struct {
	Counters []systemCounterJSON `json:"counters"`
}

func systemLimitsOut(l guardrailsdomain.SystemLimits) systemLimitsJSON {
	out := systemLimitsJSON{APIRatePerUser: rateOut(l.APIRatePerUser), MCPRatePerUser: rateOut(l.MCPRatePerUser), Manager: managed.Initial(l.ManagedBy)}
	if !l.UpdateTime.IsZero() {
		t := l.UpdateTime
		out.UpdateTime = &t
	}
	return out
}

func systemOverrideOut(o guardrailsdomain.SystemOverride) systemOverrideJSON {
	return systemOverrideJSON{
		Subject:        subjectJSON{Kind: o.SubjectKind, Name: o.Subject},
		APIRatePerUser: rateOut(o.Limits.APIRatePerUser),
		MCPRatePerUser: rateOut(o.Limits.MCPRatePerUser),
		CreateTime:     o.CreateTime,
		UpdateTime:     o.UpdateTime,
		Manager:        managed.Initial(o.Limits.ManagedBy),
	}
}

func (b systemOverrideBody) limits() guardrailsdomain.SystemOverrideLimits {
	return guardrailsdomain.SystemOverrideLimits{
		APIRatePerUser: rateIn(b.APIRatePerUser),
		MCPRatePerUser: rateIn(b.MCPRatePerUser),
	}
}

func readBody[T any](c *gin.Context) (T, bool) {
	var body T
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, maxBodyBytes))
	if err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("cannot read request body"))
		return body, false
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body: "+err.Error()))
		return body, false
	}
	return body, true
}

func systemPathSubject(c *gin.Context) guardrailsdomain.Subject {
	return guardrailsdomain.Subject{Kind: c.Param("kind"), Name: c.Param("name")}
}

func (h *Handler) getSystem(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	l, err := h.svc.GetSystem(c.Request.Context(), u)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(systemLimitsOut(l)))
}

func (h *Handler) patchSystem(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	body, ok := readBody[systemLimitsJSON](c)
	if !ok {
		return
	}
	in := guardrailsdomain.SystemLimits{APIRatePerUser: rateIn(body.APIRatePerUser), MCPRatePerUser: rateIn(body.MCPRatePerUser)}
	l, fieldErrs, err := h.svc.UpdateSystem(c.Request.Context(), u, in, nil)
	if err != nil {
		h.fail(c, err)
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(systemLimitsOut(l)))
}

func (h *Handler) getSystemQuota(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	q, err := h.svc.SystemQuota(c.Request.Context(), u)
	if err != nil {
		h.fail(c, err)
		return
	}
	out := systemQuotaJSON{Counters: make([]systemCounterJSON, 0, len(q.Counters))}
	for _, qc := range q.Counters {
		out.Counters = append(out.Counters, systemCounterJSON{
			Operation: string(qc.Operation),
			Used:      qc.Used,
			Limit:     qc.Limit,
			PeriodMS:  ms(qc.Period),
			ResetInMS: ms(qc.ResetIn),
			Personal:  qc.Personal,
		})
	}
	c.JSON(http.StatusOK, response.New().WithData(out))
}

func (h *Handler) listSystemOverrides(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	params, err := weblist.Parse(c)
	if err != nil {
		weblist.RespondInvalid(c, err)
		return
	}
	res, err := h.svc.ListSystemOverrides(c.Request.Context(), u, guardrailsdomain.SystemOverridesQuery{Search: params.Search, Page: params.Page})
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(res, systemOverrideOut)))
}

func (h *Handler) getSystemOverride(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	o, err := h.svc.GetSystemOverride(c.Request.Context(), u, systemPathSubject(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(systemOverrideOut(o)))
}

func (h *Handler) createSystemOverride(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	body, ok := readBody[systemOverrideBody](c)
	if !ok {
		return
	}
	o, fieldErrs, err := h.svc.CreateSystemOverride(c.Request.Context(), u,
		guardrailsdomain.Subject{Kind: body.SubjectKind, Name: body.Subject}, body.limits())
	if err != nil {
		h.fail(c, err)
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(systemOverrideOut(o)))
}

func (h *Handler) updateSystemOverride(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	body, ok := readBody[systemOverrideBody](c)
	if !ok {
		return
	}
	o, fieldErrs, err := h.svc.UpdateSystemOverride(c.Request.Context(), u, systemPathSubject(c), body.limits(), nil)
	if err != nil {
		h.fail(c, err)
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(systemOverrideOut(o)))
}

func (h *Handler) deleteSystemOverride(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	if err := h.svc.DeleteSystemOverride(c.Request.Context(), u, systemPathSubject(c), ""); err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New())
}
