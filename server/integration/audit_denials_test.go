package integration

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func (a auditE2E) refusalsBy(t *testing.T, u store.User) []store.AuditEvent {
	t.Helper()
	return a.list(t, store.AuditListParams{
		Where: "outcome = 'denied' AND actor_id = " + strconv.FormatInt(u.ID, 10),
	})
}

func TestAuditDenials_TheReasonNamesWhatWasMissing(t *testing.T) {
	a := newAuditE2E(t)
	_, conn := a.connection(t)
	id, slug := a.source(t, conn)
	ctx := context.Background()

	viewer := testutil.CreateLocalUser(t, a.s, testutil.UniqueUsername(t), "p@ssword12")
	require.NoError(t, a.s.GrantSourceRoleToUser(ctx, id, viewer.ID, rbac.RoleSourceViewer))
	editor := testutil.CreateLocalUser(t, a.s, testutil.UniqueUsername(t), "p@ssword12")
	require.NoError(t, a.s.GrantSourceRoleToUser(ctx, id, editor.ID, rbac.RoleSourceEditor))
	stranger := testutil.CreateLocalUser(t, a.s, testutil.UniqueUsername(t), "p@ssword12")

	callers := []struct {
		user   store.User
		token  string
		code   codes.Code
		reason string
	}{
		{viewer, issueToken(t, a.s, viewer.ID, store.APITokenModeFull, nil), codes.PermissionDenied, "role"},
		{editor, issueToken(t, a.s, editor.ID, store.APITokenModeScoped, nil,
			store.APITokenScope{Kind: "source", SourceID: &id, Permissions: []string{"read"}}), codes.PermissionDenied, "token_scope"},
		{stranger, issueToken(t, a.s, stranger.ID, store.APITokenModeFull, nil), codes.NotFound, "not_visible"},
	}
	for _, c := range callers {
		_, err := a.sources.UpdateSource(testutil.WithBearer(ctx, c.token), &telescopev1.UpdateSourceRequest{
			Source:     &telescopev1.Source{Slug: slug, Name: "Renamed"},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
		})
		assert.Equal(t, c.code, status.Code(err), c.reason)
		rows := a.refusalsBy(t, c.user)
		if assert.Len(t, rows, 1, c.reason) {
			assert.Equal(t, "source.update", rows[0].Action)
			assert.Equal(t, c.reason, *rows[0].Reason)
			assert.Equal(t, id, *rows[0].TargetID, "a refusal is in the history of the object it was about")
			assert.Equal(t, audit.CategoryActivity, rows[0].Category)
		}
	}

	got, err := a.s.GetSourceBySlug(ctx, slug)
	require.NoError(t, err)
	assert.Equal(t, "Events", got.Name, "nothing changed")
}

func TestAuditDenials_TheUIRecordsThemToo(t *testing.T) {
	a := newAuditE2E(t)
	_, conn := a.connection(t)
	id, slug := a.source(t, conn)
	viewer := testutil.CreateLocalUser(t, a.s, testutil.UniqueUsername(t), "p@ssword12")
	require.NoError(t, a.s.GrantSourceRoleToUser(context.Background(), id, viewer.ID, rbac.RoleSourceViewer))
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, a.s))

	code, env := uiCall(t, srv, sessionFor(t, srv, viewer), http.MethodPatch, "/ui/v1/sources/"+slug, map[string]any{"name": "Renamed"})
	require.Equal(t, http.StatusOK, code)
	assert.False(t, env.Result)

	rows := a.refusalsBy(t, viewer)
	require.Len(t, rows, 1)
	assert.Equal(t, "source.update", rows[0].Action)
	assert.Equal(t, audit.ViaUI, rows[0].Via)
	assert.Equal(t, "role", *rows[0].Reason)
}

func TestAuditDenials_AScopedTokenCannotIssueTokens(t *testing.T) {
	a := newAuditE2E(t)
	u := testutil.CreateLocalUser(t, a.s, testutil.UniqueUsername(t), "p@ssword12")
	scoped := issueToken(t, a.s, u.ID, store.APITokenModeScoped, nil,
		store.APITokenScope{Kind: "global", Permissions: []string{rbac.PermGlobalReadSource}})
	_, err := telescopev1.NewTokenServiceClient(a.conn).CreateToken(testutil.WithBearer(context.Background(), scoped),
		&telescopev1.CreateTokenRequest{Token: &telescopev1.Token{Name: "child", Mode: telescopev1.TokenMode_TOKEN_MODE_FULL}})
	require.Error(t, err)

	rows := a.refusalsBy(t, u)
	require.Len(t, rows, 1)
	assert.Equal(t, "user.token.create", rows[0].Action)
	assert.Equal(t, "token_scope", *rows[0].Reason)
	assert.Equal(t, u.ID, *rows[0].TargetID)
}
