package integration

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func age(t *testing.T, s store.Store, sql string, args ...any) {
	t.Helper()
	_, err := s.(*pgstore.Store).Pool().Exec(context.Background(), sql, args...)
	require.NoError(t, err)
}

func rowsAbout(t *testing.T, s store.Store, kind string, id int64) int {
	t.Helper()
	var n int
	require.NoError(t, s.(*pgstore.Store).Pool().QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE target_kind = $1 AND target_id = $2`, kind, id).Scan(&n))
	return n
}

func TestAuditCleaner_KeepsTheLivingAndDropsWhatIsDue(t *testing.T) {
	a := newAuditE2E(t)
	ctx := context.Background()
	live, liveSlug := a.connection(t)
	_, err := a.conns.UpdateConnection(a.ctx, &telescopev1.UpdateConnectionRequest{
		Connection: clickhouseConnection(liveSlug, "Renamed"), UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	require.NoError(t, err)
	gone, goneSlug := a.connection(t)
	_, err = a.conns.DeleteConnection(a.ctx, &telescopev1.DeleteConnectionRequest{Slug: goneSlug})
	require.NoError(t, err)
	recent, recentSlug := a.connection(t)
	_, err = a.conns.DeleteConnection(a.ctx, &telescopev1.DeleteConnectionRequest{Slug: recentSlug})
	require.NoError(t, err)
	u := testutil.CreateLocalUser(t, a.s, testutil.UniqueUsername(t), "p@ssword12")
	auth := testutil.AuditRecorder()
	for range 2 {
		auth.Deny(ctx, a.s, audit.Event{Action: audit.UserLoginFailed, Actor: audit.AnonymousActor(),
			Target: audit.TargetOf(audit.TargetUser, u.ID, u.Username)}, "bad_password")
	}

	long := time.Now().Add(-400 * 24 * time.Hour)
	age(t, a.s, `UPDATE audit_events SET time = $1 WHERE target_kind = 'connection' AND target_id = ANY($2)`, long, []int64{live, gone, recent})
	age(t, a.s, `UPDATE audit_deletions SET deleted_at = $1 WHERE target_kind = 'connection' AND target_id = $2`, long, gone)
	age(t, a.s, `UPDATE audit_events SET time = $1 WHERE id = (
		SELECT min(id) FROM audit_events WHERE target_kind = 'user' AND target_id = $2 AND category = 'activity')`, long, u.ID)

	ret := audit.Retention{DeletedDays: 30, ActivityDays: 90, MaintenanceDays: 365}
	cleaned, err := auth.Clean(ctx, a.s, ret, time.Now())
	require.NoError(t, err)
	assert.GreaterOrEqual(t, cleaned.OfDeleted, 3, "create, owner grant and delete of the connection deleted long ago")
	assert.GreaterOrEqual(t, cleaned.Activity, 1)

	assert.Equal(t, 3, rowsAbout(t, a.s, audit.TargetConnection, live),
		"the history of a living object is kept however old it is")
	assert.Zero(t, rowsAbout(t, a.s, audit.TargetConnection, gone))
	assert.Equal(t, 3, rowsAbout(t, a.s, audit.TargetConnection, recent),
		"an object deleted recently keeps its history until the retention runs out")
	assert.Equal(t, 1, deletionMarks(t, a.s, audit.TargetConnection, gone), "the mark itself stays")
	assert.Equal(t, 1, rowsAbout(t, a.s, audit.TargetUser, u.ID), "only the old failed sign-in goes")

	runs := a.list(t, store.AuditListParams{Where: "action = 'audit.cleanup'"})
	require.NotEmpty(t, runs)
	last := runs[len(runs)-1]
	assert.Equal(t, audit.CategoryMaintenance, last.Category)
	assert.Equal(t, audit.ActorSystem, last.ActorKind)
	assert.Equal(t, audit.TargetGlobal, last.TargetKind)

	again, err := auth.Clean(ctx, a.s, ret, time.Now())
	require.NoError(t, err)
	assert.Zero(t, again.OfDeleted, "nothing left to remove")
	assert.Len(t, a.list(t, store.AuditListParams{Where: "action = 'audit.cleanup'"}), len(runs),
		"an empty run records nothing")
}

func TestAuditCleaner_ZeroKeepsForever(t *testing.T) {
	a := newAuditE2E(t)
	ctx := context.Background()
	u := testutil.CreateLocalUser(t, a.s, testutil.UniqueUsername(t), "p@ssword12")
	rec := testutil.AuditRecorder()
	rec.Deny(ctx, a.s, audit.Event{Action: audit.UserLoginFailed, Actor: audit.AnonymousActor(),
		Target: audit.TargetOf(audit.TargetUser, u.ID, u.Username)}, "bad_password")
	age(t, a.s, `UPDATE audit_events SET time = now() - interval '10 years' WHERE target_kind = 'user' AND target_id = $1`, u.ID)

	_, err := rec.Clean(ctx, a.s, audit.Retention{}, time.Now())
	require.NoError(t, err)
	assert.Equal(t, 1, rowsAbout(t, a.s, audit.TargetUser, u.ID), "0 days means keep forever")
}
