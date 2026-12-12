package services

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/web/weblist"
)

func (h *Handler) registerBrowse(r gin.IRouter) {
	r.GET("/ui/v1/connections/:slug/databases", h.getDatabases)
	r.GET("/ui/v1/connections/:slug/tables", h.getTables)
	r.GET("/ui/v1/connections/:slug/table", h.getTable)
	r.GET("/ui/v1/connections/:slug/status", h.getStatus)
}

func (h *Handler) getStatus(c *gin.Context) {
	caller, ok := h.caller(c)
	if !ok {
		return
	}
	status, err := h.svc.ConnectionStatus(c.Request.Context(), caller, c.Param("slug"))
	if err != nil {
		h.write(c, nil, nil, err)
		return
	}
	h.write(c, status, nil, nil)
}

func (h *Handler) browseInput(c *gin.Context) servicesdomain.BrowseInput {
	return servicesdomain.BrowseInput{
		Connection: c.Param("slug"),
		Catalog:    c.Query("catalog"),
		Database:   c.Query("database"),
		Table:      c.Query("table"),
	}
}

func (h *Handler) getDatabases(c *gin.Context) {
	caller, ok := h.caller(c)
	if !ok {
		return
	}
	names, fieldErrs, err := h.svc.ListDatabases(c.Request.Context(), caller, h.browseInput(c))
	h.writeNames(c, names, fieldErrs, err)
}

func (h *Handler) getTables(c *gin.Context) {
	caller, ok := h.caller(c)
	if !ok {
		return
	}
	names, fieldErrs, err := h.svc.ListTables(c.Request.Context(), caller, h.browseInput(c))
	h.writeNames(c, names, fieldErrs, err)
}

func (h *Handler) getTable(c *gin.Context) {
	caller, ok := h.caller(c)
	if !ok {
		return
	}
	cols, fieldErrs, err := h.svc.GetTable(c.Request.Context(), caller, h.browseInput(c))
	if err != nil || len(fieldErrs) > 0 {
		h.write(c, nil, fieldErrs, err)
		return
	}
	if cols == nil {
		cols = []datasources.SchemaColumn{}
	}
	h.write(c, cols, nil, nil)
}

func (h *Handler) writeNames(c *gin.Context, names []string, fieldErrs map[string]string, err error) {
	if err != nil || len(fieldErrs) > 0 {
		h.write(c, nil, fieldErrs, err)
		return
	}
	params, err := weblist.Parse(c)
	if err != nil {
		if !weblist.RespondInvalid(c, err) {
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(err.Error()))
		}
		return
	}
	page, err := params.Page.Normalize()
	if err != nil {
		weblist.RespondInvalid(c, err)
		return
	}
	search := strings.ToLower(strings.TrimSpace(params.Search))
	matched := make([]string, 0, len(names))
	for _, n := range names {
		if search == "" || strings.Contains(strings.ToLower(n), search) {
			matched = append(matched, n)
		}
	}
	out := weblist.Page[string]{Items: []string{}, Total: len(matched)}
	if page.Offset < len(matched) {
		out.Items = matched[page.Offset:min(page.Offset+page.Limit, len(matched))]
	}
	c.JSON(http.StatusOK, response.New().WithData(out))
}
