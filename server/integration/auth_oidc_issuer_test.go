package integration

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	oidcauth "github.com/iamtelescope/telescope/internal/auth/oidc"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestOIDC_IssuerIsBoundToTheSlug(t *testing.T) {
	l := newAuditLog(t)
	s := l.s
	ctx := context.Background()
	rec := testutil.AuditRecorder()
	slug := testutil.UniqueSlug(t, "iss")
	first, second := "https://first.example.com/realms/a", "https://second.example.com/realms/b"

	issuerRows := func() []store.AuditEvent {
		t.Helper()
		var out []store.AuditEvent
		for _, row := range l.list(t, store.AuditListParams{}) {
			if row.Action == string(audit.GlobalOIDCIssuerBind) && row.TargetSlug == oidcauth.ProviderName(slug) {
				out = append(out, row)
			}
		}
		return out
	}

	require.NoError(t, oidcauth.BindIssuers(ctx, s, rec, map[string]string{slug: first}))
	rows := issuerRows()
	require.Len(t, rows, 1, "the first start binds the issuer")
	assert.Equal(t, audit.ActorSystem, rows[0].ActorKind)
	assert.Equal(t, audit.TargetGlobal, rows[0].TargetKind)
	assert.Equal(t, first, changesAt(t, rows[0], "issuer", "new"))

	require.NoError(t, oidcauth.BindIssuers(ctx, s, rec, map[string]string{slug: first}))
	assert.Len(t, issuerRows(), 1, "the next start with the same issuer records nothing")

	err := oidcauth.BindIssuers(ctx, s, rec, map[string]string{slug: second})
	var changed *oidcauth.IssuerChangedError
	require.ErrorAs(t, err, &changed, "another issuer under the same slug stops the start")
	assert.Equal(t, first, changed.Bound)
	assert.Equal(t, second, changed.Configured)
	assert.Contains(t, err.Error(), "telescope auth rebind-issuer "+slug)
	assert.Len(t, issuerRows(), 1)

	bound, inserted, err := s.BindOIDCIssuer(ctx, slug, second)
	require.NoError(t, err)
	assert.False(t, inserted)
	assert.Equal(t, first, bound, "a refused start leaves the binding as it was")

	old, err := oidcauth.RebindIssuer(ctx, s, rec, slug, second, "telescope auth rebind-issuer")
	require.NoError(t, err)
	assert.Equal(t, first, old)
	require.NoError(t, oidcauth.BindIssuers(ctx, s, rec, map[string]string{slug: second}),
		"after the rebind the new issuer starts")

	rows = issuerRows()
	require.Len(t, rows, 2)
	assert.Equal(t, first, changesAt(t, rows[1], "issuer", "old"))
	assert.Equal(t, second, changesAt(t, rows[1], "issuer", "new"))
	assert.Equal(t, "telescope auth rebind-issuer", *rows[1].Reason)

	old, err = oidcauth.RebindIssuer(ctx, s, rec, slug, second, "telescope auth rebind-issuer")
	require.NoError(t, err)
	assert.Equal(t, second, old)
	assert.Len(t, issuerRows(), 2, "a rebind to the same issuer records nothing")
}
