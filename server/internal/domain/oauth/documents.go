package oauth

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	documentHeaderBytes   = 16 * 1024
	documentRedirectsMax  = 32
	documentNameMaxRunes  = 64
	documentRefusalTTL    = time.Minute
	documentUserAgent     = "Telescope"
	documentAuthNone      = "none"
	documentDefaultPort   = "443"
	documentClientIDBytes = 2048
)

var ErrClientsBusy = errors.New("oauth: too many client documents are being fetched")

type DocumentError struct {
	Reason string
}

func (e *DocumentError) Error() string { return "oauth: client document refused: " + e.Reason }

func refuseDocument(format string, args ...any) *DocumentError {
	return &DocumentError{Reason: fmt.Sprintf(format, args...)}
}

type DocumentsConfig struct {
	Timeout       time.Duration
	MaxBytes      int
	CacheTTL      time.Duration
	CacheEntries  int
	MaxConcurrent int
}

type documentsHooks struct {
	allow   func(netip.Addr) bool
	roots   *x509.CertPool
	anyPort bool
	now     func() time.Time
}

type cachedDocument struct {
	client  Client
	err     *DocumentError
	expires time.Time
}

type Documents struct {
	cfg     DocumentsConfig
	http    *http.Client
	slots   chan struct{}
	anyPort bool
	now     func() time.Time

	mu    sync.Mutex
	cache map[string]cachedDocument
}

func NewDocuments(cfg DocumentsConfig) *Documents {
	return newDocuments(cfg, documentsHooks{})
}

func newDocuments(cfg DocumentsConfig, hooks documentsHooks) *Documents {
	if hooks.allow == nil {
		hooks.allow = isPublicAddr
	}
	if hooks.now == nil {
		hooks.now = time.Now
	}
	dialer := &net.Dialer{
		Timeout:   cfg.Timeout,
		KeepAlive: -1,
		Control:   publicOnly(hooks.allow),
	}
	transport := &http.Transport{
		Proxy:                  nil,
		DialContext:            dialer.DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: hooks.roots},
		TLSHandshakeTimeout:    cfg.Timeout,
		ResponseHeaderTimeout:  cfg.Timeout,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: documentHeaderBytes,
	}
	return &Documents{
		cfg: cfg,
		http: &http.Client{
			Transport: transport,
			Timeout:   cfg.Timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		slots:   make(chan struct{}, cfg.MaxConcurrent),
		anyPort: hooks.anyPort,
		now:     hooks.now,
		cache:   map[string]cachedDocument{},
	}
}

func (d *Documents) Lookup(ctx context.Context, id string) (Client, error) {
	if _, err := d.address(id); err != nil {
		countDocument(documentRefused)
		return Client{}, err
	}
	if hit, ok := d.cached(id); ok {
		if hit.err != nil {
			countDocument(documentRefused)
			return Client{}, hit.err
		}
		countDocument(documentCached)
		return hit.client, nil
	}

	select {
	case d.slots <- struct{}{}:
	default:
		countDocument(documentBusy)
		return Client{}, ErrClientsBusy
	}
	client, err := d.fetch(ctx, id)
	<-d.slots

	var refused *DocumentError
	switch {
	case err == nil:
		countDocument(documentFetched)
		d.store(id, cachedDocument{client: client, expires: d.now().Add(d.cfg.CacheTTL)})
		return client, nil
	case errors.As(err, &refused):
		countDocument(documentRefused)
		d.store(id, cachedDocument{err: refused, expires: d.now().Add(min(documentRefusalTTL, d.cfg.CacheTTL))})
		return Client{}, refused
	default:
		countDocument(documentFailed)
		return Client{}, err
	}
}

func (d *Documents) address(id string) (*url.URL, *DocumentError) {
	bad := func(why string) (*url.URL, *DocumentError) {
		return nil, refuseDocument("client_id is not the address of a metadata document: %s", why)
	}
	if len(id) > documentClientIDBytes {
		return bad("it is too long")
	}
	u, err := url.Parse(id)
	if err != nil {
		return bad("it cannot be read as an address")
	}
	switch {
	case u.Scheme != "https":
		return bad("it must be https")
	case u.Opaque != "" || u.Hostname() == "":
		return bad("it has no host")
	case u.User != nil:
		return bad("it must not have a user or a password")
	case u.Fragment != "" || strings.Contains(id, "#"):
		return bad("it must not have a fragment")
	case u.RawQuery != "" || u.ForceQuery:
		return bad("it must not have a query")
	case u.Port() != "" && u.Port() != documentDefaultPort && !d.anyPort:
		return bad("it must use port 443")
	case u.Path == "" || u.Path == "/":
		return bad("it must have a path")
	}
	for _, segment := range strings.Split(u.EscapedPath(), "/") {
		if lower := strings.ToLower(segment); lower == "." || lower == ".." || lower == "%2e" || lower == "%2e%2e" ||
			lower == ".%2e" || lower == "%2e." {
			return bad("its path must not have dot segments")
		}
	}
	return u, nil
}

