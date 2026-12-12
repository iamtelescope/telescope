package integration

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type auditE2E struct {
	s       store.Store
	conn    *grpc.ClientConn
	conns   telescopev1.ConnectionServiceClient
	sources telescopev1.SourceServiceClient
	views   telescopev1.SavedViewServiceClient
	guards  telescopev1.GuardrailServiceClient
	admin   store.User
	ctx     context.Context
	from    time.Time
}

func newAuditE2E(t *testing.T) auditE2E {
	t.Helper()
	s := requireStore(t)
	g := testutil.NewGRPC(t, s)
	admin, ctx := grpcAdmin(t, s)
	return auditE2E{
		s:       s,
		conn:    g.Conn,
		conns:   telescopev1.NewConnectionServiceClient(g.Conn),
		sources: telescopev1.NewSourceServiceClient(g.Conn),
		views:   telescopev1.NewSavedViewServiceClient(g.Conn),
		guards:  telescopev1.NewGuardrailServiceClient(g.Conn),
		admin:   admin,
		ctx:     ctx,
		from:    time.Now().Add(-time.Minute),
	}
}

func (a auditE2E) history(t *testing.T, kind string, id int64) []store.AuditEvent {
	t.Helper()
	return a.list(t, store.AuditListParams{Target: &store.AuditTarget{Kind: kind, ID: id}})
}

func (a auditE2E) list(t *testing.T, p store.AuditListParams) []store.AuditEvent {
	t.Helper()
	p.From, p.To, p.Limit = a.from, time.Now().Add(time.Minute), 200
	rows, err := a.s.ListAuditEventsPage(context.Background(), p)
	require.NoError(t, err)
	return rows
}

func actions(rows []store.AuditEvent) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Action
	}
	return out
}

func changesAt(t *testing.T, row store.AuditEvent, path ...string) any {
	t.Helper()
	var v any
	require.NoError(t, json.Unmarshal(row.Changes, &v))
	for _, p := range path {
		m, ok := v.(map[string]any)
		require.True(t, ok, "no %q in %s", p, row.Changes)
		v = m[p]
	}
	return v
}

func (a auditE2E) connection(t *testing.T) (int64, string) {
	t.Helper()
	slug := testutil.UniqueSlug(t, "aud")
	_, err := a.conns.CreateConnection(a.ctx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(slug, "Prod")})
	require.NoError(t, err)
	row, err := a.s.GetConnectionBySlug(context.Background(), slug)
	require.NoError(t, err)
	return row.ID, slug
}

func (a auditE2E) source(t *testing.T, conn string) (int64, string) {
	t.Helper()
	slug := testutil.UniqueSlug(t, "auds")
	_, err := a.sources.CreateSource(a.ctx, &telescopev1.CreateSourceRequest{Source: clickhouseSource(slug, "Events", conn)})
	require.NoError(t, err)
	row, err := a.s.GetSourceBySlug(context.Background(), slug)
	require.NoError(t, err)
	return row.ID, slug
}

