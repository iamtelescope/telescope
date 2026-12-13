-- +goose Up

-- ----------------------------------------------------------------------------
-- 00001_initial_schema (Postgres)
--
-- The whole schema in one migration. The history that led here (twenty
-- pre-release steps) was squashed before the first release of the Go server:
-- no installation ever ran it, so there was nothing for the steps to protect.
--
-- Conventions that hold across the tables:
--
-- * BIGINT identity keys stay internal. What people and the API address is a
--   slug (sources, connections, groups, API tokens, service accounts), in one
--   format, checked here and in internal/common/slug.go:
--   ^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$ -- set on create, never changed.
-- * A service account is a users row of kind 'service_account'. The composite
--   (id, kind) foreign keys let the database refuse a binding that names a
--   person where an account is meant.
-- * A role binding has exactly one subject, a user or a group, and at most one
--   row per (subject, object, role).
-- * Bearer credentials (session ids, API tokens) are stored as sha256 hashes;
--   connection secrets as ciphertext. Neither is ever readable back.
-- ----------------------------------------------------------------------------

-- Users and sessions --------------------------------------------------------

CREATE TABLE users (
    id                BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    uid               UUID        NOT NULL DEFAULT gen_random_uuid() CONSTRAINT users_uid_key UNIQUE,
    provider          TEXT        NULL,
    provider_user_id  TEXT        NULL,
    password_hash     TEXT        NULL,
    is_active         BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_login_at     TIMESTAMPTZ NULL,
    username          TEXT        NOT NULL UNIQUE,
    avatar_url        TEXT        NOT NULL DEFAULT '',
    invite_code_hash  TEXT        NULL,
    invite_expires_at TIMESTAMPTZ NULL,
    first_name        TEXT        NOT NULL DEFAULT '',
    last_name         TEXT        NOT NULL DEFAULT '',
    kind              TEXT        NOT NULL DEFAULT 'user',
    description       TEXT        NULL,
    created_by        BIGINT      NULL REFERENCES users(id) ON DELETE SET NULL,

    UNIQUE (provider, provider_user_id),
    CONSTRAINT users_id_kind_key UNIQUE (id, kind),
    CONSTRAINT users_kind CHECK (kind IN ('user', 'service_account')),
    -- A person signs in with a local password, a pending invite, or an
    -- identity provider; an account has no credential of its own at all.
    CONSTRAINT users_provider_shape CHECK (
        (kind = 'user' AND provider = 'local' AND password_hash IS NOT NULL) OR
        (kind = 'user' AND provider = 'local' AND password_hash IS NULL AND invite_code_hash IS NOT NULL AND invite_expires_at IS NOT NULL) OR
        (kind = 'user' AND provider <> 'local' AND provider_user_id IS NOT NULL) OR
        (kind = 'service_account' AND provider IS NULL AND provider_user_id IS NULL
            AND password_hash IS NULL AND invite_code_hash IS NULL AND invite_expires_at IS NULL)
    ),
    CONSTRAINT users_kind_fields CHECK (
        (kind = 'user' AND description IS NULL AND created_by IS NULL) OR
        (kind = 'service_account' AND description IS NOT NULL)
    ),
    -- A person's username is whatever their provider says; an account's is its slug.
    CONSTRAINT users_service_account_slug_format
        CHECK (kind <> 'service_account' OR username ~ '^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$')
);

CREATE TABLE sessions (
    id           TEXT        PRIMARY KEY,
    user_id      BIGINT      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at   TIMESTAMPTZ NOT NULL,
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX sessions_user_id_idx    ON sessions (user_id);
CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);

-- Sign-in throttle: one counter per key and fixed window.
CREATE TABLE login_attempts (
    key          TEXT        PRIMARY KEY,
    window_start TIMESTAMPTZ NOT NULL,
    count        INTEGER     NOT NULL
);

CREATE INDEX login_attempts_window_start_idx ON login_attempts (window_start);

-- Groups --------------------------------------------------------------------

CREATE TABLE groups (
    id         BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    uid        UUID        NOT NULL DEFAULT gen_random_uuid() CONSTRAINT groups_uid_key UNIQUE,
    name       TEXT        NOT NULL,
    slug       TEXT        NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT groups_slug_format CHECK (slug ~ '^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$')
);

CREATE TABLE user_groups (
    id         BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    BIGINT      NOT NULL REFERENCES users(id)  ON DELETE CASCADE,
    group_id   BIGINT      NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    granted_by TEXT        NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE (user_id, group_id)
);

CREATE INDEX user_groups_user_id_idx  ON user_groups (user_id);
CREATE INDEX user_groups_group_id_idx ON user_groups (group_id);