func (d *Documents) fetch(ctx context.Context, id string) (Client, error) {
	u, bad := d.address(id)
	if bad != nil {
		return Client{}, bad
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, id, nil)
	if err != nil {
		return Client{}, refuseDocument("client_id cannot be requested")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", documentUserAgent)

	resp, err := d.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Client{}, ctx.Err()
		}
		if errors.Is(err, errAddressRefused) {
			return Client{}, refuseDocument("the host of the document is not at a public address")
		}
		return Client{}, refuseDocument("the document could not be fetched")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Client{}, refuseDocument("the host of the document answered with status %d", resp.StatusCode)
	}
	if kind, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err != nil ||
		(kind != "application/json" && !(strings.HasPrefix(kind, "application/") && strings.HasSuffix(kind, "+json"))) {
		return Client{}, refuseDocument("the document is not served as JSON")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(d.cfg.MaxBytes)+1))
	if err != nil {
		if ctx.Err() != nil {
			return Client{}, ctx.Err()
		}
		return Client{}, refuseDocument("the document could not be read in time")
	}
	if len(body) > d.cfg.MaxBytes {
		return Client{}, refuseDocument("the document is larger than %d bytes", d.cfg.MaxBytes)
	}
	return parseDocument(id, u.Host, body)
}

type clientDocument struct {
	ClientID     string          `json:"client_id"`
	ClientName   string          `json:"client_name"`
	RedirectURIs []string        `json:"redirect_uris"`
	AuthMethod   *string         `json:"token_endpoint_auth_method"`
	Secret       json.RawMessage `json:"client_secret"`
}

func parseDocument(id, host string, body []byte) (Client, error) {
	var doc clientDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		return Client{}, refuseDocument("the document is not a JSON object of client metadata")
	}
	if doc.ClientID != id {
		return Client{}, refuseDocument("client_id in the document is not the address of the document")
	}
	if doc.AuthMethod != nil && *doc.AuthMethod != documentAuthNone {
		return Client{}, refuseDocument("token_endpoint_auth_method must be none")
	}
	if len(doc.Secret) > 0 && string(doc.Secret) != "null" {
		return Client{}, refuseDocument("the document must not hold a client_secret")
	}
	if len(doc.RedirectURIs) > documentRedirectsMax {
		return Client{}, refuseDocument("the document lists more than %d redirect URIs", documentRedirectsMax)
	}
	redirects := make([]string, 0, len(doc.RedirectURIs))
	for _, uri := range doc.RedirectURIs {
		if len(uri) <= redirectURIMaxLen && (isLoopbackRedirect(uri) || isWebRedirect(uri)) {
			redirects = append(redirects, uri)
		}
	}
	if len(redirects) == 0 {
		return Client{}, refuseDocument("the document lists no redirect URI that is https, or http on a loopback address")
	}
	name := cleanClientName(doc.ClientName)
	if name == "" {
		name = host
	}
	return Client{ID: id, Name: name, RedirectURIs: redirects}, nil
}

func cleanClientName(raw string) string {
	var b strings.Builder
	count := 0
	for _, r := range strings.TrimSpace(raw) {
		if !unicode.IsPrint(r) {
			continue
		}
		if count == documentNameMaxRunes {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

func (d *Documents) cached(id string) (cachedDocument, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	hit, ok := d.cache[id]
	if !ok {
		return cachedDocument{}, false
	}
	if !hit.expires.After(d.now()) {
		delete(d.cache, id)
		return cachedDocument{}, false
	}
	return hit, true
}

func (d *Documents) store(id string, entry cachedDocument) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.cache[id]; !ok && len(d.cache) >= d.cfg.CacheEntries {
		now := d.now()
		oldest, found := "", false
		for key, e := range d.cache {
			if !e.expires.After(now) {
				delete(d.cache, key)
				continue
			}
			if !found || e.expires.Before(d.cache[oldest].expires) {
				oldest, found = key, true
			}
		}
		if len(d.cache) >= d.cfg.CacheEntries && found {
			delete(d.cache, oldest)
		}
	}
	d.cache[id] = entry
}
