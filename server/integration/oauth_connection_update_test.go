package integration

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	oauthdomain "github.com/iamtelescope/telescope/internal/domain/oauth"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func (f *oauthFixture) onlyConnection(t *testing.T) oauthdomain.Connection {
	t.Helper()
	found, err := f.svc.Connections(context.Background(), f.caller, oauthdomain.ListQuery{})
	require.NoError(t, err)
	require.Len(t, found.Items, 1)
	return found.Items[0]
}

func (f *oauthFixture) ownedSource(t *testing.T, prefix string) string {
	t.Helper()
	slug := testutil.UniqueSlug(t, prefix)
	testutil.GrantSourceRoleToUserFixture(t, f.s, testutil.CreateSource(t, f.s, "docker", slug, nil), f.user.ID, "tlsc-owner")
	return slug
}

func TestOAuth_TheNameGivenAtTheConsentIsTheNameOfTheConnection(t *testing.T) {
	f := newOAuthFixture(t)
	f.grant(t, oauthdomain.Grant{Set: oauthdomain.SetExplore, Name: "  The agent of my laptop  "})
	c := f.onlyConnection(t)
	assert.Equal(t, "The agent of my laptop", c.Name)
	assert.Contains(t, c.Slug, "the-agent-of-my-laptop")

	plain := newOAuthFixture(t)
	plain.grant(t, oauthdomain.Grant{Set: oauthdomain.SetExplore})
	assert.Equal(t, "Local MCP client", plain.onlyConnection(t).Name, "no name given: the name of the client")

	id := f.request(t)
	_, errs, err := f.svc.Approve(context.Background(), f.caller, id, oauthdomain.Grant{Set: oauthdomain.SetExplore, Name: "a\x00b"})
	require.NoError(t, err)
	assert.Contains(t, errs, "name")
}

func TestOAuth_AConnectionGetsASourceMoreAndTheSameTokenReachesItAtOnce(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	first, second := f.ownedSource(t, "first"), f.ownedSource(t, "second")
	tokens := f.grant(t, oauthdomain.Grant{Set: oauthdomain.SetExplore, Sources: []string{first}})
	before := f.onlyConnection(t)
	require.Equal(t, map[string][]string{"source:" + first: {"read", "use"}}, f.scopes(t))

	errs, err := f.svc.UpdateConnection(ctx, f.caller, before.Slug, oauthdomain.Grant{
		Name: "Both sources", Set: oauthdomain.SetExplore, Sources: []string{first, second},
	})
	require.NoError(t, err)
	require.Empty(t, errs)

	assert.Equal(t, map[string][]string{
		"source:" + first:  {"read", "use"},
		"source:" + second: {"read", "use"},
	}, f.scopes(t))
	after := f.onlyConnection(t)
	assert.Equal(t, "Both sources", after.Name)
	assert.Equal(t, before.Slug, after.Slug, "the slug is the address and does not follow the name")
	assert.Equal(t, before.CreatedAt, after.CreatedAt)
	require.NoError(t, f.check(tokens.AccessToken), "the client keeps its token")
	refreshed, err := f.refresh(tokens.RefreshToken)
	require.NoError(t, err, "and its refresh token")
	require.NoError(t, f.check(refreshed.AccessToken))

	assert.Contains(t, f.audited(t), "user.mcp_connection.update")
	var changes string
	require.NoError(t, pool(t, f.s).Pool().QueryRow(ctx, `
		SELECT changes::text FROM audit_events
		WHERE target_id = $1 AND action = 'user.mcp_connection.update'`, f.user.ID).Scan(&changes))
	assert.Contains(t, changes, second, "the audit row says which source was added")
	assert.Contains(t, changes, "Both sources")
}