CREATE TABLE oidc_issuers (
    slug     TEXT        PRIMARY KEY,
    issuer   TEXT        NOT NULL,
    bound_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Connections and sources ---------------------------------------------------

CREATE TABLE connections (
    id          BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    uid         UUID        NOT NULL DEFAULT gen_random_uuid() CONSTRAINT connections_uid_key UNIQUE,
    kind        TEXT        NOT NULL,
    name        TEXT        NOT NULL,
    description TEXT        NOT NULL DEFAULT '',
    data        JSONB       NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Passwords, keys and kubeconfigs, sealed with TELESCOPE_ENCRYPTION_KEY.
    -- Never part of data, never returned by any API.
    secrets     BYTEA       NULL,
    slug        TEXT        NOT NULL UNIQUE,

    CONSTRAINT connections_slug_format CHECK (slug ~ '^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$')
);

CREATE TABLE sources (
    id                     BIGINT  GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    uid                    UUID    NOT NULL DEFAULT gen_random_uuid() CONSTRAINT sources_uid_key UNIQUE,
    kind                   TEXT    NOT NULL,
    slug                   TEXT    NOT NULL UNIQUE,
    name                   TEXT    NOT NULL,
    description            TEXT    NOT NULL,
    time_column            TEXT    NOT NULL,
    date_column            TEXT    NOT NULL,
    uniq_column            TEXT    NOT NULL,
    severity_column        TEXT    NOT NULL,
    severity_rules         JSONB   NULL,
    columns                JSONB   NOT NULL,
    transformers           JSONB   NOT NULL DEFAULT '[]',
    renderers              JSONB   NOT NULL DEFAULT '[]',
    default_chosen_columns JSONB   NOT NULL,
    support_raw_query      BOOLEAN NOT NULL,
    execute_query_on_open  BOOLEAN NOT NULL DEFAULT TRUE,
    context_columns        JSONB   NOT NULL,
    conn_id                BIGINT  NULL REFERENCES connections(id) ON DELETE SET NULL,
    data                   JSONB   NOT NULL DEFAULT '{}',
    query_mode             TEXT    NOT NULL DEFAULT 'separate',
    created_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT sources_slug_format CHECK (slug ~ '^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$')
);

CREATE INDEX sources_conn_id_idx ON sources (conn_id);

-- A view's slug is unique per (source, owner): two people may each have one
-- with the same slug on the same source.
CREATE TABLE saved_views (
    id            BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    uid           UUID        NOT NULL DEFAULT gen_random_uuid() CONSTRAINT saved_views_uid_key UNIQUE,
    slug          TEXT        NOT NULL DEFAULT '',
    name          TEXT        NOT NULL,
    description   TEXT        NOT NULL,
    source_id     BIGINT      NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    user_id       BIGINT      NULL REFERENCES users(id) ON DELETE SET NULL,
    scope         TEXT        NOT NULL DEFAULT 'personal' CHECK (scope IN ('personal', 'source')),
    shared        BOOLEAN     NOT NULL DEFAULT FALSE,
    data          JSONB       NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by_id BIGINT      NULL REFERENCES users(id) ON DELETE SET NULL,
    version       INTEGER     NOT NULL DEFAULT 1 CHECK (version > 0),

    CONSTRAINT saved_views_source_slug_key UNIQUE (source_id, slug)
);

CREATE INDEX saved_views_source_id_idx     ON saved_views (source_id);
CREATE INDEX saved_views_user_id_idx       ON saved_views (user_id);
CREATE INDEX saved_views_updated_by_id_idx ON saved_views (updated_by_id);

-- Custom roles --------------------------------------------------------------

CREATE TABLE roles (
    id          BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind        TEXT        NOT NULL,
    slug        TEXT        NOT NULL,
    name        TEXT        NOT NULL,
    description TEXT        NOT NULL DEFAULT '',
    permissions TEXT[]      NOT NULL DEFAULT '{}',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT roles_kind_slug_key UNIQUE (kind, slug),
    CONSTRAINT roles_kind_name_key UNIQUE (kind, name),
    CONSTRAINT roles_kind_check CHECK (kind IN ('global', 'source', 'connection', 'service_account')),
    CONSTRAINT roles_slug_format CHECK (slug ~ '^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$' AND slug NOT LIKE 'tlsc-%')
);

-- Role bindings -------------------------------------------------------------

CREATE TABLE global_role_bindings (
    id         BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    BIGINT      NULL REFERENCES users(id)  ON DELETE CASCADE,
    group_id   BIGINT      NULL REFERENCES groups(id) ON DELETE CASCADE,
    role       TEXT        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT global_role_bindings_subject_xor CHECK ((user_id IS NULL) <> (group_id IS NULL))
);

CREATE INDEX global_role_bindings_user_id_idx  ON global_role_bindings (user_id);
CREATE INDEX global_role_bindings_group_id_idx ON global_role_bindings (group_id);
CREATE UNIQUE INDEX global_role_bindings_user_uq  ON global_role_bindings (user_id, role)  WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX global_role_bindings_group_uq ON global_role_bindings (group_id, role) WHERE group_id IS NOT NULL;

CREATE TABLE connection_role_bindings (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id       BIGINT NULL REFERENCES users(id)  ON DELETE CASCADE,
    group_id      BIGINT NULL REFERENCES groups(id) ON DELETE CASCADE,
    connection_id BIGINT NOT NULL REFERENCES connections(id) ON DELETE CASCADE,
    role          TEXT   NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT connection_role_bindings_subject_xor CHECK ((user_id IS NULL) <> (group_id IS NULL))
);

CREATE INDEX connection_role_bindings_user_id_idx       ON connection_role_bindings (user_id);
CREATE INDEX connection_role_bindings_group_id_idx      ON connection_role_bindings (group_id);
CREATE INDEX connection_role_bindings_connection_id_idx ON connection_role_bindings (connection_id);
CREATE UNIQUE INDEX connection_role_bindings_user_uq
    ON connection_role_bindings (user_id, connection_id, role) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX connection_role_bindings_group_uq
    ON connection_role_bindings (group_id, connection_id, role) WHERE group_id IS NOT NULL;

CREATE TABLE source_role_bindings (
    id        BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id   BIGINT NULL REFERENCES users(id)  ON DELETE CASCADE,
    group_id  BIGINT NULL REFERENCES groups(id) ON DELETE CASCADE,
    source_id  BIGINT NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    role       TEXT   NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT source_role_bindings_subject_xor CHECK ((user_id IS NULL) <> (group_id IS NULL))
);

CREATE INDEX source_role_bindings_user_id_idx   ON source_role_bindings (user_id);
CREATE INDEX source_role_bindings_group_id_idx  ON source_role_bindings (group_id);
CREATE INDEX source_role_bindings_source_id_idx ON source_role_bindings (source_id);
CREATE UNIQUE INDEX source_role_bindings_user_uq
    ON source_role_bindings (user_id, source_id, role) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX source_role_bindings_group_uq
    ON source_role_bindings (group_id, source_id, role) WHERE group_id IS NOT NULL;

-- A role on a service account may be held by a person, a group or another
-- account, never by the account itself. The longer ways round (a group, a
-- chain of accounts) are refused by the application, which sees the graph.
CREATE TABLE service_account_role_bindings (
    id                   BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id              BIGINT NULL,
    user_kind            TEXT   NULL CHECK (user_kind IN ('user', 'service_account')),
    group_id             BIGINT NULL REFERENCES groups(id) ON DELETE CASCADE,
    service_account_id   BIGINT NOT NULL,
    service_account_kind TEXT   NOT NULL DEFAULT 'service_account' CHECK (service_account_kind = 'service_account'),
    role                 TEXT   NOT NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),

    FOREIGN KEY (user_id, user_kind) REFERENCES users(id, kind) ON DELETE CASCADE,
    FOREIGN KEY (service_account_id, service_account_kind) REFERENCES users(id, kind) ON DELETE CASCADE,
    CONSTRAINT service_account_role_bindings_subject_xor CHECK ((user_id IS NULL) <> (group_id IS NULL)),
    CONSTRAINT service_account_role_bindings_user_kind CHECK ((user_id IS NULL) = (user_kind IS NULL)),
    CONSTRAINT service_account_role_bindings_not_self CHECK (user_id <> service_account_id)
);

