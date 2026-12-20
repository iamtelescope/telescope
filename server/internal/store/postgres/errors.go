package postgres

import (
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/iamtelescope/telescope/internal/store"
)

const (
	pgUniqueViolation = "23505"

	usersUsernameKey = "users_username_key"

	groupsSlugKey = "groups_slug_key"

	rolesKindSlugKey = "roles_kind_slug_key"
	rolesKindNameKey = "roles_kind_name_key"

	sourcesSlugKey = "sources_slug_key"

	connectionsSlugKey = "connections_slug_key"

	apiTokensUserSlugKey = "api_tokens_user_slug_key"

	savedViewsSourceSlugKey = "saved_views_source_slug_key"

	guardrailOverridesConnectionKey = "guardrail_overrides_connection_key"
	guardrailOverridesSourceKey     = "guardrail_overrides_source_key"
	systemOverridesSubjectKey       = "system_guardrail_overrides_subject_key"

	deviceUserCodeKey = "oauth_device_requests_user_code_hash_key"
)

func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
		switch pgErr.ConstraintName {
		case usersUsernameKey:
			return store.ErrUsernameTaken
		case groupsSlugKey:
			return store.ErrGroupSlugTaken
		case rolesKindSlugKey:
			return store.ErrRoleSlugTaken
		case rolesKindNameKey:
			return store.ErrRoleNameTaken
		case sourcesSlugKey:
			return store.ErrSourceSlugTaken
		case connectionsSlugKey:
			return store.ErrConnectionSlugTaken
		case apiTokensUserSlugKey:
			return store.ErrAPITokenSlugTaken
		case savedViewsSourceSlugKey:
			return store.ErrSavedViewSlugTaken
		case guardrailOverridesConnectionKey, guardrailOverridesSourceKey, systemOverridesSubjectKey:
			return store.ErrGuardrailOverrideExists
		case deviceUserCodeKey:
			return store.ErrUserCodeTaken
		}
	}
	return err
}
