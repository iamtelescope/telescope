package oauth

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsPublicAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.216.34":        true,
		"1.1.1.1":              true,
		"2606:4700:4700::1111": true,
		"2a00:1450:4001::200e": true,

		"0.0.0.0":         false,
		"0.1.2.3":         false,
		"10.0.0.1":        false,
		"100.64.0.1":      false,
		"100.127.255.254": false,
		"127.0.0.1":       false,
		"127.8.8.8":       false,
		"169.254.169.254": false,
		"172.16.0.1":      false,
		"172.31.255.255":  false,
		"192.0.0.8":       false,
		"192.0.2.1":       false,
		"192.88.99.1":     false,
		"192.168.1.1":     false,
		"198.18.0.1":      false,
		"198.19.255.255":  false,
		"198.51.100.7":    false,
		"203.0.113.9":     false,
		"224.0.0.1":       false,
		"239.255.255.250": false,
		"240.0.0.1":       false,
		"255.255.255.255": false,

		"::":                     false,
		"::1":                    false,
		"::ffff:127.0.0.1":       false,
		"::ffff:10.0.0.1":        false,
		"::ffff:169.254.169.254": false,
		"::7f00:1":               false,
		"64:ff9b::7f00:1":        false,
		"64:ff9b:1::1":           false,
		"100::1":                 false,
		"2001::1":                false,
		"2001:db8::1":            false,
		"2002:7f00:1::1":         false,
		"3fff::1":                false,
		"5f00::1":                false,
		"fc00::1":                false,
		"fd12:3456::1":           false,
		"fe80::1":                false,
		"fec0::1":                false,
		"ff02::1":                false,
		"fe80::1%eth0":           false,
	} {
		assert.Equal(t, want, isPublicAddr(netip.MustParseAddr(addr)), addr)
	}
	assert.False(t, isPublicAddr(netip.Addr{}))
	assert.True(t, isPublicAddr(netip.MustParseAddr("::ffff:93.184.216.34")), "a mapped public address is the IPv4 one")
}

func TestPublicOnly_ChecksTheAddressOfTheConnection(t *testing.T) {
	control := publicOnly(isPublicAddr)
	assert.NoError(t, control("tcp4", "93.184.216.34:443", nil))
	assert.NoError(t, control("tcp6", "[2606:4700:4700::1111]:443", nil))
	assert.ErrorIs(t, control("tcp4", "127.0.0.1:443", nil), errAddressRefused)
	assert.ErrorIs(t, control("tcp4", "169.254.169.254:80", nil), errAddressRefused)
	assert.ErrorIs(t, control("tcp6", "[::1]:443", nil), errAddressRefused)
	assert.ErrorIs(t, control("udp4", "93.184.216.34:443", nil), errAddressRefused)
	assert.ErrorIs(t, control("unix", "/var/run/docker.sock", nil), errAddressRefused)
	assert.ErrorIs(t, control("tcp4", "example.com:443", nil), errAddressRefused, "a name is not an address")
}

func testDocumentsConfig() DocumentsConfig {
	return DocumentsConfig{
		Timeout:       2 * time.Second,
		MaxBytes:      4096,
		CacheTTL:      time.Minute,
		CacheEntries:  10,
		MaxConcurrent: 2,
	}
}

type documentHost struct {
	srv     *httptest.Server
	hits    atomic.Int64
	handler atomic.Value
}

func newDocumentHost(t *testing.T) *documentHost {
	t.Helper()
	h := &documentHost{}
	h.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.hits.Add(1)
		h.handler.Load().(http.HandlerFunc)(w, r)
	}))
	t.Cleanup(h.srv.Close)
	h.serve(map[string]any{
		"client_id":                  h.id(),
		"client_name":                "Example Client",
		"redirect_uris":              []string{"https://client.example/callback", "http://127.0.0.1/callback"},
		"token_endpoint_auth_method": "none",
	})
	return h
}

func (h *documentHost) id() string { return h.srv.URL + "/client.json" }

func (h *documentHost) serve(doc any) {
	h.handle(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(doc)
	})
}

func (h *documentHost) handle(fn http.HandlerFunc) { h.handler.Store(fn) }

func (h *documentHost) roots() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(h.srv.Certificate())
	return pool
}

func (h *documentHost) documents(cfg DocumentsConfig) *Documents {
	return newDocuments(cfg, documentsHooks{
		allow:   func(netip.Addr) bool { return true },
		roots:   h.roots(),
		anyPort: true,
	})
}

func requireRefused(t *testing.T, err error, part string) {
	t.Helper()
	var refused *DocumentError
	require.ErrorAs(t, err, &refused)
	assert.Contains(t, refused.Reason, part)
}

