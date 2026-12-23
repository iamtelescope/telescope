package integration

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type auditLog struct {
	s    store.Store
	from time.Time
}

func newAuditLog(t *testing.T) auditLog {
	return auditLog{s: requireStore(t), from: time.Now().Add(-time.Minute)}
}

func (l auditLog) list(t *testing.T, p store.AuditListParams) []store.AuditEvent {
	t.Helper()
	p.From, p.To, p.Limit = l.from, time.Now().Add(time.Minute), 200
	rows, err := l.s.ListAuditEventsPage(context.Background(), p)
	require.NoError(t, err)
	return rows
}

func (l auditLog) of(t *testing.T, u store.User) []store.AuditEvent {
	t.Helper()
	return l.list(t, store.AuditListParams{Target: &store.AuditTarget{Kind: audit.TargetUser, ID: u.ID}})
}

func TestAuditAuth_LocalSignInFailureAndSignOut(t *testing.T) {
	l := newAuditLog(t)
	u := testutil.CreateLocalUser(t, l.s, testutil.UniqueUsername(t), "p@ssword12")
	ts, client := testutil.NewServer(t, testutil.NewRouter(t, l.s))

	post := func(path string, form url.Values) int {
		t.Helper()
		resp, err := testutil.PostForm(t, ts, client, path, form)
		require.NoError(t, err)
		resp.Body.Close()
		return resp.StatusCode
	}
	assert.Equal(t, http.StatusUnauthorized, post("/login", url.Values{"username": {u.Username}, "password": {"wrong-password"}}))
	nobody := testutil.UniqueUsername(t)
	assert.Equal(t, http.StatusUnauthorized, post("/login", url.Values{"username": {nobody}, "password": {"wrong-password"}}))
	assert.Equal(t, http.StatusSeeOther, post("/login", url.Values{"username": {u.Username}, "password": {"p@ssword12"}}))
	assert.Equal(t, http.StatusSeeOther, post("/logout", nil))
	assert.Equal(t, http.StatusSeeOther, post("/logout", nil))

	rows := l.of(t, u)
	require.Equal(t, []string{"user.login.failed", "user.login", "user.logout"}, actions(rows),
		"a second sign-out with no session records nothing")
	failed, in, out := rows[0], rows[1], rows[2]
	assert.Equal(t, audit.ActorAnonymous, failed.ActorKind)
	assert.Equal(t, "bad_password", *failed.Reason)
	assert.Equal(t, audit.CategoryActivity, failed.Category)
	assert.Equal(t, audit.ActorUser, in.ActorKind)
	assert.Equal(t, u.ID, *in.ActorID)
	assert.Equal(t, audit.ViaUI, in.Via)
	assert.Equal(t, store.ProviderLocal, detail(t, in, "provider"))
	assert.Equal(t, audit.CategoryActivity, out.Category)

	assert.Empty(t, l.list(t, store.AuditListParams{Where: "target_slug = '" + nobody + "'"}),
		"a name with no account behind it stays in the server log only")
}

func TestAuditAuth_InactiveAccountAndInviteRedeem(t *testing.T) {
	l := newAuditLog(t)
	ts, client := testutil.NewServer(t, testutil.NewRouter(t, l.s))
	ctx := context.Background()

	off := testutil.CreateLocalUser(t, l.s, testutil.UniqueUsername(t), "p@ssword12")
	require.NoError(t, l.s.SetUserActive(ctx, off.ID, false))
	resp, err := testutil.PostForm(t, ts, client, "/login", url.Values{"username": {off.Username}, "password": {"p@ssword12"}})
	require.NoError(t, err)
	resp.Body.Close()
	rows := l.of(t, off)
	require.Equal(t, []string{"user.login.failed"}, actions(rows))
	assert.Equal(t, "inactive_user", *rows[0].Reason)

	invited, code := createPendingInviteUser(t, l.s)
	resp, err = testutil.PostForm(t, ts, client, "/set-password", url.Values{
		"username": {invited.Username}, "code": {code}, "new_password": {"brand-new-pass"}, "confirm_password": {"brand-new-pass"},
	})
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	rows = l.of(t, invited)
	require.Equal(t, []string{"user.invite.redeem", "user.login"}, actions(rows))
	assert.Equal(t, audit.ActorAnonymous, rows[0].ActorKind, "nobody is signed in while the invite is redeemed")
	assert.Equal(t, rows[0].RequestID, rows[1].RequestID)
	for _, r := range rows {
		assert.NotContains(t, string(r.Changes)+string(r.Details), code)
	}
}