CREATE INDEX service_account_role_bindings_sa_idx    ON service_account_role_bindings (service_account_id);
CREATE INDEX service_account_role_bindings_user_idx  ON service_account_role_bindings (user_id);
CREATE INDEX service_account_role_bindings_group_idx ON service_account_role_bindings (group_id);
CREATE UNIQUE INDEX service_account_role_bindings_user_uq
    ON service_account_role_bindings (user_id, service_account_id, role) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX service_account_role_bindings_group_uq
    ON service_account_role_bindings (group_id, service_account_id, role) WHERE group_id IS NOT NULL;

-- API tokens ----------------------------------------------------------------

-- token is the sha256 of the secret; prefix is its first characters, kept to
-- tell tokens apart in a list. The slug is unique per owner.
CREATE TABLE api_tokens (
    id           BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    uid          UUID        NOT NULL DEFAULT gen_random_uuid() CONSTRAINT api_tokens_uid_key UNIQUE,
    user_id      BIGINT      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token        TEXT        NOT NULL UNIQUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    name         TEXT        NOT NULL,
    prefix       TEXT        NOT NULL,
    mode         TEXT        NOT NULL DEFAULT 'full' CHECK (mode IN ('full', 'scoped')),
    expires_at   TIMESTAMPTZ NULL,
    last_used_at TIMESTAMPTZ NULL,
    slug         TEXT        NOT NULL,
    -- 'key' is an API key. 'oauth' is a connection an OAuth client made: token
    -- holds the hash of its access token, expires_at is the "access until" the
    -- user chose at consent, and a refresh moves neither of them forward.
    origin             TEXT        NOT NULL DEFAULT 'key' CHECK (origin IN ('key', 'oauth')),
    client_id          TEXT        NULL,
    resource           TEXT        NULL,
    refresh_hash       TEXT        NULL CONSTRAINT api_tokens_refresh_hash_key UNIQUE,
    access_expires_at  TIMESTAMPTZ NULL,
    refresh_expires_at TIMESTAMPTZ NULL,
    refreshed_at       TIMESTAMPTZ NULL,
    -- Which set of permissions the user chose at consent. The scopes are what
    -- the server checks; this is what the list of connections shows.
    grant_set          TEXT        NULL CHECK (grant_set IN ('explore', 'manage')),

    CONSTRAINT api_tokens_user_slug_key UNIQUE (user_id, slug),
    CONSTRAINT api_tokens_slug_format CHECK (slug ~ '^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$'),
    CONSTRAINT api_tokens_origin_fields CHECK (
        (origin = 'key' AND client_id IS NULL AND resource IS NULL AND refresh_hash IS NULL
            AND access_expires_at IS NULL AND refresh_expires_at IS NULL AND refreshed_at IS NULL
            AND grant_set IS NULL) OR
        (origin = 'oauth' AND mode = 'scoped' AND client_id IS NOT NULL AND resource IS NOT NULL
            AND refresh_hash IS NOT NULL AND access_expires_at IS NOT NULL
            AND refresh_expires_at IS NOT NULL AND refreshed_at IS NOT NULL
            AND grant_set IS NOT NULL)
    )
);