func TestDocuments_FetchesAndKeepsTheDocument(t *testing.T) {
	h := newDocumentHost(t)
	docs := h.documents(testDocumentsConfig())

	client, err := docs.Lookup(context.Background(), h.id())
	require.NoError(t, err)
	assert.Equal(t, h.id(), client.ID)
	assert.Equal(t, "Example Client", client.Name)
	assert.False(t, client.Loopback)
	assert.True(t, client.AllowsRedirect("https://client.example/callback"))
	assert.True(t, client.AllowsRedirect("http://127.0.0.1:51234/callback"), "a loopback redirect may use any port")
	assert.False(t, client.AllowsRedirect("http://localhost:51234/callback"), "but not another loopback name")
	assert.False(t, client.AllowsRedirect("http://127.0.0.1:51234/other"))
	assert.False(t, client.AllowsRedirect("https://client.example/callback/"))
	assert.False(t, client.AllowsRedirect("https://client.example:8443/callback"), "a web redirect is compared whole")
	assert.False(t, client.AllowsRedirect("https://evil.example/callback"))

	_, err = docs.Lookup(context.Background(), h.id())
	require.NoError(t, err)
	assert.EqualValues(t, 1, h.hits.Load(), "the second lookup is answered from memory")
}

func TestDocuments_RefusesAPrivateAddressAtTheConnection(t *testing.T) {
	h := newDocumentHost(t)
	docs := newDocuments(testDocumentsConfig(), documentsHooks{roots: h.roots(), anyPort: true})

	_, err := docs.Lookup(context.Background(), h.id())
	requireRefused(t, err, "not at a public address")
	assert.Zero(t, h.hits.Load(), "nothing was sent to the loopback address")

	_, port, _ := strings.Cut(strings.TrimPrefix(h.srv.URL, "https://"), ":")
	_, err = docs.Lookup(context.Background(), "https://localhost:"+port+"/client.json")
	requireRefused(t, err, "not at a public address")
	assert.Zero(t, h.hits.Load(), "a name that resolves to loopback is refused when the connection is made")
}

func TestDocuments_IgnoresAProxyFromTheEnvironment(t *testing.T) {
	h := newDocumentHost(t)
	proxied := atomic.Int64{}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxied.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(proxy.Close)
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("https_proxy", proxy.URL)
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	_, err := h.documents(testDocumentsConfig()).Lookup(context.Background(), h.id())
	require.NoError(t, err)
	assert.Zero(t, proxied.Load())
}

func TestDocuments_DoesNotFollowARedirect(t *testing.T) {
	h := newDocumentHost(t)
	followed := atomic.Int64{}
	target := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Add(1) }))
	t.Cleanup(target.Close)
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		h.handle(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/client.json", status)
		})
		_, err := h.documents(testDocumentsConfig()).Lookup(context.Background(), h.id())
		requireRefused(t, err, "answered with status")
	}
	assert.Zero(t, followed.Load())
}

func TestDocuments_RefusesALargeOrSlowAnswer(t *testing.T) {
	h := newDocumentHost(t)
	cfg := testDocumentsConfig()

	h.handle(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"client_id":"` + h.id() + `","pad":"` + strings.Repeat("x", cfg.MaxBytes) + `"}`))
	})
	_, err := h.documents(cfg).Lookup(context.Background(), h.id())
	requireRefused(t, err, "larger than 4096 bytes")

	cfg.Timeout = 200 * time.Millisecond
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	h.handle(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"client_id":`))
		w.(http.Flusher).Flush()
		<-release
	})
	started := time.Now()
	_, err = h.documents(cfg).Lookup(context.Background(), h.id())
	requireRefused(t, err, "could not be")
	assert.Less(t, time.Since(started), 2*time.Second)

	h.handle(func(http.ResponseWriter, *http.Request) { <-release })
	_, err = h.documents(cfg).Lookup(context.Background(), h.id())
	requireRefused(t, err, "could not be fetched")
}

