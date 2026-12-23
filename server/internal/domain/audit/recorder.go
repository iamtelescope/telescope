package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/store"
)

type Writer interface {
	InsertAuditEvent(ctx context.Context, e store.AuditEvent) (store.AuditEvent, error)
	InsertAuditEvents(ctx context.Context, events []store.AuditEvent) ([]store.AuditEvent, error)
	InsertAuditDeletion(ctx context.Context, target store.AuditTarget) error
	AfterCommit(fn func())
}

type TxStore interface {
	WithTx(ctx context.Context, fn func(tx store.Store) error) error
}

type Recorder struct {
	privacy Privacy
	export  bool
	logger  *slog.Logger
}

func NewRecorder(p Privacy, export bool, logger *slog.Logger) *Recorder {
	if logger == nil {
		logger = slog.Default()
	}
	return &Recorder{privacy: p, export: export, logger: logger}
}

func (r *Recorder) Privacy() Privacy { return r.privacy }

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (r *Recorder) row(ctx context.Context, ev Event) (store.AuditEvent, error) {
	if !Known(ev.Action) {
		return store.AuditEvent{}, fmt.Errorf("%w: %q", ErrUnknownAction, ev.Action)
	}
	outcome := ev.Outcome
	if outcome == "" {
		outcome = OutcomeOK
	}
	meta := MetaFrom(ctx)
	row := store.AuditEvent{
		Action:      string(ev.Action),
		Category:    categoryOf(ev.Action, outcome, ev.Activity),
		Outcome:     outcome,
		Reason:      strPtr(ev.Reason),
		ActorKind:   ev.Actor.Kind,
		ActorID:     ev.Actor.ID,
		ActorName:   ev.Actor.Name,
		TokenID:     ev.Actor.TokenID,
		TokenSlug:   strPtr(ev.Actor.TokenSlug),
		TokenPrefix: strPtr(ev.Actor.TokenPrefix),
		Via:         meta.Via,
		IP:          strPtr(r.privacy.IP(meta.IP)),
		UserAgent:   strPtr(r.privacy.Agent(meta.UserAgent)),
		RequestID:   strPtr(meta.RequestID),
		TargetKind:  ev.Target.Kind,
		TargetID:    ev.Target.ID,
		TargetSlug:  ev.Target.Slug,
		Changes:     ev.Changes,
	}
	if row.ActorKind == "" {
		row.ActorKind = ActorSystem
	}
	if ev.Subject != nil {
		kind, id, name := ev.Subject.Kind, ev.Subject.ID, ev.Subject.Name
		row.SubjectKind, row.SubjectID, row.SubjectName = &kind, &id, &name
	}
	if len(ev.Details) > 0 {
		raw, err := json.Marshal(ev.Details)
		if err != nil {
			return store.AuditEvent{}, fmt.Errorf("audit: details: %w", err)
		}
		row.Details = raw
	}
	return row, nil
}

func (r *Recorder) exportSaved(w Writer, saved store.AuditEvent) {
	if r.export {
		w.AfterCommit(func() { r.logger.LogAttrs(context.Background(), slog.LevelInfo, "audit", exportAttrs(saved)...) })
	}
}

func (r *Recorder) Record(ctx context.Context, w Writer, ev Event) (store.AuditEvent, error) {
	row, err := r.row(ctx, ev)
	if err != nil {
		return store.AuditEvent{}, err
	}
	saved, err := w.InsertAuditEvent(ctx, row)
	if err != nil {
		return store.AuditEvent{}, err
	}
	r.exportSaved(w, saved)
	return saved, nil
}

func (r *Recorder) RecordAll(ctx context.Context, w Writer, events []Event) error {
	if len(events) == 0 {
		return nil
	}
	rows := make([]store.AuditEvent, len(events))
	for i, ev := range events {
		row, err := r.row(ctx, ev)
		if err != nil {
			return err
		}
		rows[i] = row
	}
	saved, err := w.InsertAuditEvents(ctx, rows)
	if err != nil {
		return err
	}
	for _, e := range saved {
		r.exportSaved(w, e)
	}
	return nil
}

