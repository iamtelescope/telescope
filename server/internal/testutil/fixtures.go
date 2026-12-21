package testutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil/testdb"
)

func UniqueUsername(t testing.TB) string {
	t.Helper()
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("test-%d-%s", time.Now().UnixNano(), hex.EncodeToString(b[:]))
}

func UniqueSlug(t testing.TB, prefix string) string {
	t.Helper()
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s-%d-%s", prefix, time.Now().UnixNano(), hex.EncodeToString(b[:]))
}

func UniqueProviderID(t testing.TB) string {
	t.Helper()
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func CreateLocalUser(t testing.TB, s store.Store, username, password string) store.User {
	t.Helper()
	return createUserForTest(t, s, username, password, false)
}

func CreateAdminUser(t testing.TB, s store.Store, username, password string) store.User {
	t.Helper()
	return createUserForTest(t, s, username, password, true)
}

var passwordHashes sync.Map

func PasswordHash(t testing.TB, password string) string {
	t.Helper()
	if h, ok := passwordHashes.Load(password); ok {
		return h.(string)
	}
	hash, err := auth.Hash(password)
	if err != nil {
		t.Fatalf("testutil: hash: %v", err)
	}
	h, _ := passwordHashes.LoadOrStore(password, hash)
	return h.(string)
}

func createUserForTest(t testing.TB, s store.Store, username, password string, isAdmin bool) store.User {
	t.Helper()
	hash := PasswordHash(t, password)
	user, err := s.CreateUser(context.Background(), store.CreateUserParams{
		Username:     username,
		FirstName:    "Test",
		LastName:     "User",
		Provider:     store.ProviderLocal,
		PasswordHash: &hash,
		IsActive:     true,
	})
	if err != nil {
		t.Fatalf("testutil: CreateUser: %v", err)
	}
	t.Cleanup(func() {
		_ = s.DeleteUser(context.Background(), user.ID)
	})
	if isAdmin {
		groupName := UniqueGroupName(t)
		if err := s.AddUserToGroupWithGlobalRole(context.Background(), user.ID, groupName, rbac.RoleGlobalAdmin); err != nil {
			t.Fatalf("testutil: AddUserToGroupWithGlobalRole: %v", err)
		}
		t.Cleanup(func() {
			if g, err := s.GetGroupBySlug(context.Background(), groupName); err == nil {
				_ = s.DeleteGroup(context.Background(), g.ID)
			}
		})
	}
	return user
}

func UniqueGroupName(t testing.TB) string {
	t.Helper()
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("grp-%d-%s", time.Now().UnixNano(), hex.EncodeToString(b[:]))
}

func CreateGroup(t testing.TB, s store.Store, name string) int64 {
	t.Helper()
	return testdb.New(t, s).CreateGroup(name)
}

func pgPool(t testing.TB, s store.Store) *pgstore.Store {
	t.Helper()
	ss, ok := s.(*pgstore.Store)
	if !ok {
		t.Fatalf("testutil: store is %T, want *pgstore.Store", s)
	}
	return ss
}

func AddUserToGroup(t testing.TB, s store.Store, userID, groupID int64) {
	t.Helper()
	ss := pgPool(t, s)
	_, err := ss.Pool().Exec(context.Background(),
		`INSERT INTO user_groups (user_id, group_id) VALUES ($1, $2)`, userID, groupID)
	if err != nil {
		t.Fatalf("testutil: AddUserToGroup: %v", err)
	}
	t.Cleanup(func() {
		_, _ = ss.Pool().Exec(context.Background(),
			`DELETE FROM user_groups WHERE user_id = $1 AND group_id = $2`, userID, groupID)
	})
}

func CreateAPITokenForUser(t testing.TB, s store.Store, userID int64, name, token string) {
	t.Helper()
	ss := pgPool(t, s)
	hashed := common.HashSecret(token)
	_, err := ss.Pool().Exec(context.Background(),
		`INSERT INTO api_tokens (user_id, token, name, prefix, slug) VALUES ($1, $2, $3, $4, $5)`,
		userID, hashed, name, common.APITokenDisplayPrefix(token), common.SlugWithSuffix("tok", common.RandomSlugTail(8)))
	if err != nil {
		t.Fatalf("testutil: CreateAPITokenForUser: %v", err)
	}
	t.Cleanup(func() {
		_, _ = ss.Pool().Exec(context.Background(),
			`DELETE FROM api_tokens WHERE token = $1`, hashed)
	})
}

func CreateConnection(t testing.TB, s store.Store, kind, name, data string) int64 {
	t.Helper()
	ss := pgPool(t, s)
	var id int64
	err := ss.Pool().QueryRow(context.Background(), `
		WITH c AS (
			INSERT INTO connections (kind, slug, name, description, data)
			VALUES ($1, $2, $3, '', $4::jsonb) RETURNING id
		), limits AS (
			INSERT INTO guardrails (connection_id, timeout_ms) SELECT id, $5 FROM c
		)
		SELECT id FROM c`,
		kind, name, name, data, store.DefaultQueryTimeoutMS).Scan(&id)
	if err != nil {
		t.Fatalf("testutil: CreateConnection: %v", err)
	}
	t.Cleanup(func() {
		_, _ = ss.Pool().Exec(context.Background(), `DELETE FROM connections WHERE id = $1`, id)
	})
	return id
}

func ConnectionSlug(t testing.TB, s store.Store, id int64) string {
	t.Helper()
	var slug string
	err := pgPool(t, s).Pool().QueryRow(context.Background(),
		`SELECT slug FROM connections WHERE id = $1`, id).Scan(&slug)
	if err != nil {
		t.Fatalf("testutil: ConnectionSlug: %v", err)
	}
	return slug
}

func GrantConnectionRoleToUserFixture(t testing.TB, s store.Store, connectionID, userID int64, role string) {
	t.Helper()
	ss := pgPool(t, s)
	var id int64
	err := ss.Pool().QueryRow(context.Background(),
		`INSERT INTO connection_role_bindings (user_id, connection_id, role) VALUES ($1, $2, $3) RETURNING id`,
		userID, connectionID, role).Scan(&id)
	if err != nil {
		t.Fatalf("testutil: GrantConnectionRoleToUserFixture: %v", err)
	}
	t.Cleanup(func() {
		_, _ = ss.Pool().Exec(context.Background(),
			`DELETE FROM connection_role_bindings WHERE id = $1`, id)
	})
}

func CreateSource(t testing.TB, s store.Store, kind, slug string, connID *int64) int64 {
	t.Helper()
	ss := pgPool(t, s)
	var id int64
	err := ss.Pool().QueryRow(context.Background(), `
		WITH s AS (
			INSERT INTO sources (kind, slug, name, description, time_column, date_column,
				uniq_column, severity_column, columns, default_chosen_columns,
				support_raw_query, context_columns, conn_id, data)
			VALUES ($1, $2, $3, '', 't', '', '', '', '{}'::jsonb,
				'[]'::jsonb, FALSE, '{}'::jsonb, $4, '{}'::jsonb)
			RETURNING id
		), limits AS (
			INSERT INTO guardrails (source_id, max_concurrent_per_user, timeout_ms, max_streams_per_user, max_stream_targets)
			SELECT id, $5, $6, $7, $8 FROM s
		)
		SELECT id FROM s`,
		kind, slug, slug, connID, store.DefaultSourceMaxConcurrentPerUser, store.DefaultQueryTimeoutMS,
		store.DefaultSourceMaxStreamsPerUser, store.DefaultSourceMaxStreamTargets).Scan(&id)
	if err != nil {
		t.Fatalf("testutil: CreateSource: %v", err)
	}
	t.Cleanup(func() {
		_, _ = ss.Pool().Exec(context.Background(), `DELETE FROM sources WHERE id = $1`, id)
	})
	return id
}

func SetSourceConfig(t testing.TB, s store.Store, slug, timeColumn, columnsJSON, dataJSON string) {
	t.Helper()
	ss := pgPool(t, s)
	_, err := ss.Pool().Exec(context.Background(), `
		UPDATE sources SET time_column = $1, columns = $2::jsonb, data = $3::jsonb
		WHERE slug = $4
	`, timeColumn, columnsJSON, dataJSON, slug)
	if err != nil {
		t.Fatalf("testutil: SetSourceConfig: %v", err)
	}
}

func SetSourceDefaultColumns(t testing.TB, s store.Store, slug, columnsJSON string) {
	t.Helper()
	ss := pgPool(t, s)
	_, err := ss.Pool().Exec(context.Background(),
		`UPDATE sources SET default_chosen_columns = $1::jsonb WHERE slug = $2`, columnsJSON, slug)
	if err != nil {
		t.Fatalf("testutil: SetSourceDefaultColumns: %v", err)
	}
}

func SetSourceData(t testing.TB, s store.Store, slug, dataJSON string) {
	t.Helper()
	ss := pgPool(t, s)
	_, err := ss.Pool().Exec(context.Background(),
		`UPDATE sources SET data = $1::jsonb WHERE slug = $2`, dataJSON, slug)
	if err != nil {
		t.Fatalf("testutil: SetSourceData: %v", err)
	}
}

func PatchSavedViewData(t testing.TB, s store.Store, sourceSlug, viewSlug, patchJSON string) {
	t.Helper()
	ss := pgPool(t, s)
	tag, err := ss.Pool().Exec(context.Background(),
		`UPDATE saved_views SET data = data || $1::jsonb
		 WHERE slug = $2 AND source_id = (SELECT id FROM sources WHERE slug = $3)`, patchJSON, viewSlug, sourceSlug)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("testutil: PatchSavedViewData: %v (rows %d)", err, tag.RowsAffected())
	}
}