CREATE INDEX api_tokens_user_id_idx ON api_tokens (user_id);

-- Refresh tokens that were already exchanged. One of them shown again means
-- the token leaked, and the connection is revoked. A row is kept as long as
-- its connection lives; nothing deletes it by age. access_hash is the access
-- token that went out with it, so that a revoke by an old access token finds
-- the connection too.
CREATE TABLE oauth_refresh_generations (
    hash        TEXT        PRIMARY KEY,
    token_id    BIGINT      NOT NULL REFERENCES api_tokens(id) ON DELETE CASCADE,
    used_at     TIMESTAMPTZ NOT NULL,
    access_hash TEXT        NOT NULL
);

CREATE INDEX oauth_refresh_generations_token_id_idx ON oauth_refresh_generations (token_id);
CREATE INDEX oauth_refresh_generations_access_hash_idx ON oauth_refresh_generations (access_hash);

-- An authorization request from /oauth/authorize, kept on the server so that
-- the consent refers to it and not to form fields. The decision adds the
-- chosen scopes and the code; the exchange adds the connection it made.
CREATE TABLE oauth_authorization_requests (
    id              BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    uid             TEXT        NOT NULL CONSTRAINT oauth_authorization_requests_uid_key UNIQUE,
    user_id         BIGINT      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    client_id       TEXT        NOT NULL,
    client_name     TEXT        NOT NULL,
    redirect_uri    TEXT        NOT NULL,
    state           TEXT        NOT NULL,
    code_challenge  TEXT        NOT NULL,
    resource        TEXT        NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL,
    expires_at      TIMESTAMPTZ NOT NULL,
    decided_at      TIMESTAMPTZ NULL,
    scopes          JSONB       NULL,
    access_until    TIMESTAMPTZ NULL,
    grant_set       TEXT        NULL,
    -- The name the user gave the connection at the consent; NULL means the
    -- name of the client.
    connection_name TEXT        NULL,
    code_hash       TEXT        NULL CONSTRAINT oauth_authorization_requests_code_hash_key UNIQUE,
    code_expires_at TIMESTAMPTZ NULL,
    consumed_at     TIMESTAMPTZ NULL,
    token_id        BIGINT      NULL REFERENCES api_tokens(id) ON DELETE SET NULL
);