func TestAuditEntities_Connection(t *testing.T) {
	a := newAuditE2E(t)
	id, slug := a.connection(t)
	owner := testutil.CreateLocalUser(t, a.s, testutil.UniqueUsername(t), "p@ssword12")
	issueToken(t, a.s, owner.ID, store.APITokenModeScoped, nil,
		store.APITokenScope{Kind: "connection", ConnectionID: &id, Permissions: []string{"read"}})

	rotated := clickhouseConnection(slug, "Prod")
	rotated.GetClickhouse().Password = "correct-horse"
	_, err := a.conns.UpdateConnection(a.ctx, &telescopev1.UpdateConnectionRequest{
		Connection: rotated, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"clickhouse.password"}},
	})
	require.NoError(t, err)
	_, err = a.conns.UpdateConnection(a.ctx, &telescopev1.UpdateConnectionRequest{
		Connection: clickhouseConnection(slug, "Prod"), UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	require.NoError(t, err)
	_, err = a.conns.DeleteConnection(a.ctx, &telescopev1.DeleteConnectionRequest{Slug: slug})
	require.NoError(t, err)

	rows := a.history(t, audit.TargetConnection, id)
	require.Equal(t, []string{"connection.create", "connection.role.grant", "connection.update", "connection.delete"}, actions(rows),
		"renaming to the same name records nothing")
	assert.Equal(t, a.admin.Username, *rows[1].SubjectName, "the creator becomes owner")
	assert.JSONEq(t, `{"secrets": {"password": {"changed": true}}}`, string(rows[2].Changes))
	assert.Equal(t, "Prod", changesAt(t, rows[3], "name", "old"), "a delete keeps the last state")
	assert.Equal(t, audit.ViaAPI, rows[0].Via)
	require.NotNil(t, rows[0].TokenPrefix)

	for _, r := range rows {
		assert.NotContains(t, string(r.Changes), "hunter2")
		assert.NotContains(t, string(r.Changes), "correct-horse")
	}

	ownerRows := a.history(t, audit.TargetUser, owner.ID)
	require.Len(t, ownerRows, 1, "the token that lost its scope is in its owner's history")
	assert.Equal(t, "user.token.update", ownerRows[0].Action)
	assert.Equal(t, "connection "+slug+" deleted", *ownerRows[0].Reason)
	assert.Equal(t, []any{"read"}, changesAt(t, ownerRows[0], "scopes", "connection:"+slug, "old"))

	assert.Equal(t, 1, deletionMarks(t, a.s, audit.TargetConnection, id), "the delete leaves a mark for the cleaner")
}

func TestAuditEntities_SourceAndItsViews(t *testing.T) {
	a := newAuditE2E(t)
	_, conn := a.connection(t)
	id, slug := a.source(t, conn)

	changed := clickhouseSource(slug, "Events", conn)
	changed.GetClickhouse().Columns[1].Type = "LowCardinality(String)"
	_, err := a.sources.UpdateSource(a.ctx, &telescopev1.UpdateSourceRequest{
		Source: changed, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"clickhouse.columns"}},
	})
	require.NoError(t, err)

	personal, err := a.views.CreateSavedView(a.ctx, &telescopev1.CreateSavedViewRequest{Source: slug, SavedView: &telescopev1.SavedView{
		Name: "Mine", Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL, Query: "body ~ 'x'",
	}})
	require.NoError(t, err)
	_, err = a.views.UpdateSavedView(a.ctx, &telescopev1.UpdateSavedViewRequest{Source: slug, SavedView: &telescopev1.SavedView{
		Slug: personal.GetSlug(), Name: "Mine", Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_SOURCE, Query: "body ~ 'x'",
	}})
	require.NoError(t, err)
	_, err = a.views.UpdateSavedView(a.ctx, &telescopev1.UpdateSavedViewRequest{Source: slug, SavedView: &telescopev1.SavedView{
		Slug: personal.GetSlug(), Name: "Mine", Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL, Query: "body ~ 'x'",
	}})
	require.NoError(t, err)

	_, err = a.sources.DeleteSource(a.ctx, &telescopev1.DeleteSourceRequest{Slug: slug})
	require.NoError(t, err)

	rows := a.history(t, audit.TargetSource, id)
	assert.Equal(t, []string{
		"source.create", "source.role.grant", "source.update",
		"source.saved_view.share", "source.saved_view.unshare", "source.delete",
	}, actions(rows), "a personal view is not the source's history until it is shared")
	assert.JSONEq(t, `{"columns": {"body": {"type": {"old": "String", "new": "LowCardinality(String)"}}}}`, string(rows[2].Changes))

	mine := actions(a.history(t, audit.TargetUser, a.admin.ID))
	assert.Equal(t, []string{"user.saved_view.create", "user.saved_view.delete"}, mine,
		"the personal view's life before sharing and its end with the source are the owner's")
	last := a.history(t, audit.TargetUser, a.admin.ID)[1]
	assert.Equal(t, "source "+slug+" deleted", *last.Reason)
}