func (r *Recorder) Change(ctx context.Context, w Writer, ev Event, old, new any) error {
	changes, err := Diff(old, new)
	if err != nil {
		return err
	}
	if changes == nil {
		return nil
	}
	ev.Changes = changes
	_, err = r.Record(ctx, w, ev)
	return err
}

func (r *Recorder) Deleted(ctx context.Context, w Writer, kind string, id int64) error {
	return w.InsertAuditDeletion(ctx, store.AuditTarget{Kind: kind, ID: id})
}

func InTx(ctx context.Context, s TxStore, fn func(tx store.Store) error) error {
	ctx, cancel := context.WithTimeout(ctx, MaxTxDuration)
	defer cancel()
	if !conditional.ValidateOnly(ctx) {
		return s.WithTx(ctx, fn)
	}
	err := s.WithTx(ctx, func(tx store.Store) error {
		if err := fn(tx); err != nil {
			return err
		}
		return errRolledBack
	})
	if errors.Is(err, errRolledBack) {
		return nil
	}
	return err
}

var errRolledBack = errors.New("audit: validate only, rolled back")

func exportAttrs(e store.AuditEvent) []slog.Attr {
	attrs := []slog.Attr{
		slog.Int64("audit_id", e.ID),
		slog.Time("time", e.Time),
		slog.String("action", e.Action),
		slog.String("category", e.Category),
		slog.String("outcome", e.Outcome),
		slog.String("actor_kind", e.ActorKind),
		slog.String("actor_name", e.ActorName),
		slog.String("via", e.Via),
		slog.String("target_kind", e.TargetKind),
		slog.String("target_slug", e.TargetSlug),
		slog.Any("changes", json.RawMessage(nonEmpty(e.Changes))),
		slog.Any("details", json.RawMessage(nonEmpty(e.Details))),
	}
	opt := func(key string, v *string) {
		if v != nil {
			attrs = append(attrs, slog.String(key, *v))
		}
	}
	optID := func(key string, v *int64) {
		if v != nil {
			attrs = append(attrs, slog.Int64(key, *v))
		}
	}
	optID("actor_id", e.ActorID)
	optID("token_id", e.TokenID)
	opt("token_slug", e.TokenSlug)
	opt("token_prefix", e.TokenPrefix)
	opt("reason", e.Reason)
	opt("ip", e.IP)
	opt("user_agent", e.UserAgent)
	opt("request_id", e.RequestID)
	optID("target_id", e.TargetID)
	opt("subject_kind", e.SubjectKind)
	optID("subject_id", e.SubjectID)
	opt("subject_name", e.SubjectName)
	return attrs
}

func nonEmpty(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("{}")
	}
	return raw
}

type ScopeHolderLister interface {
	ListTokenScopeHolders(ctx context.Context, kind string, id int64) ([]store.TokenScopeHolder, error)
}

type CascadeWriter interface {
	Writer
	ScopeHolderLister
}

func SubjectOf(kind string, id int64, name string) *Subject {
	if kind == store.UserKindServiceAccount {
		return &Subject{Kind: TargetServiceAccount, ID: id, Name: name}
	}
	return &Subject{Kind: TargetUser, ID: id, Name: name}
}

func (r *Recorder) TokenScopesGone(ctx context.Context, w CascadeWriter, actor Actor, kind string, id int64, slug string) error {
	holders, err := w.ListTokenScopeHolders(ctx, kind, id)
	if err != nil {
		return err
	}
	key := kind + ":" + slug
	for _, h := range holders {
		action, target := UserTokenUpdate, TargetOf(TargetUser, h.OwnerID, h.OwnerName)
		if h.OwnerKind == store.UserKindServiceAccount {
			action, target = ServiceAccountTokenUpdate, TargetOf(TargetServiceAccount, h.OwnerID, h.OwnerName)
		}
		err := r.Change(ctx, w, Event{
			Action:  action,
			Reason:  kind + " " + slug + " deleted",
			Actor:   actor,
			Target:  target,
			Details: map[string]any{"token_id": h.TokenID, "token_slug": h.TokenSlug},
		}, map[string]any{"scopes": map[string]any{key: h.Permissions}}, map[string]any{"scopes": map[string]any{}})
		if err != nil {
			return err
		}
	}
	return nil
}