CREATE INDEX oauth_authorization_requests_created_at_idx ON oauth_authorization_requests (created_at);
CREATE INDEX oauth_authorization_requests_user_id_idx ON oauth_authorization_requests (user_id);
CREATE INDEX oauth_authorization_requests_token_id_idx ON oauth_authorization_requests (token_id);

-- A scoped token can do only what its scopes list, intersected with its owner.
-- A scope names a source, a connection, a service account, every one of a
-- kind (no target), or global permissions.
CREATE TABLE api_token_scopes (
    id                   BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    token_id             BIGINT NOT NULL REFERENCES api_tokens(id) ON DELETE CASCADE,
    kind                 TEXT   NOT NULL CHECK (kind IN ('global', 'source', 'connection', 'service_account')),
    source_id            BIGINT NULL REFERENCES sources(id) ON DELETE CASCADE,
    connection_id        BIGINT NULL REFERENCES connections(id) ON DELETE CASCADE,
    service_account_id   BIGINT NULL,
    service_account_kind TEXT   NULL CHECK (service_account_kind = 'service_account'),
    permissions          TEXT[] NOT NULL,

    FOREIGN KEY (service_account_id, service_account_kind) REFERENCES users(id, kind) ON DELETE CASCADE,
    CONSTRAINT api_token_scopes_service_account_kind CHECK ((service_account_id IS NULL) = (service_account_kind IS NULL)),
    CONSTRAINT api_token_scopes_target CHECK (
        (kind = 'global'          AND source_id IS NULL AND connection_id IS NULL AND service_account_id IS NULL) OR
        (kind = 'source'          AND connection_id IS NULL AND service_account_id IS NULL) OR
        (kind = 'connection'      AND source_id IS NULL AND service_account_id IS NULL) OR
        (kind = 'service_account' AND source_id IS NULL AND connection_id IS NULL)
    )
);

CREATE INDEX api_token_scopes_token_idx ON api_token_scopes (token_id);

-- Kubernetes metadata cache -------------------------------------------------

-- What the background poller last saw per source and context. A context's
-- generation names the selectors it was collected under, so rows collected
-- for a narrower scope are never served for a wider one.
CREATE TABLE k8s_context_state (
    source_id  BIGINT      NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    context    TEXT        NOT NULL,
    state      TEXT        NOT NULL,
    synced_at  TIMESTAMPTZ NULL,
    error      TEXT        NOT NULL DEFAULT '',
    generation TEXT        NOT NULL DEFAULT '',

    PRIMARY KEY (source_id, context)
);

CREATE TABLE k8s_namespace (
    source_id BIGINT NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    context   TEXT   NOT NULL,
    name      TEXT   NOT NULL,

    PRIMARY KEY (source_id, context, name)
);

CREATE TABLE k8s_pod (
    source_id     BIGINT      NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    context       TEXT        NOT NULL,
    namespace     TEXT        NOT NULL,
    name          TEXT        NOT NULL,
    phase         TEXT        NOT NULL DEFAULT '',
    node          TEXT        NOT NULL DEFAULT '',
    started_at    TIMESTAMPTZ NULL,
    labels        JSONB       NOT NULL DEFAULT '{}',
    annotations   JSONB       NOT NULL DEFAULT '{}',
    -- Lets an upsert skip a pod whose state did not change.
    row_hash      BYTEA       NOT NULL,
    seen_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    workload_kind TEXT        NULL,
    workload_name TEXT        NULL,

    PRIMARY KEY (source_id, context, namespace, name)
);

CREATE INDEX k8s_pod_workload_idx ON k8s_pod (source_id, context, namespace, workload_name);
CREATE INDEX k8s_pod_labels_idx   ON k8s_pod USING gin (labels jsonb_path_ops);

CREATE TABLE k8s_container (
    source_id BIGINT NOT NULL,
    context   TEXT   NOT NULL,
    namespace TEXT   NOT NULL,
    pod       TEXT   NOT NULL,
    name      TEXT   NOT NULL,

    PRIMARY KEY (source_id, context, namespace, pod, name),
    FOREIGN KEY (source_id, context, namespace, pod)
        REFERENCES k8s_pod (source_id, context, namespace, name) ON DELETE CASCADE
);

-- Background work -----------------------------------------------------------

-- One holder per (kind, scope) -- e.g. the poller of one source. A lease that
-- is not renewed before expires_at may be taken over.
CREATE TABLE background_lease (
    kind        TEXT        NOT NULL,
    scope       TEXT        NOT NULL,
    owner       TEXT        NOT NULL,
    acquired_at TIMESTAMPTZ NOT NULL,
    renewed_at  TIMESTAMPTZ NOT NULL,
    expires_at  TIMESTAMPTZ NOT NULL,

    PRIMARY KEY (kind, scope)
);

