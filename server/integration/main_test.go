package integration

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

var sharedStore store.Store

func TestMain(m *testing.M) {
	if os.Getenv("TEST_DB_HOST") == "" {
		fmt.Println("integration tests will be skipped — TEST_DB_HOST not set; run `make test-db-up && make test-integration`")
		os.Exit(m.Run())
	}

	if err := testutil.EnsureMigrationsApplied(); err != nil {
		fmt.Fprintf(os.Stderr, "integration: migrations failed: %v\n", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	s, err := pgstore.Open(ctx, testutil.TestDSN())
	cancel()
	if err != nil {
		fmt.Fprintf(os.Stderr, "integration: open store: %v\n", err)
		os.Exit(1)
	}
	sharedStore = s

	code := m.Run()
	sharedStore.Close()
	os.Exit(code)
}

func requireStore(t *testing.T) store.Store {
	t.Helper()
	testutil.SkipIfNoStore(t)
	if sharedStore == nil {
		t.Fatal("integration: shared store not initialized; TestMain didn't run")
	}
	return sharedStore
}