func TestOAuth_AConnectionMovesBetweenTheSets(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	tokens := f.grant(t, oauthdomain.Grant{Set: oauthdomain.SetExplore})
	slug := f.onlyConnection(t).Slug

	until := in(30 * time.Minute)
	errs, err := f.svc.UpdateConnection(ctx, f.caller, slug, oauthdomain.Grant{Name: "n", Set: oauthdomain.SetManage, Until: until})
	require.NoError(t, err)
	require.Empty(t, errs)
	got := f.scopes(t)
	assert.Contains(t, got["source"], "edit")
	assert.Contains(t, got, "connection")
	c := f.onlyConnection(t)
	assert.Equal(t, oauthdomain.SetManage, c.Set)
	require.NotNil(t, c.ExpiresAt)
	assert.WithinDuration(t, *until, *c.ExpiresAt, time.Second)
	assert.Equal(t, int64(1), countRows(t, f.s,
		`SELECT count(*) FROM api_tokens WHERE user_id = $1 AND access_expires_at <= expires_at`, f.user.ID),
		"the access token in hand does not live past the new end")
	require.NoError(t, f.check(tokens.AccessToken))

	errs, err = f.svc.UpdateConnection(ctx, f.caller, slug, oauthdomain.Grant{Name: "n", Set: oauthdomain.SetExplore})
	require.NoError(t, err)
	require.Empty(t, errs)
	assert.Equal(t, map[string][]string{"source": {"read", "use"}}, f.scopes(t))
	c = f.onlyConnection(t)
	assert.Equal(t, oauthdomain.SetExplore, c.Set)
	assert.Nil(t, c.ExpiresAt)
}

func TestOAuth_AnUpdateKeepsTheRulesOfTheConsent(t *testing.T) {
	f, other := newOAuthFixture(t), newOAuthFixture(t)
	ctx := context.Background()
	mine := f.ownedSource(t, "mine")
	hidden := testutil.UniqueSlug(t, "hidden")
	testutil.CreateSource(t, f.s, "docker", hidden, nil)
	f.grant(t, oauthdomain.Grant{Set: oauthdomain.SetExplore, Sources: []string{mine}})
	slug := f.onlyConnection(t).Slug
	want := f.scopes(t)

	for name, tc := range map[string]struct {
		grant oauthdomain.Grant
		field string
	}{
		"a source the user cannot see": {oauthdomain.Grant{Name: "n", Set: oauthdomain.SetExplore, Sources: []string{mine, hidden}}, "sources"},
		"manage with no end":           {oauthdomain.Grant{Name: "n", Set: oauthdomain.SetManage}, "until"},
		"manage for too long":          {oauthdomain.Grant{Name: "n", Set: oauthdomain.SetManage, Until: in(30 * 24 * time.Hour)}, "until"},
		"an end in the past":           {oauthdomain.Grant{Name: "n", Set: oauthdomain.SetExplore, Until: in(-time.Hour)}, "until"},
		"raw SQL with explore":         {oauthdomain.Grant{Name: "n", Set: oauthdomain.SetExplore, RawQuery: true}, "raw_query"},
		"a set that does not exist":    {oauthdomain.Grant{Name: "n", Set: "everything"}, "set"},
		"no name":                      {oauthdomain.Grant{Name: "  ", Set: oauthdomain.SetExplore}, "name"},
	} {
		errs, err := f.svc.UpdateConnection(ctx, f.caller, slug, tc.grant)
		require.NoError(t, err, name)
		assert.Contains(t, errs, tc.field, name)
	}
	assert.Equal(t, want, f.scopes(t), "a refused update changes nothing")
	assert.NotContains(t, f.audited(t), "user.mcp_connection.update")

	theirs := other.connect(t, nil)
	exec(t, f.s, `UPDATE api_tokens SET slug = 'theirs-only' WHERE user_id = $1`, other.user.ID)
	theirSlug := other.onlyConnection(t).Slug
	require.Equal(t, "theirs-only", theirSlug)
	_, err := f.svc.UpdateConnection(ctx, f.caller, theirSlug, oauthdomain.Grant{Name: "taken", Set: oauthdomain.SetExplore})
	assert.ErrorIs(t, err, oauthdomain.ErrConnectionNotFound)
	_, err = f.svc.Connection(ctx, f.caller, theirSlug)
	assert.ErrorIs(t, err, oauthdomain.ErrConnectionNotFound)
	assert.NotEqual(t, "taken", other.onlyConnection(t).Name)
	require.NoError(t, other.check(theirs.AccessToken))

	byScopedKey := f.caller
	byScopedKey.Method = common.AuthMethodAPIToken
	byScopedKey.TokenScope = &common.TokenScope{Global: []string{}}
	_, err = f.svc.UpdateConnection(ctx, byScopedKey, slug, oauthdomain.Grant{Name: "n", Set: oauthdomain.SetExplore})
	assert.ErrorIs(t, err, oauthdomain.ErrForbidden)
	_, err = f.svc.Connection(ctx, byScopedKey, slug)
	assert.ErrorIs(t, err, oauthdomain.ErrForbidden)
	byConnection := f.caller
	byConnection.Method = common.AuthMethodOAuth
	byConnection.TokenScope = &common.TokenScope{Global: []string{}, Sources: common.ObjectScope{All: []string{"read", "use"}}}
	_, err = f.svc.UpdateConnection(ctx, byConnection, slug, oauthdomain.Grant{Name: "n", Set: oauthdomain.SetManage, Until: in(time.Hour)})
	assert.ErrorIs(t, err, oauthdomain.ErrForbidden, "a connection without manage_own_tokens cannot give itself more")

	byFullKey := f.caller
	byFullKey.Method = common.AuthMethodAPIToken
	errs, err := f.svc.UpdateConnection(ctx, byFullKey, slug, oauthdomain.Grant{Name: "by key", Set: oauthdomain.SetExplore})
	require.NoError(t, err, "a key with every permission of its owner manages the grants of the owner")
	assert.Empty(t, errs)
}