CREATE INDEX background_lease_kind_expiry_idx ON background_lease (kind, expires_at);

-- Query limits --------------------------------------------------------------

-- One row per connection and per source, inserted by the store in the same
-- statement as the entity. NULL means no limit, except timeout_ms, which is
-- always set.
CREATE TABLE guardrails (
    id                      BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    connection_id           BIGINT      NULL REFERENCES connections (id) ON DELETE CASCADE,
    source_id               BIGINT      NULL REFERENCES sources (id) ON DELETE CASCADE,
    max_concurrent          INTEGER     NULL,
    max_concurrent_per_user INTEGER     NULL,
    rate_requests           INTEGER     NULL,
    rate_period_ms          BIGINT      NULL,
    rate_per_user_requests  INTEGER     NULL,
    rate_per_user_period_ms BIGINT      NULL,
    timeout_ms              BIGINT      NOT NULL,
    max_time_range_ms       BIGINT      NULL,
    mcp_logs_max_rows       INTEGER     NULL,
    mcp_logs_max_bytes      INTEGER     NULL,
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT guardrails_owner_chk CHECK ((connection_id IS NULL) <> (source_id IS NULL)),
    CONSTRAINT guardrails_connection_key UNIQUE (connection_id),
    CONSTRAINT guardrails_source_key UNIQUE (source_id),
    CONSTRAINT guardrails_rate_chk CHECK ((rate_requests IS NULL) = (rate_period_ms IS NULL)),
    CONSTRAINT guardrails_rate_per_user_chk
        CHECK ((rate_per_user_requests IS NULL) = (rate_per_user_period_ms IS NULL)),
    CONSTRAINT guardrails_timeout_chk CHECK (timeout_ms BETWEEN 1000 AND 300000),
    CONSTRAINT guardrails_positive_chk CHECK (
        coalesce(max_concurrent, 1) > 0 AND
        coalesce(max_concurrent_per_user, 1) > 0 AND
        coalesce(rate_requests, 1) > 0 AND
        coalesce(rate_period_ms, 1) > 0 AND
        coalesce(rate_per_user_requests, 1) > 0 AND
        coalesce(rate_per_user_period_ms, 1) > 0 AND
        coalesce(max_time_range_ms, 1) > 0 AND
        coalesce(mcp_logs_max_rows, 1) > 0 AND
        coalesce(mcp_logs_max_bytes, 1) > 0)
);

-- One subject's exception to the per-user limits of one connection or source.
-- Each value: NULL = as on the entity, 0 = no limit, > 0 = its own value; the
-- timeout has no "no limit". bypass_shared: the entity's limits on everyone
-- count this subject's queries but never refuse them.
CREATE TABLE guardrail_overrides (
    id                      BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    connection_id           BIGINT      NULL REFERENCES connections (id) ON DELETE CASCADE,
    source_id               BIGINT      NULL REFERENCES sources (id) ON DELETE CASCADE,
    subject_id              BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    max_concurrent_per_user INTEGER     NULL,
    rate_per_user_requests  INTEGER     NULL,
    rate_per_user_period_ms BIGINT      NULL,
    timeout_ms              BIGINT      NULL,
    max_time_range_ms       BIGINT      NULL,
    mcp_logs_max_rows       INTEGER     NULL,
    mcp_logs_max_bytes      INTEGER     NULL,
    bypass_shared           BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT guardrail_overrides_owner_chk CHECK ((connection_id IS NULL) <> (source_id IS NULL)),
    CONSTRAINT guardrail_overrides_connection_key UNIQUE (connection_id, subject_id),
    CONSTRAINT guardrail_overrides_source_key UNIQUE (source_id, subject_id),
    CONSTRAINT guardrail_overrides_rate_chk CHECK (
        (rate_per_user_requests IS NULL AND rate_per_user_period_ms IS NULL) OR
        (rate_per_user_requests = 0 AND rate_per_user_period_ms = 0) OR
        (rate_per_user_requests > 0 AND rate_per_user_period_ms > 0)),
    CONSTRAINT guardrail_overrides_timeout_chk CHECK (timeout_ms BETWEEN 1000 AND 300000),
    CONSTRAINT guardrail_overrides_values_chk CHECK (
        coalesce(max_concurrent_per_user, 0) >= 0 AND
        coalesce(max_time_range_ms, 0) >= 0 AND
        coalesce(mcp_logs_max_rows, 1) > 0 AND
        coalesce(mcp_logs_max_bytes, 1) > 0)
);

