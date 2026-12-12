package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type auditFixture struct {
	s       store.Store
	rec     *audit.Recorder
	logs    *bytes.Buffer
	request string
	from    time.Time
}

func newAuditFixture(t *testing.T, privacy audit.Privacy) auditFixture {
	t.Helper()
	logs := &bytes.Buffer{}
	return auditFixture{
		s:       requireStore(t),
		rec:     audit.NewRecorder(privacy, true, slog.New(slog.NewJSONHandler(logs, nil))),
		logs:    logs,
		request: testutil.UniqueSlug(t, "req"),
		from:    time.Now().Add(-time.Minute),
	}
}

func (f auditFixture) ctx() context.Context {
	return audit.WithMeta(context.Background(), audit.Meta{
		Via: audit.ViaAPI, IP: "203.0.113.42", UserAgent: "grpc-go/1.70", RequestID: f.request,
	})
}

func (f auditFixture) record(t *testing.T, ev audit.Event) {
	t.Helper()
	require.NoError(t, f.s.WithTx(context.Background(), func(tx store.Store) error {
		_, err := f.rec.Record(f.ctx(), tx, ev)
		return err
	}))
}

func (f auditFixture) list(t *testing.T, in store.AuditListParams) []store.AuditEvent {
	t.Helper()
	in.From, in.To = f.from, time.Now().Add(time.Minute)
	if in.Limit == 0 {
		in.Limit = 50
	}
	where := "request_id = '" + f.request + "'"
	if in.Where != "" {
		where += " AND (" + in.Where + ")"
	}
	in.Where = where
	rows, err := f.s.ListAuditEventsPage(context.Background(), in)
	require.NoError(t, err)
	return rows
}

func TestAudit_RecordAndList(t *testing.T) {
	f := newAuditFixture(t, audit.Privacy{ClientIP: config.ClientIPFull, UserAgent: true})
	alice := int64(7)
	bob := audit.Subject{Kind: audit.TargetUser, ID: 8, Name: "bob"}

	changes, err := audit.Diff(map[string]any{"timeout_ms": 60000}, map[string]any{"timeout_ms": 120000})
	require.NoError(t, err)
	f.record(t, audit.Event{
		Action:  audit.SourceGuardrailsUpdate,
		Actor:   audit.Actor{Kind: audit.ActorUser, ID: &alice, Name: "alice"},
		Target:  audit.TargetOf(audit.TargetSource, 42, "nginx"),
		Changes: changes,
	})
	f.record(t, audit.Event{
		Action:  audit.SourceRoleGrant,
		Actor:   audit.Actor{Kind: audit.ActorUser, ID: &alice, Name: "alice"},
		Target:  audit.TargetOf(audit.TargetSource, 42, "nginx"),
		Subject: &bob,
		Details: map[string]any{"role": "tlsc-viewer"},
	})
	f.record(t, audit.Event{
		Action:  audit.SourceDelete,
		Outcome: audit.OutcomeDenied,
		Reason:  audit.ReasonTokenScope,
		Actor:   audit.Actor{Kind: audit.ActorServiceAccount, ID: &alice, Name: "mcp"},
		Target:  audit.TargetOf(audit.TargetSource, 43, "other"),
	})

	all := f.list(t, store.AuditListParams{})
	require.Len(t, all, 3)
	first := all[0]
	assert.Equal(t, "source.guardrails.update", first.Action)
	assert.Equal(t, audit.CategoryChange, first.Category)
	assert.Equal(t, audit.ViaAPI, first.Via)
	assert.Equal(t, "203.0.113.42", *first.IP)
	assert.Equal(t, "grpc-go/1.70", *first.UserAgent)
	assert.JSONEq(t, `{"timeout_ms": {"old": 60000, "new": 120000}}`, string(first.Changes))
	assert.Equal(t, audit.CategoryActivity, all[2].Category, "a refusal is activity")

	desc := f.list(t, store.AuditListParams{Desc: true, Limit: 2})
	require.Len(t, desc, 2)
	assert.Equal(t, "source.delete", desc[0].Action)
	next := f.list(t, store.AuditListParams{Desc: true, Limit: 2, Cursor: &store.AuditCursor{Time: desc[1].Time, ID: desc[1].ID}})
	require.Len(t, next, 1)
	assert.Equal(t, "source.guardrails.update", next[0].Action)

	onNginx := f.list(t, store.AuditListParams{Target: &store.AuditTarget{Kind: audit.TargetSource, ID: 42}})
	assert.Len(t, onNginx, 2)
	aboutBob := f.list(t, store.AuditListParams{TargetOrSubject: &store.AuditTarget{Kind: audit.TargetUser, ID: 8}})
	require.Len(t, aboutBob, 1, "bob's history shows the role he was given on nginx")
	assert.Equal(t, "source.role.grant", aboutBob[0].Action)

	for expr, want := range map[string]int{
		`changes.timeout_ms.new > 60000`:                1,
		`outcome = 'denied' and reason = 'token_scope'`: 1,
		`subject_name = 'bob'`:                          1,
		`details.role = 'tlsc-viewer'`:                  1,
		`target_slug ~ 'ngi.*'`:                         2,
	} {
		where, err := audit.Filter.Where(expr)
		require.NoError(t, err, expr)
		assert.Len(t, f.list(t, store.AuditListParams{Where: where}), want, expr)
	}
}