func TestOAuthHTTP_AConnectionIsReadAndUpdated(t *testing.T) {
	h := newOAuthHTTP(t, true)
	loginAsUser(t, h.srv, h.client, h.username, oauthPassword)
	tokens := h.connect(t, nil)
	slug := h.onlyConnection(t).Slug
	second := h.ownedSource(t, "second")
	path := "/ui/v1/oauth/connections/" + slug

	read := oauthCall(t, h.srv, h.client, http.MethodGet, path, nil)
	require.True(t, read.Result, "%v", read.Errors)
	var form struct {
		Connection struct {
			Slug string `json:"slug"`
			Name string `json:"name"`
			Set  string `json:"set"`
		} `json:"connection"`
		Sets []struct {
			Name string `json:"name"`
		} `json:"sets"`
		ManageMaxTTLSeconds int64 `json:"manage_max_ttl_seconds"`
	}
	require.NoError(t, json.Unmarshal(read.Data, &form))
	assert.Equal(t, slug, form.Connection.Slug)
	assert.Equal(t, "explore", form.Connection.Set)
	assert.Len(t, form.Sets, 2)
	assert.Positive(t, form.ManageMaxTTLSeconds)
	assert.NotContains(t, string(read.Data), "tlsc_")

	req := mustRequest(t, http.MethodPatch, h.srv.URL+path)
	resp, err := h.client.Do(req)
	require.NoError(t, err)
	_ = readAndClose(t, resp)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "no CSRF token, no update")

	body := map[string]any{"name": "Renamed", "set": "explore", "sources": []string{second}}
	updated := oauthCall(t, h.srv, h.client, http.MethodPatch, path, body)
	require.True(t, updated.Result, "%v", updated.Errors)
	require.Empty(t, updated.Validation.Fields)
	assert.Equal(t, map[string][]string{"source:" + second: {"read", "use"}}, h.scopes(t))
	assert.Equal(t, "Renamed", h.onlyConnection(t).Name)
	require.NoError(t, h.check(tokens.AccessToken))

	refused := oauthCall(t, h.srv, h.client, http.MethodPatch, path, map[string]any{"name": "Renamed", "set": "manage"})
	assert.Contains(t, refused.Validation.Fields, "until")

	assert.False(t, oauthCall(t, h.srv, h.client, http.MethodPatch, "/ui/v1/oauth/connections/no-such", body).Result)

	byToken := mustRequest(t, http.MethodGet, h.srv.URL+path)
	byToken.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	resp, err = http.DefaultClient.Do(byToken)
	require.NoError(t, err)
	_ = readAndClose(t, resp)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "a connection cannot read or change connections")
}

