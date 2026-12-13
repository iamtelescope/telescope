package integration

import (
	"context"
	"errors"
	"testing"

	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/model"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestSourceStatus_NeedsEditOnTheSource(t *testing.T) {
	f := newLimitsFixture(t)
	ctx := context.Background()
	rec := testutil.AuditRecorder()
	svc := sourcesdomain.NewService(f.s, testutil.NewSecrets(t), guardrails.NewService(f.s, rec), rec)

	stranger := testutil.CreateLocalUser(t, f.s, testutil.UniqueUsername(t), "pw-stranger-123")
	viewer := testutil.CreateLocalUser(t, f.s, testutil.UniqueUsername(t), "pw-viewer-123")
	testutil.GrantSourceRoleToUserFixture(t, f.s, f.sourceID, viewer.ID, rbac.RoleSourceViewer)
	user := testutil.CreateLocalUser(t, f.s, testutil.UniqueUsername(t), "pw-user-123")
	testutil.GrantSourceRoleToUserFixture(t, f.s, f.sourceID, user.ID, rbac.RoleSourceUser)
	editor := testutil.CreateLocalUser(t, f.s, testutil.UniqueUsername(t), "pw-editor-123")
	testutil.GrantSourceRoleToUserFixture(t, f.s, f.sourceID, editor.ID, rbac.RoleSourceEditor)

	as := func(u store.User) model.Principal { return model.Principal{ID: u.ID, Username: u.Username} }

	if _, err := svc.GetStatus(ctx, as(stranger), f.sourceSlug); !errors.Is(err, sourcesdomain.ErrNotFound) {
		t.Fatalf("a source the caller cannot see is not found, got %v", err)
	}
	for name, u := range map[string]store.User{"viewer": viewer, "user": user} {
		if _, err := svc.GetStatus(ctx, as(u), f.sourceSlug); !errors.Is(err, sourcesdomain.ErrInsufficientPermissions) {
			t.Fatalf("%s: to read or to query is not to edit, got %v", name, err)
		}
	}

	f.acquire(t, editor.ID)
	status, err := svc.GetStatus(ctx, as(editor), f.sourceSlug)
	if err != nil {
		t.Fatalf("the editor reads the status: %v", err)
	}
	if status.Kind != "clickhouse" || status.RunningQueries != 1 {
		t.Fatalf("kind and running queries: %+v", status)
	}
	if status.Pool == nil || status.Pool.Open {
		t.Fatalf("no query went to the database, so the pool is closed: %+v", status.Pool)
	}
	if len(status.Blocks) != 1 || status.Blocks[0].Key != "server" || status.Blocks[0].Error == "" {
		t.Fatalf("a database that does not answer is one block with an error, not a failed page: %+v", status.Blocks)
	}
}