func TestAuditEntities_Guardrails(t *testing.T) {
	a := newAuditE2E(t)
	_, conn := a.connection(t)
	id, slug := a.source(t, conn)
	subject := testutil.CreateLocalUser(t, a.s, testutil.UniqueUsername(t), "p@ssword12")
	res := &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: slug}
	sub := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: subject.Username}

	_, err := a.guards.UpdateGuardrails(a.ctx, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{Resource: res, Timeout: durationpb.New(2 * time.Minute)},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"timeout"}},
	})
	require.NoError(t, err)
	_, err = a.guards.CreateGuardrailOverride(a.ctx, &telescopev1.CreateGuardrailOverrideRequest{
		GuardrailOverride: &telescopev1.GuardrailOverride{Resource: res, Subject: sub, BypassShared: true},
	})
	require.NoError(t, err)
	_, err = a.guards.DeleteGuardrailOverride(a.ctx, &telescopev1.DeleteGuardrailOverrideRequest{Resource: res, Subject: sub})
	require.NoError(t, err)

	rows := a.history(t, audit.TargetSource, id)
	got := actions(rows)
	assert.Equal(t, []string{"source.create", "source.role.grant", "source.guardrails.update",
		"source.override.create", "source.override.delete"}, got)
	assert.JSONEq(t, `{"timeout_ms": {"old": 60000, "new": 120000}}`, string(rows[2].Changes))
	assert.Equal(t, subject.Username, *rows[3].SubjectName)
	assert.Equal(t, true, changesAt(t, rows[3], "bypass_shared", "new"))
	assert.JSONEq(t, `{"bypass_shared": {"new": true}}`, string(rows[3].Changes), "unset values are left out of a create")

	theirs := actions(a.history(t, audit.TargetUser, subject.ID))
	assert.Empty(t, theirs, "an override is the source's history")
	about, err := a.s.ListAuditEventsPage(context.Background(), store.AuditListParams{
		TargetOrSubject: &store.AuditTarget{Kind: audit.TargetUser, ID: subject.ID},
		From:            a.from, To: time.Now().Add(time.Minute), Limit: 10,
	})
	require.NoError(t, err)
	assert.Len(t, about, 2, "but the subject finds it through the subject columns")
}

func TestAuditEntities_ConcurrentChangesChainUp(t *testing.T) {
	a := newAuditE2E(t)
	_, conn := a.connection(t)
	id, slug := a.source(t, conn)
	res := &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: slug}

	const n = 8
	errs := make(chan error, n)
	for i := range n {
		go func() {
			_, err := a.guards.UpdateGuardrails(a.ctx, &telescopev1.UpdateGuardrailsRequest{
				Guardrails: &telescopev1.Guardrails{Resource: res, Timeout: durationpb.New(time.Duration(61+i) * time.Second)},
				UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"timeout"}},
			})
			errs <- err
		}()
	}
	for range n {
		require.NoError(t, <-errs)
	}

	var chain []store.AuditEvent
	for _, r := range a.history(t, audit.TargetSource, id) {
		if r.Action == "source.guardrails.update" {
			chain = append(chain, r)
		}
	}
	require.Len(t, chain, n)
	prev := 60000.0
	for _, r := range chain {
		assert.Equal(t, prev, changesAt(t, r, "timeout_ms", "old"), "each change starts where the one before it ended")
		prev = changesAt(t, r, "timeout_ms", "new").(float64)
	}
}

func deletionMarks(t *testing.T, s store.Store, kind string, id int64) int {
	t.Helper()
	var n int
	require.NoError(t, s.(*pgstore.Store).Pool().QueryRow(context.Background(),
		`SELECT count(*) FROM audit_deletions WHERE target_kind = $1 AND target_id = $2`, kind, id).Scan(&n))
	return n
}