func TestAuditAuth_GitHubFirstAndLaterSignIns(t *testing.T) {
	l := newAuditLog(t)
	group := testutil.UniqueSlug(t, "dflt")
	t.Cleanup(func() {
		if g, err := l.s.GetGroupBySlug(context.Background(), group); err == nil {
			_ = l.s.DeleteGroup(context.Background(), g.ID)
		}
	})
	stub := newStubGitHub(t)
	ghID := time.Now().UnixNano()
	login := testutil.UniqueUsername(t)
	stub.profileJSON = fmt.Sprintf(`{"id": %d, "login": %q, "name": "Dana One"}`, ghID, login)
	ts, client := testutil.NewServer(t, buildGitHubRouterWith(t, l.s, stub, githubRouterOpts{defaultGroup: group}))
	callback := func() int {
		t.Helper()
		state := stateCookieValue(t, ts, client, "s")
		resp, err := client.Get(fmt.Sprintf("%s/login/github/callback?code=c&state=%s", ts.URL, state))
		require.NoError(t, err)
		resp.Body.Close()
		return resp.StatusCode
	}

	require.Equal(t, http.StatusSeeOther, callback())
	u, err := l.s.GetUserByProvider(context.Background(), "github", fmt.Sprint(ghID))
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.s.DeleteUser(context.Background(), u.ID) })
	stub.profileJSON = fmt.Sprintf(`{"id": %d, "login": %q, "name": "Dana Two"}`, ghID, login)
	require.Equal(t, http.StatusSeeOther, callback())
	require.Equal(t, http.StatusSeeOther, callback())
	require.NoError(t, l.s.SetUserActive(context.Background(), u.ID, false))
	require.Equal(t, http.StatusForbidden, callback())

	rows := l.of(t, u)
	require.Equal(t, []string{"user.create", "user.login", "user.update", "user.login", "user.login", "user.login.failed"}, actions(rows),
		"a sign-in with the same profile updates nothing")
	assert.Equal(t, u.ID, *rows[0].ActorID, "the first sign-in creates the account on its own behalf")
	assert.Equal(t, "first sign-in with github", *rows[0].Reason)
	assert.JSONEq(t, `{"first_name": {"old": "Dana One", "new": "Dana Two"}}`, string(rows[2].Changes))
	assert.Equal(t, "inactive_user", *rows[5].Reason)

	g, err := l.s.GetGroupBySlug(context.Background(), group)
	require.NoError(t, err)
	inGroup := l.list(t, store.AuditListParams{Target: &store.AuditTarget{Kind: audit.TargetGroup, ID: g.ID}})
	require.Equal(t, []string{"group.create", "group.member.add"}, actions(inGroup), "the member joins once")
	for _, r := range inGroup {
		assert.Equal(t, audit.ActorSystem, r.ActorKind)
		assert.Equal(t, "default group for github", *r.Reason)
	}
	assert.Equal(t, rows[0].RequestID, inGroup[0].RequestID, "the account, its group and the session are one sign-in")
}

func TestAuditAuth_FirstUserSignUp(t *testing.T) {
	l := newAuditLog(t)
	testutil.TruncateAll(t, l.s)
	t.Cleanup(func() { testutil.TruncateAll(t, l.s) })
	ts, client := testutil.NewServer(t, testutil.NewRouter(t, l.s))

	resp, err := testutil.PostForm(t, ts, client, "/signup", url.Values{"username": {"first"}, "password": {"p@ssword12"}})
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	all := l.list(t, store.AuditListParams{})
	require.Equal(t, []string{"user.create", "group.create", "global.role.grant", "group.member.add", "user.login"}, actions(all))
	for _, r := range all[:4] {
		assert.Equal(t, audit.ActorSystem, r.ActorKind)
		assert.Equal(t, "first user sign-up", *r.Reason)
	}
	assert.Equal(t, rbac.AdminGroupSlug, *all[2].SubjectName)
	assert.Equal(t, "first", *all[3].SubjectName)
	assert.Equal(t, audit.ActorUser, all[4].ActorKind)
}

