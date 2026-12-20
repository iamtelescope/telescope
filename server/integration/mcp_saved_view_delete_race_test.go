package integration

import (
	"context"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/patch"
	savedviews "github.com/iamtelescope/telescope/internal/domain/savedviews"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestMCPSavedViewDelete_AViewThatBecamePrivateWhileTheDeleteWaitedStays(t *testing.T) {
	f := newMCPToolsFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	slug := testutil.UniqueSlug(t, "view-delete-race")
	srcID := testutil.CreateSource(t, f.s, "clickhouse", slug, nil)
	viewManager := customRole(t, f.s, rbac.RoleKindSource, rbac.PermSourceRead, rbac.PermSourceManageSavedViews)
	testutil.GrantSourceRoleToUserFixture(t, f.s, srcID, f.user.ID, viewManager.Slug)
	perms, err := rbac.SourcePermissionsFor(ctx, f.s, f.caller, srcID)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{rbac.PermSourceRead, rbac.PermSourceManageSavedViews}, perms)

	session := f.session(t, f.key(t))
	names := mcpToolNames(t, session)
	require.Contains(t, names, "delete_saved_view")
	require.NotContains(t, names, "delete_source")
	require.NotContains(t, names, "update_source")

	private, fields, err := f.deps.SavedViews.Create(ctx, f.admin, slug, savedviews.CreateInput{
		Scope: savedviews.ScopePersonal, Name: "Private control",
	})
	require.NoError(t, err)
	require.Empty(t, fields)
	text, isError := mcpCall(t, session, "delete_saved_view", map[string]any{"source": slug, "slug": private.Slug})
	require.True(t, isError, text)
	require.Contains(t, text, "There is no such source or saved view")
	_, err = f.deps.SavedViews.Get(ctx, f.admin, slug, private.Slug)
	require.NoError(t, err, "control: a private saved view cannot be deleted by this MCP caller")

	contested, fields, err := f.deps.SavedViews.Create(ctx, f.admin, slug, savedviews.CreateInput{
		Scope: savedviews.ScopeSource, Name: "Initially shared source view",
	})
	require.NoError(t, err)
	require.Empty(t, fields)
	type outcome struct {
		result *mcp.CallToolResult
		err    error
	}
	finished := make(chan outcome, 1)
	var ownerPID int
	err = f.s.WithTx(ctx, func(tx store.Store) error {
		locked, err := tx.GetSavedViewForUpdate(ctx, contested.ID)
		require.NoError(t, err)
		require.Equal(t, savedviews.ScopeSource, locked.Scope)
		err = pool(t, f.s).Pool().QueryRow(ctx, `
			SELECT pid FROM pg_stat_activity
			WHERE datname = current_database() AND pid <> pg_backend_pid()
			  AND state = 'idle in transaction'
			  AND query LIKE '%FROM saved_views WHERE id = $1 FOR UPDATE%'
			ORDER BY xact_start DESC LIMIT 1`).Scan(&ownerPID)
		require.NoError(t, err)
		go func() {
			res, err := session.CallTool(ctx, &mcp.CallToolParams{
				Name: "delete_saved_view", Arguments: map[string]any{"source": slug, "slug": contested.Slug},
			})
			finished <- outcome{res, err}
		}()
		require.Eventually(t, func() bool {
			var blocked bool
			err := pool(t, f.s).Pool().QueryRow(ctx, `
				SELECT EXISTS (
					SELECT 1 FROM pg_stat_activity a
					WHERE a.datname = current_database() AND a.wait_event_type = 'Lock'
					  AND a.query LIKE '%FROM saved_views WHERE id = $1 FOR UPDATE%'
					  AND $1 = ANY(pg_blocking_pids(a.pid))
				)`, ownerPID).Scan(&blocked)
			return err == nil && blocked
		}, 2*time.Second, 10*time.Millisecond, "MCP Delete must be waiting on the owner's actual row lock")

		ownerService := savedviews.NewService(tx, savedviews.Options{Audit: testutil.AuditRecorder()})
		withdrawn, fields, err := ownerService.Update(ctx, f.admin, slug, contested.Slug,
			savedviews.UpdateInput{Scope: savedviews.ScopePersonal, Description: "Now private to owner"},
			patch.Of("scope", "description"))
		require.NoError(t, err)
		require.Empty(t, fields)
		require.Equal(t, savedviews.ScopePersonal, withdrawn.Scope)
		err = ownerService.Delete(ctx, f.caller, slug, contested.Slug, "")
		require.ErrorIs(t, err, savedviews.ErrNotFound)
		return nil
	})
	require.NoError(t, err)

	select {
	case answer := <-finished:
		require.NoError(t, answer.err)
		require.NotNil(t, answer.result)
		require.True(t, answer.result.IsError, "the delete that waited is refused")
		require.Len(t, answer.result.Content, 1)
		content, ok := answer.result.Content[0].(*mcp.TextContent)
		require.True(t, ok)
		require.Contains(t, content.Text, "There is no such source or saved view")
	case <-ctx.Done():
		t.Fatal("MCP delete did not complete after the owner committed")
	}
	kept, err := f.deps.SavedViews.Get(ctx, f.admin, slug, contested.Slug)
	require.NoError(t, err, "the view that became private stays")
	require.Equal(t, savedviews.ScopePersonal, kept.Scope)
	_, err = f.deps.SavedViews.Get(ctx, f.admin, slug, private.Slug)
	require.NoError(t, err)

	require.NoError(t, f.deps.SavedViews.Delete(ctx, f.admin, slug, contested.Slug, ""), "the owner still deletes the private view")
	shared, fields, err := f.deps.SavedViews.Create(ctx, f.admin, slug, savedviews.CreateInput{Scope: savedviews.ScopeSource, Name: "Shared"})
	require.NoError(t, err)
	require.Empty(t, fields)
	text, isError = mcpCall(t, session, "delete_saved_view", map[string]any{"source": slug, "slug": shared.Slug})
	require.False(t, isError, text)
}
