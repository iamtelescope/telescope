package apitokens

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/web/weblist"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

type Handler struct {
	svc tokensdomain.Service
}

func NewHandler(svc tokensdomain.Service) *Handler {
	return &Handler{svc: svc}
}

func (h *Handler) RegisterRoutes(r gin.IRouter) {
	r.GET("/ui/v1/auth/api-tokens", h.getTokens)
	r.POST("/ui/v1/auth/api-tokens", h.postToken)
	r.POST("/ui/v1/auth/api-tokens/delete", h.postDeleteTokens)
	r.GET("/ui/v1/auth/api-tokens/permissions", h.getPermissions)
}

func caller(c *gin.Context) (model.Principal, bool) {
	info, ok := common.UserInfoFromContext(c.Request.Context())
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized,
			response.New().MarkFailedMessage("authentication required"))
		return model.Principal{}, false
	}
	return model.PrincipalFrom(info), true
}

func (h *Handler) getTokens(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	params, err := weblist.Parse(c)
	if err != nil {
		weblist.RespondInvalid(c, err)
		return
	}
	tokens, err := h.svc.ListForUser(c.Request.Context(), u, tokensdomain.ListQuery{
		Search: params.Search,
		Sort:   params.Sort,
		Page:   params.Page,
	})
	if err != nil {
		if weblist.RespondInvalid(c, err) {
			return
		}
		webresp.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(tokens, ToTokenResponse)))
}

func (h *Handler) postToken(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	var body CreateTokenRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	tok, fields, err := h.svc.Create(c.Request.Context(), u, body.Input())
	RespondCreated(c, tok, fields, err)
}

func RespondCreated(c *gin.Context, tok tokensdomain.Token, fields tokensdomain.FieldErrors, err error) {
	if errors.Is(err, tokensdomain.ErrSlugTaken) {
		fields, err = tokensdomain.FieldErrors{"slug": "you already have a token with this slug"}, nil
	}
	if errors.Is(err, tokensdomain.ErrForbidden) {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("manage_own_tokens is needed to issue tokens"))
		return
	}
	if err != nil {
		webresp.Internal(c, err)
		return
	}
	if len(fields) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fields, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().
		WithData(ToTokenResponse(tok)).
		AddMessage("API token "+tok.Name+" has been created"))
}

func (h *Handler) getPermissions(c *gin.Context) {
	if _, ok := caller(c); !ok {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(permissionCatalog()))
}

func (h *Handler) postDeleteTokens(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	var body DeleteTokensRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	if err := h.svc.DeleteForUser(c.Request.Context(), u, body.Slugs); err != nil {
		webresp.Internal(c, err)
		return
	}

	c.JSON(http.StatusOK, response.New().AddMessage("API tokens have been deleted"))
}
