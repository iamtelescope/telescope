package auth

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/store"
)

func defaultGroupReason(provider string) string {
	return "default group for " + provider
}

func EnsureDefaultGroups(ctx context.Context, s audit.TxStore, rec *audit.Recorder, logger *slog.Logger, slugs map[string]string) error {
	for provider, slug := range slugs {
		if slug == "" {
			continue
		}
		if err := ensureGroupAtStart(ctx, s, rec, logger, slug, defaultGroupReason(provider), "created default group", provider); err != nil {
			return fmt.Errorf("%s default group %q: %w", provider, slug, err)
		}
	}
	return nil
}

func MappedGroupReason(provider string) string {
	return "group mapping of " + provider
}

func EnsureMappedGroups(ctx context.Context, s audit.TxStore, rec *audit.Recorder, logger *slog.Logger, slugs map[string][]string) error {
	for provider, groups := range slugs {
		for _, slug := range groups {
			if err := ensureGroupAtStart(ctx, s, rec, logger, slug, MappedGroupReason(provider), "created group of group_mapping", provider); err != nil {
				return fmt.Errorf("%s mapped group %q: %w", provider, slug, err)
			}
		}
	}
	return nil
}

func ensureGroupAtStart(ctx context.Context, s audit.TxStore, rec *audit.Recorder, logger *slog.Logger, slug, reason, message, provider string) error {
	var created bool
	err := audit.InTx(ctx, s, func(tx store.Store) error {
		before, err := tx.GroupSlugExists(ctx, slug)
		if err != nil {
			return err
		}
		if _, err := rolebinding.EnsureGroup(ctx, rec, tx, audit.SystemActor(), slug, reason); err != nil {
			return err
		}
		created = !before
		return nil
	})
	if err != nil {
		return err
	}
	if created {
		logger.LogAttrs(ctx, slog.LevelInfo, message,
			slog.String("provider", provider),
			slog.String("group", slug))
	}
	return nil
}

func JoinDefaultGroup(ctx context.Context, rec *audit.Recorder, tx store.Store, slug string, u store.User, provider string) error {
	if slug == "" {
		return nil
	}
	if err := tx.LockServiceAccountGraph(ctx); err != nil {
		return err
	}
	reason := defaultGroupReason(provider)
	g, err := rolebinding.EnsureGroup(ctx, rec, tx, audit.SystemActor(), slug, reason)
	if err != nil {
		return err
	}
	return rolebinding.JoinGroup(ctx, rec, tx, audit.SystemActor(), UserSubject(u), g, reason)
}
