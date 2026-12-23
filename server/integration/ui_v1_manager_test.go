package integration

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

func TestUIv1Manager_AManagedConnectionChangesOnlyWithTheHeader(t *testing.T) {
	s := requireStore(t)
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	client := newCookieClient(t)
	loginAsUser(t, srv, client, admin.Username, "p@ssword12")
	slug := testutil.UniqueSlug(t, "tf-conn")
	id, _ := createConnectionViaAPI(t, s, srv, client, map[string]any{
		"kind": "docker", "slug": slug, "name": slug, "data": map[string]any{"address": "unix:///var/run/docker.sock"},
	})
	age(t, s, `UPDATE connections SET managed_by = 'terraform' WHERE id = $1`, id)

	send := func(method string, body any, ignore bool) rbacResponseEnvelope {
		t.Helper()
		csrf := testutil.EnsureCSRFToken(t, srv, client)
		var raw []byte
		if body != nil {
			var err error
			raw, err = json.Marshal(body)
			require.NoError(t, err)
		}
		req, err := http.NewRequest(method, srv.URL+"/ui/v1/connections/"+slug, bytes.NewReader(raw))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRFToken", csrf)
		if ignore {
			req.Header.Set(webresp.IgnoreManagerHeader, "true")
		}
		resp, err := client.Do(req)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		return decodeEnvelope(t, readAndClose(t, resp))
	}
	change := map[string]any{"kind": "docker", "slug": slug, "name": slug, "description": "from the UI"}

	refused := send(http.MethodPatch, change, false)
	assert.False(t, refused.Result)
	assert.Equal(t, []string{`the object is managed by "terraform"`}, refused.Errors)
	assert.JSONEq(t, `{"managed":{"manager":"terraform"}}`, string(refused.Data))

	confirmed := send(http.MethodPatch, change, true)
	assert.True(t, confirmed.Result, confirmed.Errors)

	gone := send(http.MethodDelete, nil, false)
	assert.False(t, gone.Result)
	assert.Contains(t, string(gone.Data), "terraform")
	assert.True(t, send(http.MethodDelete, nil, true).Result)
}
