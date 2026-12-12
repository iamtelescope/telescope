package auth

import (
	"context"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/store"
)

func UserTarget(u store.User) audit.Target {
	return audit.TargetOf(audit.TargetUser, u.ID, u.Username)
}

func UserSubject(u store.User) *audit.Subject {
	return &audit.Subject{Kind: audit.TargetUser, ID: u.ID, Name: u.Username}
}

func SignIn(ctx context.Context, rec *audit.Recorder, tx store.Store, u store.User, provider string) (store.Session, error) {
	sess, err := CreateSession(ctx, tx, u.ID)
	if err != nil {
		return store.Session{}, err
	}
	if err := tx.UpdateUserLastLogin(ctx, u.ID, time.Now().UTC()); err != nil {
		return store.Session{}, err
	}
	_, err = rec.Record(ctx, tx, audit.Event{
		Action: audit.UserLogin, Actor: audit.UserActor(u.ID, u.Username), Target: UserTarget(u),
		Details: map[string]any{"provider": provider},
	})
	return sess, err
}

func RecordFailedLogin(ctx context.Context, rec *audit.Recorder, s audit.TxStore, logger *slog.Logger, u store.User, provider, reason string) {
	ctx = context.WithoutCancel(ctx)
	err := audit.InTx(ctx, s, func(tx store.Store) error {
		_, err := rec.Record(ctx, tx, audit.Event{
			Action: audit.UserLoginFailed, Reason: reason, Actor: audit.AnonymousActor(), Target: UserTarget(u),
			Details: map[string]any{"provider": provider},
		})
		return err
	})
	if err != nil {
		logger.LogAttrs(ctx, slog.LevelError, "audit: failed sign-in not recorded",
			slog.Int64("user_id", u.ID), slog.String("error", err.Error()))
	}
}

func (h *Handler) rejectUser(c *gin.Context, u store.User, reason string) {
	h.rejectCredential(c, u.Username, reason)
	RecordFailedLogin(c.Request.Context(), h.audit, h.store, h.logger, u, store.ProviderLocal, reason)
}
