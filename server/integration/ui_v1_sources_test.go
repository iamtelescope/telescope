package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
)

type uiSourceRoleBinding struct {
	User *struct {
		ID        int64  `json:"id"`
		Username  string `json:"username"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		IsActive  bool   `json:"is_active"`
	} `json:"user"`
	Group *struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"group"`
	Role string `json:"role"`
}

type uiSavedView struct {
	ID          int64  `json:"id"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	SourceID    int64  `json:"source"`
	User        *struct {
		ID        int64  `json:"id"`
		Username  string `json:"username"`
		FirstName string `json:"first_name"`
	} `json:"user"`
	Scope       string          `json:"scope"`
	Shared      bool            `json:"shared"`
	Data        json.RawMessage `json:"data"`
	Permissions []string        `json:"permissions"`
	Kind        string          `json:"kind"`
}

func TestUIv1Sources_AuthGate(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	resp, err := http.Get(srv.URL + "/ui/v1/sources")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode,
		"unauth /ui/v1/sources must 401: %s", body)
}

func TestUIv1Sources_FullCRUD(t *testing.T) {
	s := requireStore(t)
	adminUsername := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")
	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t), validClickhouseData)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	resp, err := adminClient.Get(srv.URL + "/ui/v1/sources")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var listEnv struct {
		Data struct {
			Items []sourceListEntry `json:"items"`
			Total int               `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &listEnv))
	assert.Empty(t, listEnv.Data.Items)
	assert.Zero(t, listEnv.Data.Total)

	createBody := map[string]any{
		"kind":                   "clickhouse",
		"slug":                   "prod-logs",
		"name":                   "Prod logs",
		"time_column":            "ts",
		"severity_column":        "severity",
		"default_chosen_columns": []string{"ts"},
		"columns":                json.RawMessage(validClickhouseColumns),
		"connection":             testutil.ConnectionSlug(t, s, connID),
		"data":                   json.RawMessage(validClickhouseSourceData),
	}
	resp, err = postJSON(t, srv, adminClient, "/ui/v1/sources", createBody)
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	env := decodeEnvelope(t, body)
	require.True(t, env.Result, "create must succeed: %s", body)

	resp, err = adminClient.Get(srv.URL + "/ui/v1/sources/prod-logs")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var det struct {
		Data sourceListEntry `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &det))
	assert.Equal(t, "prod-logs", det.Data.Slug)

	resp, err = patchJSON(t, srv, adminClient, "/ui/v1/sources/prod-logs",
		map[string]any{
			"kind":                   "clickhouse",
			"slug":                   "prod-logs",
			"name":                   "Prod logs (renamed)",
			"time_column":            "ts",
			"severity_column":        "severity",
			"default_chosen_columns": []string{"ts"},
			"columns":                json.RawMessage(validClickhouseColumns),
			"connection":             testutil.ConnectionSlug(t, s, connID),
			"data":                   json.RawMessage(validClickhouseSourceData),
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result, "patch must succeed: %s", body)

	resp, err = deleteRequest(t, srv, adminClient, "/ui/v1/sources/prod-logs")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result)
	assert.Contains(t, env.Messages[0], "has been deleted")
}

func TestUIv1Sources_Update_CannotRepointToUnusableConnection(t *testing.T) {
	s := requireStore(t)
	editorName := testutil.UniqueUsername(t)
	editor := testutil.CreateLocalUser(t, s, editorName, "p@ssword12")

	connA := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueGroupName(t), validClickhouseData)
	connB := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueGroupName(t), validClickhouseData)
	connC := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueGroupName(t), validClickhouseData)

	srcID := testutil.CreateSource(t, s, "clickhouse", "repoint-src", &connA)

	testutil.GrantSourceRoleToUserFixture(t, s, srcID, editor.ID, "tlsc-owner")

	testutil.GrantConnectionRoleToUserFixture(t, s, connC, editor.ID, "tlsc-user")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, editorName, "p@ssword12")

	patchBody := func(connID int64) map[string]any {
		return map[string]any{
			"kind":                   "clickhouse",
			"slug":                   "repoint-src",
			"name":                   "Repoint",
			"time_column":            "ts",
			"severity_column":        "severity",
			"default_chosen_columns": []string{"ts"},
			"columns":                json.RawMessage(validClickhouseColumns),
			"connection":             testutil.ConnectionSlug(t, s, connID),
			"data":                   json.RawMessage(validClickhouseSourceData),
		}
	}

	resp, err := patchJSON(t, srv, client, "/ui/v1/sources/repoint-src", patchBody(connB))
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result,
		"repointing a source at an unusable connection must fail: %s", body)
	assert.NotEmpty(t, env.Validation.Columns["connection"],
		"must surface a connection-permission field error: %s", body)

	resp, err = patchJSON(t, srv, client, "/ui/v1/sources/repoint-src", patchBody(connC))
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result,
		"repointing to a connection the editor CAN use must succeed: %s", body)
}

func TestUIv1Sources_RoleBindings(t *testing.T) {
	s := requireStore(t)
	adminUsername := testutil.UniqueUsername(t)
	nonAdminUsername := testutil.UniqueUsername(t)
	groupName := testutil.UniqueGroupName(t)
	admin := testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")
	_ = testutil.CreateLocalUser(t, s, nonAdminUsername, "p@ssword12")
	groupID := testutil.CreateGroup(t, s, groupName)
	_ = groupID

	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t), validClickhouseData)
	srcID := testutil.CreateSource(t, s, "clickhouse", "src-1", &connID)
	testutil.GrantSourceRoleToUserFixture(t, s, srcID, admin.ID, "tlsc-owner")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	resp, err := adminClient.Get(srv.URL + "/ui/v1/sources/src-1/role-bindings?subject=user")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var rbEnv struct {
		Data struct {
			Items []uiSourceRoleBinding `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &rbEnv))
	require.NotEmpty(t, rbEnv.Data.Items)

	resp, err = postJSON(t, srv, adminClient,
		"/ui/v1/sources/src-1/grant-role",
		map[string]any{
			"subject": map[string]string{"kind": "user", "name": nonAdminUsername},
			"role":    "tlsc-viewer",
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	require.True(t, env.Result, body)
	assert.Contains(t, env.Messages, "Role has been granted")

	resp, err = postJSON(t, srv, adminClient,
		"/ui/v1/sources/src-1/grant-role",
		map[string]any{
			"subject": map[string]string{"kind": "user", "name": nonAdminUsername},
			"role":    "tlsc-viewer",
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result, body)

	resp, err = postJSON(t, srv, adminClient,
		"/ui/v1/sources/src-1/grant-role",
		map[string]any{
			"subject": map[string]string{"kind": "group", "name": groupName},
			"role":    "tlsc-user",
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result, body)

	resp, err = postJSON(t, srv, adminClient,
		"/ui/v1/sources/src-1/revoke-role",
		map[string]any{
			"subject": map[string]string{"kind": "user", "name": nonAdminUsername},
			"role":    "tlsc-viewer",
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result)
	assert.Contains(t, env.Messages, "Grant has been revoked")

	resp, err = postJSON(t, srv, adminClient,
		"/ui/v1/sources/src-1/revoke-role",
		map[string]any{
			"subject": map[string]string{"kind": "user", "name": nonAdminUsername},
			"role":    "tlsc-viewer",
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result)
	assert.Contains(t, env.Messages, "Grant does not exist")
}

func TestUIv1Sources_SavedViews(t *testing.T) {
	s := requireStore(t)
	aliceUsername := testutil.UniqueUsername(t)
	bobUsername := testutil.UniqueUsername(t)
	alice := testutil.CreateAdminUser(t, s, aliceUsername, "p@ssword12")
	bob := testutil.CreateAdminUser(t, s, bobUsername, "p@ssword12")
	_ = alice
	_ = bob

	connID := testutil.CreateConnection(t, s, "clickhouse",
		testutil.UniqueGroupName(t), validClickhouseData)
	srcID := testutil.CreateSource(t, s, "clickhouse", "ch-1", &connID)
	_ = srcID
	testutil.SetSourceConfig(t, s, "ch-1", "t", `{"t": {"type": "DateTime"}, "x": {"type": "Bool"}}`, `{}`)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	aliceClient := newCookieClient(t)
	loginAsUser(t, srv, aliceClient, aliceUsername, "p@ssword12")
	bobClient := newCookieClient(t)
	loginAsUser(t, srv, bobClient, bobUsername, "p@ssword12")

	resp, err := postJSON(t, srv, aliceClient, "/ui/v1/sources/ch-1/saved-views",
		map[string]any{
			"scope":       "personal",
			"name":        "Alice private",
			"description": "mine only",
			"shared":      false,
			"data":        json.RawMessage(`{"query":"x"}`),
		})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	env := decodeEnvelope(t, body)
	require.True(t, env.Result, "create personal must succeed: %s", body)
	var aliceCreated struct {
		Data uiSavedView `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &aliceCreated))
	require.NotEmpty(t, aliceCreated.Data.Slug)
	assert.Equal(t, "personal", aliceCreated.Data.Scope)
	assert.Equal(t, "user", aliceCreated.Data.Kind, "owner sees kind=user")
	assert.ElementsMatch(t, []string{"edit", "read"}, aliceCreated.Data.Permissions)

	resp, err = postJSON(t, srv, aliceClient, "/ui/v1/sources/ch-1/saved-views",
		map[string]any{
			"scope":       "personal",
			"name":        "Alice shared",
			"description": "anyone can read",
			"shared":      true,
			"data":        json.RawMessage(`{"q":"shared"}`),
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result, body)
	var aliceShared struct {
		Data uiSavedView `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &aliceShared))

	resp, err = postJSON(t, srv, aliceClient, "/ui/v1/sources/ch-1/saved-views",
		map[string]any{
			"scope":       "source",
			"name":        "Org wide",
			"description": "everyone reads",
			"shared":      false,
			"data":        json.RawMessage(`{"q":"source"}`),
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result, body)
	var sourceView struct {
		Data uiSavedView `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &sourceView))
	assert.Equal(t, "source", sourceView.Data.Kind)

	resp, err = aliceClient.Get(srv.URL + "/ui/v1/sources/ch-1/saved-views")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	var listEnv struct {
		Data struct {
			Items []uiSavedView `json:"items"`
			Total int           `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &listEnv))
	assert.Len(t, listEnv.Data.Items, 3, "alice sees all 3 views she created")
	assert.Equal(t, 3, listEnv.Data.Total)

	resp, err = bobClient.Get(srv.URL + "/ui/v1/sources/ch-1/saved-views")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	listEnv.Data.Items = nil
	require.NoError(t, json.Unmarshal(body, &listEnv))
	assert.Len(t, listEnv.Data.Items, 2,
		"bob sees alice's shared + source-scope but NOT her private personal")
	assert.Equal(t, 2, listEnv.Data.Total, "the count must not include views bob cannot see")
	for _, v := range listEnv.Data.Items {
		assert.NotEqual(t, "Alice private", v.Name,
			"alice's private view must NOT appear in bob's list")
	}

	resp, err = bobClient.Get(srv.URL +
		fmt.Sprintf("/ui/v1/sources/ch-1/saved-views/%s", aliceCreated.Data.Slug))
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "saved view not found",
		"non-owner sees same error wording as missing slug")

	resp, err = bobClient.Get(srv.URL +
		fmt.Sprintf("/ui/v1/sources/ch-1/saved-views/%s", aliceShared.Data.Slug))
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var bobSees struct {
		Data uiSavedView `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &bobSees))
	assert.Equal(t, "shared", bobSees.Data.Kind)
	assert.Equal(t, []string{"read"}, bobSees.Data.Permissions,
		"non-owner of shared personal view gets read only")

	resp, err = patchJSON(t, srv, aliceClient,
		fmt.Sprintf("/ui/v1/sources/ch-1/saved-views/%s", aliceCreated.Data.Slug),
		map[string]any{
			"scope":       "personal",
			"name":        "Alice private (v2)",
			"description": "updated",
			"shared":      false,
			"data":        json.RawMessage(`{"q":"updated"}`),
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result, body)

	resp, err = patchJSON(t, srv, bobClient,
		fmt.Sprintf("/ui/v1/sources/ch-1/saved-views/%s", aliceShared.Data.Slug),
		map[string]any{
			"scope":       "personal",
			"name":        "hijacked",
			"description": "",
			"shared":      true,
			"data":        json.RawMessage(`{"q":"x"}`),
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "insufficient permissions",
		"non-owner can't edit a personal-scope view they don't own")

	resp, err = patchJSON(t, srv, bobClient,
		fmt.Sprintf("/ui/v1/sources/ch-1/saved-views/%s", aliceShared.Data.Slug),
		map[string]any{
			"scope":       "source",
			"name":        "promoted by bob",
			"description": "",
			"shared":      true,
			"data":        json.RawMessage(`{"q":"x"}`),
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "insufficient permissions",
		"non-owner with Source.EDIT must not promote another user's personal view to source scope")

	resp, err = aliceClient.Get(srv.URL +
		fmt.Sprintf("/ui/v1/sources/ch-1/saved-views/%s", aliceShared.Data.Slug))
	require.NoError(t, err)
	body = readAndClose(t, resp)
	var stillPersonal struct {
		Data uiSavedView `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &stillPersonal))
	assert.Equal(t, "personal", stillPersonal.Data.Scope,
		"the view must remain personal after the blocked promotion")

	resp, err = deleteRequest(t, srv, aliceClient,
		fmt.Sprintf("/ui/v1/sources/ch-1/saved-views/%s", aliceCreated.Data.Slug))
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result)
	assert.Contains(t, env.Messages[0], "has been deleted")

	resp, err = postJSON(t, srv, aliceClient, "/ui/v1/sources/ch-1/saved-views",
		map[string]any{
			"scope":  "personal",
			"name":   "",
			"shared": false,
			"data":   json.RawMessage(`{}`),
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result)
	assert.Contains(t, env.Validation.Columns["name"], "may not be blank")

	resp, err = postJSON(t, srv, aliceClient, "/ui/v1/sources/ch-1/saved-views",
		map[string]any{
			"scope":  "nonsense",
			"name":   "x",
			"shared": false,
			"data":   json.RawMessage(`{}`),
		})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.False(t, env.Validation.Result)
	assert.Contains(t, env.Validation.Columns["scope"], "not a valid choice")
}

func TestUIv1Sources_SavedViews_MissingSource(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, username, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := client.Get(srv.URL + "/ui/v1/sources/ghost/saved-views")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	env := decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "source not found")
}

// Attaching a connection is what needs a grant on it. Requiring one on every
// edit made the Source Editor and Source Owner roles unusable on their own:
// neither carries a connection permission, and no source role does, so the
// holder could not change a name or a column on a source whose connection they
// were not touching.
func TestUIv1Sources_Update_KeepingTheConnectionNeedsNoConnectionGrant(t *testing.T) {
	s := requireStore(t)
	editorName := testutil.UniqueUsername(t)
	editor := testutil.CreateLocalUser(t, s, editorName, "p@ssword12")

	conn := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueGroupName(t), validClickhouseData)
	srcID := testutil.CreateSource(t, s, "clickhouse", "keep-conn-src", &conn)
	testutil.GrantSourceRoleToUserFixture(t, s, srcID, editor.ID, "tlsc-editor")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, editorName, "p@ssword12")

	resp, err := patchJSON(t, srv, client, "/ui/v1/sources/keep-conn-src", map[string]any{
		"kind":                   "clickhouse",
		"slug":                   "keep-conn-src",
		"name":                   "Renamed by the editor",
		"description":            "edited without any connection grant",
		"time_column":            "ts",
		"severity_column":        "severity",
		"default_chosen_columns": []string{"ts"},
		"columns":                json.RawMessage(validClickhouseColumns),
		"connection":             testutil.ConnectionSlug(t, s, conn),
		"data":                   json.RawMessage(validClickhouseSourceData),
	})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	env := decodeEnvelope(t, body)
	assert.Empty(t, env.Validation.Columns["connection"],
		"an unchanged connection must not be checked for permission: %s", body)
	require.True(t, env.Result, "source_edit alone must be enough to edit the source: %s", body)
}