func TestOAuth_AGrantWhoseLastSourceIsDeletedIsRevoked(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	rec := testutil.AuditRecorder()
	sources := sourcesdomain.NewService(f.s, testutil.NewSecrets(t), guardrails.NewService(f.s, rec), rec)
	first, second, other := f.ownedSource(t, "first"), f.ownedSource(t, "second"), f.ownedSource(t, "other")
	tokens := f.grant(t, oauthdomain.Grant{Set: oauthdomain.SetExplore, Sources: []string{first, second}})
	slug := f.onlyConnection(t).Slug

	require.NoError(t, sources.Delete(ctx, f.caller, first, ""))
	require.NoError(t, f.check(tokens.AccessToken), "one source is left")
	assert.Equal(t, map[string][]string{"source:" + second: {"read", "use"}}, f.scopes(t))

	errs, err := f.svc.UpdateConnectionWith(ctx, f.caller, slug, func(g oauthdomain.Grant) oauthdomain.Grant {
		g.Name = "renamed"
		return g
	})
	require.NoError(t, err)
	require.Empty(t, errs)
	assert.Equal(t, map[string][]string{"source:" + second: {"read", "use"}}, f.scopes(t), "a new name keeps the sources")

	require.NoError(t, sources.Delete(ctx, f.caller, second, ""))
	require.Error(t, f.check(tokens.AccessToken), "the grant has no source left")
	_, err = f.svc.Connection(ctx, f.caller, slug)
	require.ErrorIs(t, err, oauthdomain.ErrConnectionNotFound)
	assert.Contains(t, f.audited(t), "user.mcp_connection.revoke / source "+second+" deleted")

	_, err = f.svc.UpdateConnectionWith(ctx, f.caller, slug, func(g oauthdomain.Grant) oauthdomain.Grant {
		g.Name = "again"
		return g
	})
	require.ErrorIs(t, err, oauthdomain.ErrConnectionNotFound, "no edit brings it back")

	every := f.grant(t, oauthdomain.Grant{Set: oauthdomain.SetExplore})
	require.NoError(t, sources.Delete(ctx, f.caller, other, ""))
	require.NoError(t, f.check(every.AccessToken), "a grant for every source is not touched")
}

func TestOAuth_TwoSourcesDeletedAtOnceRevokeTheGrant(t *testing.T) {
	rec := testutil.AuditRecorder()
	for range 10 {
		f := newOAuthFixture(t)
		ctx := context.Background()
		sources := sourcesdomain.NewService(f.s, testutil.NewSecrets(t), guardrails.NewService(f.s, rec), rec)
		first, second := f.ownedSource(t, "first"), f.ownedSource(t, "second")
		tokens := f.grant(t, oauthdomain.Grant{Set: oauthdomain.SetExplore, Sources: []string{first, second}})
		slug := f.onlyConnection(t).Slug

		start := make(chan struct{})
		errs := make(chan error, 2)
		for _, src := range []string{first, second} {
			go func() {
				<-start
				errs <- sources.Delete(ctx, f.caller, src, "")
			}()
		}
		edited := make(chan error, 1)
		go func() {
			<-start
			_, err := f.svc.UpdateConnectionWith(ctx, f.caller, slug, func(g oauthdomain.Grant) oauthdomain.Grant {
				g.Name = "edited at once"
				return g
			})
			edited <- err
		}()
		close(start)
		require.NoError(t, <-errs)
		require.NoError(t, <-errs)
		if err := <-edited; err != nil {
			require.True(t, errors.Is(err, oauthdomain.ErrConnectionNotFound) || errors.Is(err, conditional.ErrEtagMismatch), "no deadlock: %v", err)
		}

		require.Error(t, f.check(tokens.AccessToken), "no source is left")
		_, err := f.svc.UpdateConnectionWith(ctx, f.caller, slug, func(g oauthdomain.Grant) oauthdomain.Grant {
			g.Name = "renamed"
			return g
		})
		require.ErrorIs(t, err, oauthdomain.ErrConnectionNotFound)
	}
}

func TestOAuth_AScopedGrantWithNoSourceIsNeverEdited(t *testing.T) {
	f := newOAuthFixture(t)
	ctx := context.Background()
	f.grant(t, oauthdomain.Grant{Set: oauthdomain.SetExplore, Sources: []string{f.ownedSource(t, "only")}})
	c := f.onlyConnection(t)
	exec(t, f.s, `DELETE FROM api_token_scopes WHERE kind = 'source' AND token_id = (SELECT id FROM api_tokens WHERE slug = $1)`, c.Slug)

	_, err := f.svc.UpdateConnectionWith(ctx, f.caller, c.Slug, func(g oauthdomain.Grant) oauthdomain.Grant {
		g.Name = "renamed"
		return g
	})
	require.ErrorIs(t, err, oauthdomain.ErrConnectionNotFound)
	assert.Empty(t, f.scopes(t), "the grant is not widened to every source")
}
