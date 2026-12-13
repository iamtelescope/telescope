package testutil

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
)

const (
	defaultHost = "127.0.0.1"
	defaultPort = "54329"
	defaultUser = "telescope_test"
	defaultPass = "test"
	defaultName = "telescope_test"

	dbReadyTimeout = 10 * time.Second
)

var (
	migrationsOnce sync.Once
	migrationsErr  error

	dbNameOnce sync.Once
	dbName     string
)

func SkipIfNoStore(t testing.TB) {
	t.Helper()
	if os.Getenv("TEST_DB_HOST") == "" {
		t.Skip("TEST_DB_HOST not set — skipping integration test. Run `make test-db-up && make test-integration`.")
	}
}

func SkipIfNoDB(t testing.TB) { SkipIfNoStore(t) }

func OpenTestStore(t testing.TB) store.Store {
	t.Helper()
	return openTestStore(t, testDSN())
}

func OpenTestStoreWithPool(t testing.TB, maxConns int) store.Store {
	t.Helper()
	return openTestStore(t, testDSN()+"&pool_max_conns="+strconv.Itoa(maxConns))
}

func openTestStore(t testing.TB, dsn string) store.Store {
	t.Helper()
	SkipIfNoStore(t)

	if err := guardAgainstDevDB(); err != nil {
		t.Fatalf("testutil: %v", err)
	}

	migrationsOnce.Do(func() {
		migrationsErr = applyMigrationsOnce(testDSN())
	})
	if migrationsErr != nil {
		t.Fatalf("testutil: migrations: %v", migrationsErr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), dbReadyTimeout)
	defer cancel()
	s, err := pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("testutil: open postgres store: %v", err)
	}
	t.Cleanup(s.Close)
	return s
}

func testDSN() string {
	return dsnFor(testDBName())
}

func dsnFor(name string) string {
	host := envOr("TEST_DB_HOST", defaultHost)
	port := envOr("TEST_DB_PORT", defaultPort)
	user := envOr("TEST_DB_USER", defaultUser)
	pass := envOr("TEST_DB_PASSWORD", defaultPass)
	return fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable", user, pass, host, port, name)
}

// Each package's test binary gets a database of its own. Sharing one made
// every test that asserts on a whole table depend on what another package's
// binary was doing at that moment -- `go test ./...` runs them at the same
// time, against the same rows -- and the failures that produced landed on
// whichever test happened to look while the other was mid-flight.
//
// TEST_DB_SHARED puts everything back in one database for a run that wants to
// inspect the result afterwards.
func testDBName() string {
	base := envOr("TEST_DB_NAME", defaultName)
	if os.Getenv("TEST_DB_SHARED") != "" {
		return base
	}
	dbNameOnce.Do(func() {
		dbName = base + "_" + binaryTag()
	})
	return dbName
}

// `go test` runs each binary in its own package directory, which is the only
// stable name for "which package is running" available from inside one. The
// hash keeps two packages with the same last path element apart.
func binaryTag() string {
	wd, err := os.Getwd()
	if err != nil {
		return "shared"
	}
	sum := sha256.Sum256([]byte(wd))
	return sanitizeDBName(filepath.Base(wd)) + "_" + hex.EncodeToString(sum[:3])
}

func sanitizeDBName(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			out = append(out, r)
			continue
		}
		out = append(out, '_')
	}
	if len(out) > 20 {
		out = out[:20]
	}
	return string(out)
}

