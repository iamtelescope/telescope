package integration

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func grantSubjectPicker(t *testing.T, s store.Store, userID int64) {
	t.Helper()
	connID := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueSlug(t, "pick"), `{}`)
	sourceID := testutil.CreateSource(t, s, "clickhouse", testutil.UniqueSlug(t, "picks"), &connID)
	testutil.GrantSourceRoleToUserFixture(t, s, sourceID, userID, rbac.RoleSourceEditor)
}

func TestSubjectPicker_OnlyForThoseWhoCanGiveSomething(t *testing.T) {
	s := requireStore(t)
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	connID := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueSlug(t, "pc"), `{}`)
	sourceID := testutil.CreateSource(t, s, "clickhouse", testutil.UniqueSlug(t, "pcs"), &connID)

	login := func(setup func(store.User)) *http.Client {
		name := testutil.UniqueUsername(t)
		u := testutil.CreateLocalUser(t, s, name, "p@ssword12")
		if setup != nil {
			setup(u)
		}
		client := newCookieClient(t)
		loginAsUser(t, srv, client, name, "p@ssword12")
		return client
	}
	adminName := testutil.UniqueUsername(t)
	testutil.CreateAdminUser(t, s, adminName, "p@ssword12")
	admin := newCookieClient(t)
	loginAsUser(t, srv, admin, adminName, "p@ssword12")

	cases := map[string]struct {
		client *http.Client
		allow  bool
	}{
		"no role at all": {login(nil), false},
		"source user": {login(func(u store.User) {
			testutil.GrantSourceRoleToUserFixture(t, s, sourceID, u.ID, rbac.RoleSourceUser)
		}), false},
		"source viewer": {login(func(u store.User) {
			testutil.GrantSourceRoleToUserFixture(t, s, sourceID, u.ID, rbac.RoleSourceViewer)
		}), false},
		"source editor": {login(func(u store.User) {
			testutil.GrantSourceRoleToUserFixture(t, s, sourceID, u.ID, rbac.RoleSourceEditor)
		}), true},
		"source owner": {login(func(u store.User) {
			testutil.GrantSourceRoleToUserFixture(t, s, sourceID, u.ID, rbac.RoleSourceOwner)
		}), true},
		"connection editor": {login(func(u store.User) {
			testutil.GrantConnectionRoleToUserFixture(t, s, connID, u.ID, rbac.RoleConnectionEditor)
		}), true},
		"service account owner": {login(func(u store.User) {
			grpcServiceAccount(t, s, u.ID)
		}), true},
		"admin": {admin, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			for _, path := range []string{"/ui/v1/rbac/simple-users", "/ui/v1/rbac/simple-groups"} {
				if tc.allow {
					p := getRBACPage(t, srv.URL, tc.client, path, url.Values{})
					require.True(t, p.Result, "%s: %v", path, p.Errors)
					continue
				}
				resp, err := tc.client.Get(srv.URL + path)
				require.NoError(t, err)
				env := decodeEnvelope(t, readAndClose(t, resp))
				assert.Equal(t, http.StatusForbidden, resp.StatusCode, "%s must refuse someone who can give nothing", path)
				assert.Equal(t, []string{"insufficient permissions"}, env.Errors, path)
			}
		})
	}
}