func TestAudit_PrivacyMasksTheAddress(t *testing.T) {
	f := newAuditFixture(t, audit.Privacy{ClientIP: config.ClientIPMasked})
	f.record(t, audit.Event{Action: audit.UserLogin, Actor: audit.AnonymousActor(), Target: audit.TargetOf(audit.TargetUser, 1, "alice")})
	rows := f.list(t, store.AuditListParams{})
	require.Len(t, rows, 1)
	assert.Equal(t, "203.0.113.0", *rows[0].IP)
	assert.Nil(t, rows[0].UserAgent, "user_agent is off")
}

func TestAudit_FailedRecordRollsTheChangeBack(t *testing.T) {
	f := newAuditFixture(t, audit.Privacy{ClientIP: config.ClientIPFull})
	name := testutil.UniqueGroupName(t)
	err := f.s.WithTx(context.Background(), func(tx store.Store) error {
		if _, err := tx.CreateGroup(context.Background(), testutil.UniqueSlug(t, "grp"), name); err != nil {
			return err
		}
		_, err := f.rec.Record(f.ctx(), tx, audit.Event{Action: audit.GroupCreate, Target: audit.Target{Kind: "planet"}})
		return err
	})
	require.Error(t, err, "a target kind outside the schema fails the insert")
	groups, _, err := f.s.ListGroupsPage(context.Background(), store.GroupListParams{Search: name, Window: store.Window{Limit: 10}})
	require.NoError(t, err)
	assert.Empty(t, groups, "the group was rolled back with its audit row")
	assert.Empty(t, f.list(t, store.AuditListParams{}))
	assert.Empty(t, f.logs.String(), "nothing was exported")
}

func TestAudit_ExportOnlyAfterTheOuterCommit(t *testing.T) {
	f := newAuditFixture(t, audit.Privacy{ClientIP: config.ClientIPFull})
	ev := audit.Event{Action: audit.GroupUpdate, Target: audit.TargetOf(audit.TargetGroup, 5, "oncall")}

	boom := errors.New("boom")
	err := f.s.WithTx(context.Background(), func(tx store.Store) error {
		require.NoError(t, tx.WithTx(context.Background(), func(inner store.Store) error {
			_, err := f.rec.Record(f.ctx(), inner, ev)
			return err
		}))
		assert.Empty(t, f.logs.String(), "the inner transaction has not committed anything")
		return boom
	})
	require.ErrorIs(t, err, boom)
	assert.Empty(t, f.logs.String(), "a rolled-back change is never exported")
	assert.Empty(t, f.list(t, store.AuditListParams{}))

	f.record(t, ev)
	lines := strings.Split(strings.TrimSpace(f.logs.String()), "\n")
	require.Len(t, lines, 1)
	var line map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &line))
	assert.Equal(t, "audit", line["msg"])
	assert.Equal(t, "group.update", line["action"])
	assert.Equal(t, f.request, line["request_id"])
}

func TestAudit_DeletionMarksAreIdempotent(t *testing.T) {
	f := newAuditFixture(t, audit.Privacy{ClientIP: config.ClientIPFull})
	id := time.Now().UnixNano()
	for range 2 {
		require.NoError(t, f.s.WithTx(context.Background(), func(tx store.Store) error {
			return f.rec.Deleted(f.ctx(), tx, audit.TargetSource, id)
		}))
	}
}