CREATE INDEX guardrail_overrides_subject_idx ON guardrail_overrides (subject_id);

-- Counters. UNLOGGED: lost on a crash or failover, which only resets them.
-- No foreign keys: checking one on every lease insert would take a key-share
-- lock on the same sources/connections row from hundreds of transactions.
-- Deleting a source or connection deletes its counters in the same statement.

-- One row per query in flight.
CREATE UNLOGGED TABLE guardrail_leases (
    id            BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    connection_id BIGINT      NOT NULL,
    source_id     BIGINT      NOT NULL,
    subject_id    BIGINT      NOT NULL,
    token_slug    TEXT        NULL,
    operation     TEXT        NOT NULL,
    started_at    TIMESTAMPTZ NOT NULL,
    expires_at    TIMESTAMPTZ NOT NULL
);

CREATE INDEX guardrail_leases_connection_idx ON guardrail_leases (connection_id, subject_id);
CREATE INDEX guardrail_leases_source_idx ON guardrail_leases (source_id, subject_id);

-- GCRA state, one row per rate key. Exactly one of connection_id and
-- source_id is set; subject_id is 0 for the limit on everyone.
CREATE UNLOGGED TABLE guardrail_rate_state (
    connection_id BIGINT      NOT NULL DEFAULT 0,
    source_id     BIGINT      NOT NULL DEFAULT 0,
    subject_id    BIGINT      NOT NULL DEFAULT 0,
    tat           TIMESTAMPTZ NOT NULL,

    PRIMARY KEY (connection_id, source_id, subject_id)
);

-- System guardrails ---------------------------------------------------------

-- Limits on calls to Telescope itself, per person or service account: calls
-- to the API (gRPC and /ui/v1 together) and calls to MCP. One row, inserted
-- here. NULL means no limit.
CREATE TABLE system_guardrails (
    id                 BOOLEAN     PRIMARY KEY DEFAULT TRUE,
    api_rate_requests  INTEGER     NULL,
    api_rate_period_ms BIGINT      NULL,
    mcp_rate_requests  INTEGER     NULL,
    mcp_rate_period_ms BIGINT      NULL,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT system_guardrails_one_row_chk CHECK (id),
    CONSTRAINT system_guardrails_api_rate_chk CHECK (
        (api_rate_requests IS NULL AND api_rate_period_ms IS NULL) OR
        (api_rate_requests > 0 AND api_rate_period_ms > 0)),
    CONSTRAINT system_guardrails_mcp_rate_chk CHECK (
        (mcp_rate_requests IS NULL AND mcp_rate_period_ms IS NULL) OR
        (mcp_rate_requests > 0 AND mcp_rate_period_ms > 0))
);

INSERT INTO system_guardrails DEFAULT VALUES;

-- One subject's exception to the system limits. Each pair: NULL = as for
-- everyone, 0 = no limit, > 0 = its own value.
CREATE TABLE system_guardrail_overrides (
    id                 BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    subject_id         BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    api_rate_requests  INTEGER     NULL,
    api_rate_period_ms BIGINT      NULL,
    mcp_rate_requests  INTEGER     NULL,
    mcp_rate_period_ms BIGINT      NULL,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT system_guardrail_overrides_subject_key UNIQUE (subject_id),
    CONSTRAINT system_guardrail_overrides_api_rate_chk CHECK (
        (api_rate_requests IS NULL AND api_rate_period_ms IS NULL) OR
        (api_rate_requests = 0 AND api_rate_period_ms = 0) OR
        (api_rate_requests > 0 AND api_rate_period_ms > 0)),
    CONSTRAINT system_guardrail_overrides_mcp_rate_chk CHECK (
        (mcp_rate_requests IS NULL AND mcp_rate_period_ms IS NULL) OR
        (mcp_rate_requests = 0 AND mcp_rate_period_ms = 0) OR
        (mcp_rate_requests > 0 AND mcp_rate_period_ms > 0))
);

-- GCRA state of the system limits, one row per operation ('api', 'mcp') and
-- subject. UNLOGGED and without a foreign key, as guardrail_rate_state.
CREATE UNLOGGED TABLE system_rate_state (
    operation  TEXT        NOT NULL,
    subject_id BIGINT      NOT NULL,
    tat        TIMESTAMPTZ NOT NULL,

    PRIMARY KEY (operation, subject_id)
);

-- Settings of the whole installation that are changed at run time and must
-- be the same in every process. One row, inserted here.
CREATE TABLE system_settings (
    id         BOOLEAN     PRIMARY KEY DEFAULT TRUE,
    mcp_access TEXT        NOT NULL DEFAULT 'everyone',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT system_settings_one_row_chk CHECK (id),
    CONSTRAINT system_settings_mcp_access_chk CHECK (mcp_access IN ('off', 'permission', 'everyone'))
);