func TestDocuments_ChecksTheDocument(t *testing.T) {
	h := newDocumentHost(t)
	good := func() map[string]any {
		return map[string]any{
			"client_id":     h.id(),
			"client_name":   "Example",
			"redirect_uris": []string{"https://client.example/callback"},
		}
	}
	for name, tc := range map[string]struct {
		change func(doc map[string]any)
		reason string
	}{
		"another client_id": {func(d map[string]any) { d["client_id"] = "https://other.example/client.json" }, "is not the address of the document"},
		"no client_id":      {func(d map[string]any) { delete(d, "client_id") }, "is not the address of the document"},
		"a secret method":   {func(d map[string]any) { d["token_endpoint_auth_method"] = "client_secret_basic" }, "must be none"},
		"a key method":      {func(d map[string]any) { d["token_endpoint_auth_method"] = "private_key_jwt" }, "must be none"},
		"a secret":          {func(d map[string]any) { d["client_secret"] = "s3cret" }, "must not hold a client_secret"},
		"no redirect URIs":  {func(d map[string]any) { delete(d, "redirect_uris") }, "lists no redirect URI"},
		"only unusable ones": {func(d map[string]any) {
			d["redirect_uris"] = []string{"javascript:alert(1)", "http://client.example/cb", "app://cb", "https://u:p@client.example/cb", "https://client.example/cb#f"}
		}, "lists no redirect URI"},
		"too many":             {func(d map[string]any) { d["redirect_uris"] = make([]string, documentRedirectsMax+1) }, "more than 32 redirect URIs"},
		"redirects not a list": {func(d map[string]any) { d["redirect_uris"] = "https://client.example/callback" }, "is not a JSON object"},
	} {
		doc := good()
		tc.change(doc)
		h.serve(doc)
		_, err := h.documents(testDocumentsConfig()).Lookup(context.Background(), h.id())
		requireRefused(t, err, tc.reason)
		_ = name
	}

	h.handle(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_ = json.NewEncoder(w).Encode(good())
	})
	_, err := h.documents(testDocumentsConfig()).Lookup(context.Background(), h.id())
	requireRefused(t, err, "not served as JSON")

	h.handle(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[1, 2`))
	})
	_, err = h.documents(testDocumentsConfig()).Lookup(context.Background(), h.id())
	requireRefused(t, err, "is not a JSON object")

	h.handle(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	_, err = h.documents(testDocumentsConfig()).Lookup(context.Background(), h.id())
	requireRefused(t, err, "status 404")
}

func TestDocuments_KeepsOnlyUsableRedirectsAndACleanName(t *testing.T) {
	h := newDocumentHost(t)
	h.serve(map[string]any{
		"client_id":     h.id(),
		"client_name":   "  Good‮ Client\x00\n " + strings.Repeat("x", 200),
		"redirect_uris": []string{"cursor://callback", "javascript:alert(1)", "http://localhost/cb", "https://client.example/cb"},
	})
	client, err := h.documents(testDocumentsConfig()).Lookup(context.Background(), h.id())
	require.NoError(t, err)
	assert.Equal(t, []string{"http://localhost/cb", "https://client.example/cb"}, client.RedirectURIs)
	assert.True(t, strings.HasPrefix(client.Name, "Good Client x"), client.Name)
	assert.Len(t, []rune(client.Name), documentNameMaxRunes)
	assert.False(t, client.AllowsRedirect("javascript:alert(1)"))
	assert.False(t, client.AllowsRedirect("cursor://callback"))

	h.serve(map[string]any{"client_id": h.id(), "client_name": "‮\x00", "redirect_uris": []string{"https://client.example/cb"}})
	client, err = h.documents(testDocumentsConfig()).Lookup(context.Background(), h.id())
	require.NoError(t, err)
	u, _ := url.Parse(h.id())
	assert.Equal(t, u.Host, client.Name, "a client without a name is shown by the host of its document")
}

func TestDocuments_ClientIDMustBeAPlainHTTPSAddress(t *testing.T) {
	docs := NewDocuments(testDocumentsConfig())
	for id, reason := range map[string]string{
		"https://client.example":                                               "must have a path",
		"https://client.example/":                                              "must have a path",
		"https://client.example:8443/client.json":                              "must use port 443",
		"https://user@client.example/client.json":                              "must not have a user",
		"https://u:p@client.example/client.json":                               "must not have a user",
		"https://client.example/client.json#x":                                 "must not have a fragment",
		"https://client.example/client.json#":                                  "must not have a fragment",
		"https://client.example/client.json?v=1":                               "must not have a query",
		"https://client.example/client.json?":                                  "must not have a query",
		"https://client.example/a/../client.json":                              "dot segments",
		"https://client.example/./client.json":                                 "dot segments",
		"https://client.example/a/%2E%2e/c.json":                               "dot segments",
		"https:///client.json":                                                 "has no host",
		"https://client.example/%zz":                                           "cannot be read",
		"https://client.example/" + strings.Repeat("a", documentClientIDBytes): "too long",
	} {
		_, err := docs.Lookup(context.Background(), id)
		requireRefused(t, err, reason)
	}
	_, bad := docs.address("https://client.example:443/oauth/client.json")
	assert.Nil(t, bad)
	_, bad = docs.address("http://client.example/client.json")
	require.NotNil(t, bad)
	assert.Contains(t, bad.Reason, "must be https")
}

func TestDocuments_ARefusalIsKeptForAShortTime(t *testing.T) {
	h := newDocumentHost(t)
	now := time.Now()
	docs := newDocuments(testDocumentsConfig(), documentsHooks{
		allow: func(netip.Addr) bool { return true }, roots: h.roots(), anyPort: true,
		now: func() time.Time { return now },
	})
	h.handle(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })

	_, err := docs.Lookup(context.Background(), h.id())
	requireRefused(t, err, "status 404")
	_, err = docs.Lookup(context.Background(), h.id())
	requireRefused(t, err, "status 404")
	assert.EqualValues(t, 1, h.hits.Load())

	now = now.Add(documentRefusalTTL + time.Second)
	_, err = docs.Lookup(context.Background(), h.id())
	requireRefused(t, err, "status 404")
	assert.EqualValues(t, 2, h.hits.Load())
}

func TestDocuments_TheCacheExpiresAndIsBounded(t *testing.T) {
	h := newDocumentHost(t)
	h.handle(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id":     h.srv.URL + r.URL.Path,
			"redirect_uris": []string{"https://client.example/cb"},
		})
	})
	now := time.Now()
	cfg := testDocumentsConfig()
	cfg.CacheEntries = 3
	docs := newDocuments(cfg, documentsHooks{
		allow: func(netip.Addr) bool { return true }, roots: h.roots(), anyPort: true,
		now: func() time.Time { return now },
	})
	lookup := func(name string) {
		t.Helper()
		_, err := docs.Lookup(context.Background(), h.srv.URL+"/"+name)
		require.NoError(t, err)
	}

	for _, name := range []string{"a", "b", "c"} {
		lookup(name)
		now = now.Add(time.Second)
	}
	lookup("d")
	assert.Len(t, docs.cache, 3, "the cache never holds more than its limit")
	assert.NotContains(t, docs.cache, h.srv.URL+"/a", "the entry nearest its end went first")
	assert.EqualValues(t, 4, h.hits.Load())

	lookup("d")
	assert.EqualValues(t, 4, h.hits.Load())
	now = now.Add(cfg.CacheTTL + time.Second)
	lookup("d")
	assert.EqualValues(t, 5, h.hits.Load(), "an entry past its time is fetched again")
}

func TestDocuments_FetchesAtOnceAreLimited(t *testing.T) {
	h := newDocumentHost(t)
	cfg := testDocumentsConfig()
	cfg.MaxConcurrent = 1
	docs := h.documents(cfg)

	entered := make(chan struct{})
	release := make(chan struct{})
	h.handle(func(w http.ResponseWriter, _ *http.Request) {
		entered <- struct{}{}
		<-release
		w.WriteHeader(http.StatusNotFound)
	})
	done := make(chan error, 1)
	go func() {
		_, err := docs.Lookup(context.Background(), h.srv.URL+"/first.json")
		done <- err
	}()
	<-entered

	_, err := docs.Lookup(context.Background(), h.srv.URL+"/second.json")
	assert.ErrorIs(t, err, ErrClientsBusy)
	close(release)
	requireRefused(t, <-done, "status 404")

	h.serve(map[string]any{"client_id": h.srv.URL + "/second.json", "redirect_uris": []string{"https://client.example/cb"}})
	_, err = docs.Lookup(context.Background(), h.srv.URL+"/second.json")
	require.NoError(t, err, "a busy answer is not kept")
}

func TestDocuments_ACanceledRequestIsNotARefusal(t *testing.T) {
	h := newDocumentHost(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	h.handle(func(http.ResponseWriter, *http.Request) { <-release })
	docs := h.documents(testDocumentsConfig())

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	_, err := docs.Lookup(ctx, h.id())
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, docs.cache)
}

func TestDocumentClients_SendsOnlyHTTPSIdsToTheDocuments(t *testing.T) {
	h := newDocumentHost(t)
	clients := DocumentClients(h.documents(testDocumentsConfig()))

	builtin, err := clients.Lookup(context.Background(), BuiltinClientID)
	require.NoError(t, err)
	assert.True(t, builtin.Loopback)

	for _, id := range []string{"", "other", "http://client.example/client.json", "HTTPS://client.example/client.json", "ftp://client.example/x"} {
		_, err := clients.Lookup(context.Background(), id)
		assert.ErrorIs(t, err, ErrUnknownClient, id)
	}
	assert.Zero(t, h.hits.Load())

	client, err := clients.Lookup(context.Background(), h.id())
	require.NoError(t, err)
	assert.Equal(t, "Example Client", client.Name)
}