func GrantSourceRoleToUserFixture(t testing.TB, s store.Store, sourceID, userID int64, role string) {
	t.Helper()
	ss := pgPool(t, s)
	var id int64
	err := ss.Pool().QueryRow(context.Background(),
		`INSERT INTO source_role_bindings (user_id, source_id, role) VALUES ($1, $2, $3) RETURNING id`,
		userID, sourceID, role).Scan(&id)
	if err != nil {
		t.Fatalf("testutil: GrantSourceRoleToUserFixture: %v", err)
	}
	t.Cleanup(func() {
		_, _ = ss.Pool().Exec(context.Background(),
			`DELETE FROM source_role_bindings WHERE id = $1`, id)
	})
}

func AddGlobalRoleBinding(t testing.TB, s store.Store, groupID int64, role string) {
	t.Helper()
	ss := pgPool(t, s)
	var id int64
	err := ss.Pool().QueryRow(context.Background(),
		`INSERT INTO global_role_bindings (group_id, role) VALUES ($1, $2) RETURNING id`,
		groupID, role).Scan(&id)
	if err != nil {
		t.Fatalf("testutil: AddGlobalRoleBinding: %v", err)
	}
	t.Cleanup(func() {
		_, _ = ss.Pool().Exec(context.Background(),
			`DELETE FROM global_role_bindings WHERE id = $1`, id)
	})
}

func IssueSession(t testing.TB, s store.Store, userID int64) store.Session {
	t.Helper()
	sess, err := auth.CreateSession(context.Background(), s, userID)
	if err != nil {
		t.Fatalf("testutil: CreateSession: %v", err)
	}
	t.Cleanup(func() {
		_ = s.DeleteSession(context.Background(), common.HashSecret(sess.ID))
	})
	return sess
}

func AuditRecorder() *audit.Recorder {
	return audit.NewRecorder(audit.Privacy{ClientIP: config.ClientIPFull, UserAgent: true}, false, nil)
}