func ensureDatabase(name string) error {
	base := envOr("TEST_DB_NAME", defaultName)
	if name == base {
		return nil
	}

	admin, err := sql.Open("pgx", dsnFor(base))
	if err != nil {
		return fmt.Errorf("sql.Open(%s): %w", base, err)
	}
	defer admin.Close()

	ctx, cancel := context.WithTimeout(context.Background(), dbReadyTimeout)
	defer cancel()

	deadline := time.Now().Add(dbReadyTimeout)
	for {
		if err := admin.PingContext(ctx); err == nil {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("ping %s: timeout after %s", base, dbReadyTimeout)
		}
		time.Sleep(200 * time.Millisecond)
	}

	var exists bool
	if err := admin.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&exists); err != nil {
		return fmt.Errorf("look up database %s: %w", name, err)
	}
	if exists {
		return nil
	}

	// The name is built from [a-z0-9_] only, so it cannot carry an identifier
	// out of its quotes.
	if _, err := admin.ExecContext(ctx, `CREATE DATABASE "`+name+`"`); err != nil {
		// Another package's binary got there first, which is the expected
		// outcome of a parallel run, not a failure.
		if strings.Contains(err.Error(), "already exists") {
			return nil
		}
		return fmt.Errorf("create database %s: %w", name, err)
	}
	return nil
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func guardAgainstDevDB() error {
	port := envOr("TEST_DB_PORT", defaultPort)
	if port == "5432" && os.Getenv("TEST_ALLOW_DEFAULT_PORT") == "" {
		return errors.New("TEST_DB_PORT=5432 looks like the dev DB; refusing. Set TEST_ALLOW_DEFAULT_PORT=1 to override.")
	}
	name := envOr("TEST_DB_NAME", defaultName)
	if (name == "telescope_dev" || name == "telescope") && os.Getenv("TEST_ALLOW_DEFAULT_NAME") == "" {
		return errors.New("TEST_DB_NAME looks like a dev DB; refusing. Set TEST_ALLOW_DEFAULT_NAME=1 to override.")
	}
	return nil
}

func EnsureMigrationsApplied() error {
	if err := guardAgainstDevDB(); err != nil {
		return err
	}
	return applyMigrationsOnce(testDSN())
}

func TestDSN() string {
	return testDSN()
}

func applyMigrationsOnce(dsn string) error {
	if err := ensureDatabase(testDBName()); err != nil {
		return err
	}

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return fmt.Errorf("sql.Open: %w", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), dbReadyTimeout)
	defer cancel()

	deadline := time.Now().Add(dbReadyTimeout)
	for {
		if err := db.PingContext(ctx); err == nil {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("ping: timeout after %s", dbReadyTimeout)
		}
		time.Sleep(200 * time.Millisecond)
	}

	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("goose.SetDialect(postgres): %w", err)
	}
	if err := goose.UpContext(ctx, db, MigrationsDir()); err != nil {
		return fmt.Errorf("goose.Up: %w", err)
	}
	return nil
}

func MigrationsDir() string {
	_, thisFile, _, _ := runtime.Caller(0)

	return filepath.Join(filepath.Dir(thisFile), "..", "..", "migrations", "postgres")
}

func TruncateAll(t testing.TB, s store.Store) {
	t.Helper()

	pgs, ok := s.(*pgstore.Store)
	if !ok {
		t.Fatalf("testutil: TruncateAll: store is %T, want *pgstore.Store", s)
	}
	tables := []string{
		"audit_events",
		"audit_deletions",
		"guardrail_leases",
		"guardrail_rate_state",
		"system_rate_state",
		"sessions",
		"api_tokens",
		"global_role_bindings",
		"connection_role_bindings",
		"source_role_bindings",
		"saved_views",
		"sources",
		"connections",
		"user_groups",
		"groups",
		"users",
	}
	stmt := "TRUNCATE TABLE " + joinComma(tables) + " RESTART IDENTITY CASCADE"
	if _, err := pgs.Pool().Exec(context.Background(), stmt); err != nil {
		t.Fatalf("testutil: TruncateAll (pg): %v", err)
	}
	for _, reset := range []string{
		`UPDATE system_guardrails SET api_rate_requests = NULL, api_rate_period_ms = NULL, mcp_rate_requests = NULL, mcp_rate_period_ms = NULL`,
		`UPDATE system_settings SET mcp_access = 'everyone'`,
	} {
		if _, err := pgs.Pool().Exec(context.Background(), reset); err != nil {
			t.Fatalf("testutil: TruncateAll (pg): %v", err)
		}
	}
}

func joinComma(xs []string) string {
	out := ""
	for i, x := range xs {
		if i > 0 {
			out += ", "
		}
		out += x
	}
	return out
}

func Itoa(i int) string { return strconv.Itoa(i) }