func TestAuditAuth_SystemCommands(t *testing.T) {
	l := newAuditLog(t)
	ctx := context.Background()
	rec := testutil.AuditRecorder()
	name := testutil.UniqueUsername(t)
	hash := testutil.PasswordHash(t, "p@ssword12")

	dropAdminsGroupAfter(t, l.s)
	u, err := users.CreateBySystem(ctx, l.s, rec, store.CreateUserParams{
		Username: name, Provider: store.ProviderLocal, IsActive: true, PasswordHash: &hash,
	}, true, "telescope user create")
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.s.DeleteUser(ctx, u.ID) })
	for range 2 {
		_, err := auth.CreateSession(ctx, l.s, u.ID)
		require.NoError(t, err)
	}
	issueToken(t, l.s, u.ID, store.APITokenModeFull, nil)
	require.NoError(t, users.SetPasswordBySystem(ctx, l.s, rec, u, hash, true, "telescope user set-password"))
	require.NoError(t, users.GrantAdminBySystem(ctx, l.s, rec, u, "telescope user grant-admin"))

	rows := l.of(t, u)
	require.Equal(t, []string{"user.create", "user.password.set", "user.sessions.revoke", "user.token.revoke"}, actions(rows))
	for _, r := range rows {
		assert.Equal(t, audit.ActorSystem, r.ActorKind)
		assert.Equal(t, audit.ViaSystem, r.Via)
		assert.NotContains(t, string(r.Changes)+string(r.Details), hash)
	}
	assert.Equal(t, float64(2), detail(t, rows[2], "sessions"))

	joined := l.list(t, store.AuditListParams{Where: "action = 'group.member.add' AND subject_name = '" + name + "'"})
	require.Len(t, joined, 1, "grant-admin on an admin changes nothing and records nothing")
	assert.Equal(t, "telescope user create", *joined[0].Reason)
}

func TestAuditAuth_DefaultGroupsAtStartup(t *testing.T) {
	l := newAuditLog(t)
	ctx := context.Background()
	slug := testutil.UniqueSlug(t, "dflt")
	t.Cleanup(func() {
		if g, err := l.s.GetGroupBySlug(ctx, slug); err == nil {
			_ = l.s.DeleteGroup(ctx, g.ID)
		}
	})
	logger := slog.New(slog.DiscardHandler)
	for range 2 {
		require.NoError(t, auth.EnsureDefaultGroups(ctx, l.s, testutil.AuditRecorder(), logger, map[string]string{"oidc:kc": slug}))
	}
	g, err := l.s.GetGroupBySlug(ctx, slug)
	require.NoError(t, err)
	rows := l.list(t, store.AuditListParams{Target: &store.AuditTarget{Kind: audit.TargetGroup, ID: g.ID}})
	require.Equal(t, []string{"group.create"}, actions(rows), "a restart finds the group and records nothing")
	assert.Equal(t, audit.ViaSystem, rows[0].Via)
	assert.Equal(t, "default group for oidc:kc", *rows[0].Reason)
}

func TestAuditAuth_MappedGroupsAtStartup(t *testing.T) {
	l := newAuditLog(t)
	ctx := context.Background()
	logger := testutil.SilentLogger()
	fresh, existing := testutil.UniqueGroupName(t), testutil.UniqueGroupName(t)
	have, err := l.s.CreateGroup(ctx, existing, "Kept Name")
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.s.DeleteGroup(ctx, have.ID) })

	for range 2 {
		require.NoError(t, auth.EnsureMappedGroups(ctx, l.s, testutil.AuditRecorder(), logger,
			map[string][]string{"oidc:kc": {fresh, existing}}))
	}
	g, err := l.s.GetGroupBySlug(ctx, fresh)
	require.NoError(t, err, "a group of group_mapping is made when the server starts")
	t.Cleanup(func() { _ = l.s.DeleteGroup(ctx, g.ID) })

	rows := l.list(t, store.AuditListParams{Target: &store.AuditTarget{Kind: audit.TargetGroup, ID: g.ID}})
	require.Equal(t, []string{"group.create"}, actions(rows), "one record, the second start changes nothing")
	assert.Equal(t, audit.ActorSystem, rows[0].ActorKind)
	assert.Equal(t, "group mapping of oidc:kc", *rows[0].Reason)

	kept, err := l.s.GetGroupBySlug(ctx, existing)
	require.NoError(t, err)
	assert.Equal(t, "Kept Name", kept.Name, "a group that exists is not touched")
	assert.Empty(t, l.list(t, store.AuditListParams{Target: &store.AuditTarget{Kind: audit.TargetGroup, ID: kept.ID}}))

	withRoles, err := l.s.GetGroupWithDetailsByID(ctx, g.ID)
	require.NoError(t, err)
	assert.Empty(t, withRoles.Roles, "the new group gives no role")
}
