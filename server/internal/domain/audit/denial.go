package audit

import (
	"context"
	"errors"
	"log/slog"

	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/store"
)

type denial interface {
	DenialReason() string
}

type denialDetails interface {
	DenialDetails() map[string]any
}

func (r *Recorder) Refused(ctx context.Context, s TxStore, err error, ev Event) {
	var d denial
	if !errors.As(err, &d) {
		return
	}
	var dd denialDetails
	if errors.As(err, &dd) {
		details := map[string]any{}
		for k, v := range ev.Details {
			details[k] = v
		}
		for k, v := range dd.DenialDetails() {
			details[k] = v
		}
		ev.Details = details
	}
	r.Deny(ctx, s, ev, d.DenialReason())
}

func (r *Recorder) Deny(ctx context.Context, s TxStore, ev Event, reason string) {
	ev.Outcome, ev.Reason, ev.Changes = OutcomeDenied, reason, nil
	ctx = conditional.Persist(context.WithoutCancel(ctx))
	err := InTx(ctx, s, func(tx store.Store) error {
		_, err := r.Record(ctx, tx, ev)
		return err
	})
	if err != nil {
		r.logger.LogAttrs(ctx, slog.LevelError, "audit: denial not recorded",
			slog.String("action", string(ev.Action)), slog.String("error", err.Error()))
	}
}

func (r *Recorder) Refuse(ctx context.Context, s TxStore, err error, u model.Principal, action Action, target Target) {
	r.Refused(ctx, s, err, Event{Action: action, Actor: ActorFrom(u), Target: target})
}

func Requested(kind, slug string) Target {
	return Target{Kind: kind, Slug: slug}
}

type attemptKey struct{}

func Attempting(ctx context.Context, a Action) context.Context {
	return context.WithValue(ctx, attemptKey{}, a)
}

func AttemptFrom(ctx context.Context) Action {
	a, _ := ctx.Value(attemptKey{}).(Action)
	return a
}
