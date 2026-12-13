package integration

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestRBACGroupAddUsers_FullParity(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	nonAdminUsername := testutil.UniqueUsername(t)
	groupName := testutil.UniqueGroupName(t)

	admin := testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")
	memberA := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	memberB := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	_ = testutil.CreateLocalUser(t, s, nonAdminUsername, "p@ssword12")
	groupID := testutil.CreateGroup(t, s, groupName)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	addUsersURL := "/ui/v1/rbac/groups/" + groupName + "/add-users"

	resp, err := postJSON(t, srv, adminClient, addUsersURL,
		map[string]any{"usernames": []string{memberA.Username, memberB.Username}})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "happy add must 200: %s", body)
	env := decodeEnvelope(t, body)
	require.True(t, env.Result)
	assert.Contains(t, env.Messages, "users added to group")

	got := membersOf(t, s, groupID)
	assert.ElementsMatch(t, []int64{memberA.ID, memberB.ID}, got,
		"both users must be in user_groups after add")

	resp, err = postJSON(t, srv, adminClient, addUsersURL,
		map[string]any{"usernames": []string{memberA.Username, memberB.Username}})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result)
	got = membersOf(t, s, groupID)
	assert.ElementsMatch(t, []int64{memberA.ID, memberB.ID}, got,
		"re-add must not duplicate rows (ON CONFLICT DO NOTHING / OR IGNORE)")

	resp, err = postJSON(t, srv, adminClient, addUsersURL,
		map[string]any{"usernames": []string{admin.Username, "no-such-user"}})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	env = decodeEnvelope(t, body)
	assert.False(t, env.Result)
	assert.Contains(t, env.Errors, "user not found",
		"a mistyped name is reported rather than silently dropped")
	assert.ElementsMatch(t, []int64{memberA.ID, memberB.ID}, membersOf(t, s, groupID),
		"one unknown name stops the whole change")

	resp, err = postJSON(t, srv, adminClient, addUsersURL,
		map[string]any{"usernames": []string{admin.Username}})
	require.NoError(t, err)
	require.True(t, decodeEnvelope(t, readAndClose(t, resp)).Result)
	got = membersOf(t, s, groupID)
	assert.ElementsMatch(t, []int64{memberA.ID, memberB.ID, admin.ID}, got)

	resp, err = postJSON(t, srv, adminClient, addUsersURL,
		map[string]any{"usernames": []string{}})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result, "an empty list is a no-op success")
	got = membersOf(t, s, groupID)
	assert.Len(t, got, 3, "membership unchanged after empty add")

	resp, err = postJSON(t, srv, adminClient, "/ui/v1/rbac/groups/no-such-group/add-users",
		map[string]any{"usernames": []string{memberA.Username}})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "group not found")

	nonAdminClient := newCookieClient(t)
	loginAsUser(t, srv, nonAdminClient, nonAdminUsername, "p@ssword12")
	resp, err = postJSON(t, srv, nonAdminClient, addUsersURL,
		map[string]any{"usernames": []string{memberA.Username}})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusForbidden, resp.StatusCode,
		"non-admin must 403: %s", body)
}

func membersOf(t *testing.T, s any, groupID int64) []int64 {
	t.Helper()
	ss, ok := s.(*pgstore.Store)
	if !ok {
		t.Fatalf("membersOf: unsupported store type %T", s)
	}
	var ids []int64
	rows, err := ss.Pool().Query(context.Background(),
		`SELECT user_id FROM user_groups WHERE group_id = $1`, groupID)
	require.NoError(t, err)
	defer rows.Close()
	for rows.Next() {
		var id int64
		require.NoError(t, rows.Scan(&id))
		ids = append(ids, id)
	}
	require.NoError(t, rows.Err())
	return ids
}
