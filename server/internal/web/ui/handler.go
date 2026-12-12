package ui

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/response"
)

func writeNotFoundJSON(c *gin.Context) {
	c.JSON(http.StatusNotFound, response.New().MarkFailedMessage("not found"))
}

const (
	staticPrefix = "/static"
	indexFile    = "index.html"

	placeholderFile = "placeholder.html"
)

var noRouteExclusions = []string{"/api", "/ui"}

type Handler struct {
	logger     *slog.Logger
	distFS     fs.FS
	staticFS   fs.FS
	basePath   string
	csrfCookie string
}

func NewHandler(logger *slog.Logger) (*Handler, error) {
	distFS, err := fs.Sub(Assets(), "dist")
	if err != nil {
		return nil, fmt.Errorf("ui: dist subFS: %w", err)
	}

	var staticFS fs.FS
	if info, err := fs.Stat(distFS, "static"); err == nil && info.IsDir() {
		sub, _ := fs.Sub(distFS, "static")

		staticFS = noDirFS{inner: sub}
	} else {
		logger.Warn("ui: static assets not embedded; only placeholder will be served — run `make ui` and rebuild")
	}

	return &Handler{logger: logger, distFS: distFS, staticFS: staticFS}, nil
}

func (h *Handler) SetBasePath(basePath string) {
	h.basePath = basePath
}

func (h *Handler) SetCSRFCookie(name string) {
	h.csrfCookie = name
}

func (h *Handler) RegisterRoutes(engine *gin.Engine) {
	if h.staticFS != nil {
		engine.StaticFS(staticPrefix, http.FS(h.staticFS))
	}
	engine.NoRoute(h.noRoute)
}

func (h *Handler) noRoute(c *gin.Context) {
	method := c.Request.Method
	if method != http.MethodGet && method != http.MethodHead {
		writeNotFoundJSON(c)
		return
	}

	urlPath := c.Request.URL.Path
	if isExcludedPrefix(urlPath) {
		writeNotFoundJSON(c)
		return
	}

	if h.tryServeRootFile(c, urlPath) {
		return
	}

	if looksLikeAssetPath(urlPath) {
		writeNotFoundJSON(c)
		return
	}

	h.ServeIndexHTML(c)
}

func isExcludedPrefix(urlPath string) bool {
	lp := strings.ToLower(urlPath)
	for _, prefix := range noRouteExclusions {
		if lp == prefix || strings.HasPrefix(lp, prefix+"/") {
			return true
		}
	}
	return false
}

func (h *Handler) tryServeRootFile(c *gin.Context, urlPath string) bool {
	name := strings.TrimPrefix(urlPath, "/")
	if name == "" || name == indexFile || strings.Contains(name, "/") {
		return false
	}
	info, err := fs.Stat(h.distFS, name)
	if err != nil || info.IsDir() {
		return false
	}
	f, err := h.distFS.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	body, err := io.ReadAll(f)
	if err != nil {
		return false
	}
	contentType := mime.TypeByExtension(path.Ext(name))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	c.Data(http.StatusOK, contentType, body)
	return true
}

func looksLikeAssetPath(urlPath string) bool {
	base := urlPath
	if i := strings.LastIndexByte(urlPath, '/'); i >= 0 {
		base = urlPath[i+1:]
	}
	return strings.Contains(base, ".")
}

func (h *Handler) ServeIndexHTML(c *gin.Context) {
	name := indexFile
	f, err := h.distFS.Open(name)
	if err != nil {
		name = placeholderFile
		f, err = h.distFS.Open(name)
	}
	if err != nil {
		h.logger.Error("ui: open index.html failed", slog.String("error", err.Error()))
		c.String(http.StatusInternalServerError, "index.html not found in embedded bundle")
		return
	}
	defer f.Close()

	body, err := io.ReadAll(f)
	if err != nil {
		h.logger.Error("ui: read index page failed",
			slog.String("file", name), slog.String("error", err.Error()))
		c.String(http.StatusInternalServerError, "failed to read embedded index.html")
		return
	}

	c.Data(http.StatusOK, "text/html; charset=utf-8", injectBase(injectCSRFCookie(body, h.csrfCookie), h.basePath))
}

func injectCSRFCookie(body []byte, name string) []byte {
	idx := strings.Index(string(body), headOpenTag)
	if idx < 0 || name == "" {
		return body
	}
	at := idx + len(headOpenTag)
	marshalled, err := json.Marshal(name)
	if err != nil {
		return body
	}
	script := `<script>window.__TELESCOPE_CSRF_COOKIE__=` + string(marshalled) + `;</script>`
	out := make([]byte, 0, len(body)+len(script))
	out = append(out, body[:at]...)
	out = append(out, script...)
	out = append(out, body[at:]...)
	return out
}

const headOpenTag = "<head>"

func injectBase(body []byte, basePath string) []byte {
	idx := strings.Index(string(body), headOpenTag)
	if idx < 0 {
		return body
	}
	at := idx + len(headOpenTag)

	href := template.HTMLEscapeString(common.BaseHref(basePath))
	marshalled, err := json.Marshal(basePath)
	if err != nil {
		return body
	}

	var b strings.Builder
	b.WriteString(`<base href="`)
	b.WriteString(href)
	b.WriteString(`">`)
	b.WriteString(`<script>window.__TELESCOPE_BASE__=`)
	b.Write(marshalled)
	b.WriteString(`;</script>`)

	out := make([]byte, 0, len(body)+b.Len())
	out = append(out, body[:at]...)
	out = append(out, b.String()...)
	out = append(out, body[at:]...)
	return out
}

type noDirFS struct{ inner fs.FS }

func (f noDirFS) Open(name string) (fs.File, error) {
	file, err := f.inner.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if info.IsDir() {
		_ = file.Close()
		return nil, fs.ErrNotExist
	}
	return file, nil
}