INSERT INTO system_settings DEFAULT VALUES;

-- Audit: one row per change, sign-in, refusal or cleanup run. No foreign
-- keys: a row names its actor, target and subject by id and by the name they
-- had then, and outlives all three. Written in the transaction of the change
-- it records. A target is always a top-level entity (connection, source, user,
-- service account, group) or `global`; what is nested in it goes in details.
-- time is when the row is written (clock_timestamp), not when its transaction
-- began: a change that waited for a lock sorts after the one it waited for.
CREATE TABLE audit_events (
    id           BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    time         TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    action       TEXT        NOT NULL,
    category     TEXT        NOT NULL,
    outcome      TEXT        NOT NULL,
    reason       TEXT        NULL,
    actor_kind   TEXT        NOT NULL,
    actor_id     BIGINT      NULL,
    actor_name   TEXT        NOT NULL DEFAULT '',
    token_id     BIGINT      NULL,
    token_slug   TEXT        NULL,
    token_prefix TEXT        NULL,
    via          TEXT        NOT NULL,
    ip           INET        NULL,
    user_agent   TEXT        NULL,
    request_id   TEXT        NULL,
    target_kind  TEXT        NOT NULL,
    target_id    BIGINT      NULL,
    target_slug  TEXT        NOT NULL DEFAULT '',
    subject_kind TEXT        NULL,
    subject_id   BIGINT      NULL,
    subject_name TEXT        NULL,
    changes      JSONB       NOT NULL DEFAULT '{}',
    details      JSONB       NOT NULL DEFAULT '{}',

    CONSTRAINT audit_events_category_chk CHECK (category IN ('change', 'activity', 'maintenance')),
    CONSTRAINT audit_events_outcome_chk CHECK (outcome IN ('ok', 'denied')),
    CONSTRAINT audit_events_actor_kind_chk CHECK (actor_kind IN ('user', 'service_account', 'system', 'anonymous')),
    CONSTRAINT audit_events_via_chk CHECK (via IN ('ui', 'api', 'mcp', 'system')),
    CONSTRAINT audit_events_target_kind_chk
        CHECK (target_kind IN ('connection', 'source', 'user', 'service_account', 'group', 'role', 'global'))
);

CREATE INDEX audit_events_time_idx ON audit_events (time, id);
CREATE INDEX audit_events_target_idx ON audit_events (target_kind, target_id, time);
CREATE INDEX audit_events_actor_idx ON audit_events (actor_id, time);
CREATE INDEX audit_events_token_idx ON audit_events (token_id, time);
CREATE INDEX audit_events_subject_idx ON audit_events (subject_kind, subject_id, time);
CREATE INDEX audit_events_action_idx ON audit_events (action, time);
CREATE INDEX audit_events_category_idx ON audit_events (category, time);

-- One row per deleted target: the cleaner removes the target's history once
-- the row is older than the retention. Never deleted itself, so an event about
-- the target that arrives late is still cleaned on a later run.
CREATE TABLE audit_deletions (
    target_kind TEXT        NOT NULL,
    target_id   BIGINT      NOT NULL,
    deleted_at  TIMESTAMPTZ NOT NULL DEFAULT now(),

    PRIMARY KEY (target_kind, target_id)
);

-- +goose Down

DROP TABLE audit_deletions;
DROP TABLE audit_events;
DROP TABLE system_settings;
DROP TABLE system_rate_state;
DROP TABLE system_guardrail_overrides;
DROP TABLE system_guardrails;
DROP TABLE guardrail_rate_state;
DROP TABLE guardrail_leases;
DROP TABLE guardrail_overrides;
DROP TABLE guardrails;
DROP TABLE background_lease;
DROP TABLE k8s_container;
DROP TABLE k8s_pod;
DROP TABLE k8s_namespace;
DROP TABLE k8s_context_state;
DROP TABLE oauth_authorization_requests;
DROP TABLE oauth_refresh_generations;
DROP TABLE api_token_scopes;
DROP TABLE api_tokens;
DROP TABLE service_account_role_bindings;
DROP TABLE source_role_bindings;
DROP TABLE connection_role_bindings;
DROP TABLE global_role_bindings;
DROP TABLE roles;
DROP TABLE saved_views;
DROP TABLE sources;
DROP TABLE connections;
DROP TABLE oidc_issuers;
DROP TABLE user_groups;
DROP TABLE groups;
DROP TABLE login_attempts;
DROP TABLE sessions;
DROP TABLE users;
