package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func savedViewParams(sourceID, userID int64, name, scope string) store.CreateSavedViewParams {
	return store.CreateSavedViewParams{
		Slug:        name,
		Name:        name,
		SourceID:    sourceID,
		UserID:      &userID,
		Scope:       scope,
		Data:        json.RawMessage(`{"query":"x"}`),
		UpdatedByID: &userID,
	}
}

// The allowance used to be counted per source and only over personal views, so
// `max_saved_views_per_user: N` really meant N per source per user, and a
// source-scoped view cost nothing at all. It is a guard for a public
// installation, so what it has to bound is everything one account has stored.
func TestSavedViewsLimit_CountsEverythingTheUserHasSaved(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	conn := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueGroupName(t), validClickhouseData)
	srcA := testutil.CreateSource(t, s, "clickhouse", testutil.UniqueUsername(t)+"-a", &conn)
	srcB := testutil.CreateSource(t, s, "clickhouse", testutil.UniqueUsername(t)+"-b", &conn)

	_, err := s.CreateSavedViewWithinLimit(ctx, savedViewParams(srcA, user.ID, "one", "personal"), 3)
	require.NoError(t, err)
	_, err = s.CreateSavedViewWithinLimit(ctx, savedViewParams(srcA, user.ID, "two", "source"), 3)
	require.NoError(t, err, "a source-scoped view is still something this user stored")

	_, err = s.CreateSavedViewWithinLimit(ctx, savedViewParams(srcB, user.ID, "three", "personal"), 3)
	require.NoError(t, err, "the third is still within the allowance")

	_, err = s.CreateSavedViewWithinLimit(ctx, savedViewParams(srcB, user.ID, "four", "personal"), 3)
	require.ErrorIs(t, err, store.ErrSavedViewLimitReached,
		"a fourth view must be refused wherever it is created")

	n, err := s.CountSavedViewsByUser(ctx, user.ID)
	require.NoError(t, err)
	assert.Equal(t, 3, n, "the refused create must leave nothing behind")

	other := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	_, err = s.CreateSavedViewWithinLimit(ctx, savedViewParams(srcA, other.ID, "theirs", "personal"), 3)
	require.NoError(t, err, "the allowance is per user, so another account is unaffected")
}

// Counting and inserting used to be two statements with nothing between them,
// so views saved at the same moment all passed the same check.
func TestSavedViewsLimit_HoldsAgainstConcurrentCreates(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	conn := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueGroupName(t), validClickhouseData)
	src := testutil.CreateSource(t, s, "clickhouse", testutil.UniqueUsername(t)+"-c", &conn)

	const limit = 3
	var created, refused atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := s.CreateSavedViewWithinLimit(ctx,
				savedViewParams(src, user.ID, fmt.Sprintf("view-%d", i), "personal"), limit)
			switch {
			case err == nil:
				created.Add(1)
			case assert.ErrorIs(t, err, store.ErrSavedViewLimitReached):
				refused.Add(1)
			}
		}(i)
	}
	wg.Wait()

	assert.Equal(t, int64(limit), created.Load(), "the allowance must hold however many arrive at once")
	assert.Equal(t, int64(12-limit), refused.Load())

	n, err := s.CountSavedViewsByUser(ctx, user.ID)
	require.NoError(t, err)
	assert.Equal(t, limit, n)
}

// Zero means no limit, which is the default an installation runs with.
func TestSavedViewsLimit_ZeroMeansUnlimited(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	conn := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueGroupName(t), validClickhouseData)
	src := testutil.CreateSource(t, s, "clickhouse", testutil.UniqueUsername(t)+"-d", &conn)

	for i := 0; i < 5; i++ {
		_, err := s.CreateSavedViewWithinLimit(ctx,
			savedViewParams(src, user.ID, fmt.Sprintf("unbounded-%d", i), "personal"), 0)
		require.NoError(t, err)
	}
}

// Listing used to fetch every view of the source and drop the invisible ones
// afterwards, so one person's private views -- in full, data and all -- were
// loaded by another person's request. The end-to-end guarantee that they are
// not *returned* is pinned elsewhere; this pins that they are not fetched.
func TestSavedViews_ListOnlyReadsWhatTheCallerMaySee(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	alice := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	conn := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueGroupName(t), validClickhouseData)
	src := testutil.CreateSource(t, s, "clickhouse", testutil.UniqueUsername(t)+"-list", &conn)

	mine, err := s.CreateSavedView(ctx, savedViewParams(src, alice.ID, "alice-private", "personal"))
	require.NoError(t, err)
	ofTheSource, err := s.CreateSavedView(ctx, savedViewParams(src, bob.ID, "bob-source-scoped", "source"))
	require.NoError(t, err)

	bobShared := savedViewParams(src, bob.ID, "bob-shared", "personal")
	bobShared.Shared = true
	shared, err := s.CreateSavedView(ctx, bobShared)
	require.NoError(t, err)

	hidden, err := s.CreateSavedView(ctx, savedViewParams(src, bob.ID, "bob-private", "personal"))
	require.NoError(t, err)

	rows, total, err := s.ListVisibleSavedViewsPage(ctx, store.SavedViewListParams{
		SourceID: src, UserID: alice.ID, Window: store.Window{Limit: 200},
	})
	require.NoError(t, err)

	got := make([]int64, 0, len(rows))
	for _, r := range rows {
		got = append(got, r.ID)
	}
	assert.ElementsMatch(t, []int64{mine.ID, ofTheSource.ID, shared.ID}, got,
		"own, source-scoped and shared views are the ones the caller may see")
	assert.Equal(t, 3, total, "the count covers only what the caller may see")
	assert.Equal(t, []int64{mine.ID, ofTheSource.ID, shared.ID}, got,
		"own views first, then the source's, then other people's shared ones")
	assert.NotContains(t, got, hidden.ID,
		"another user's unshared private view must not even be read")

}

func TestSavedViews_SlugIsUniquePerSource(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	alice := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	conn := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueGroupName(t), validClickhouseData)
	src := testutil.CreateSource(t, s, "clickhouse", testutil.UniqueUsername(t)+"-a", &conn)
	other := testutil.CreateSource(t, s, "clickhouse", testutil.UniqueUsername(t)+"-b", &conn)

	_, err := s.CreateSavedView(ctx, savedViewParams(src, alice.ID, "errors", "personal"))
	require.NoError(t, err)

	_, err = s.CreateSavedView(ctx, savedViewParams(src, bob.ID, "errors", "personal"))
	assert.ErrorIs(t, err, store.ErrSavedViewSlugTaken,
		"two people cannot hold the same slug in one source, or the address would mean two views")

	_, err = s.CreateSavedView(ctx, savedViewParams(other, bob.ID, "errors", "personal"))
	assert.NoError(t, err, "another source has its own slugs")
}

func TestSavedViews_LookupBySlugSeesOnlyWhatTheCallerMay(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	alice := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	conn := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueGroupName(t), validClickhouseData)
	src := testutil.CreateSource(t, s, "clickhouse", testutil.UniqueUsername(t)+"-lookup", &conn)

	mine, err := s.CreateSavedView(ctx, savedViewParams(src, alice.ID, "mine", "personal"))
	require.NoError(t, err)
	_, err = s.CreateSavedView(ctx, savedViewParams(src, bob.ID, "bobs-private", "personal"))
	require.NoError(t, err)
	shared := savedViewParams(src, bob.ID, "bobs-shared", "personal")
	shared.Shared = true
	_, err = s.CreateSavedView(ctx, shared)
	require.NoError(t, err)
	_, err = s.CreateSavedView(ctx, savedViewParams(src, bob.ID, "bobs-source", "source"))
	require.NoError(t, err)

	got, err := s.GetVisibleSavedViewBySlug(ctx, src, alice.ID, "mine")
	require.NoError(t, err)
	assert.Equal(t, mine.ID, got.ID)

	_, err = s.GetVisibleSavedViewBySlug(ctx, src, alice.ID, "bobs-private")
	assert.ErrorIs(t, err, store.ErrNotFound,
		"another user's unshared view answers as if it did not exist")

	for _, slug := range []string{"bobs-shared", "bobs-source"} {
		_, err = s.GetVisibleSavedViewBySlug(ctx, src, alice.ID, slug)
		assert.NoError(t, err, "%s is visible to everyone who can read the source", slug)
	}

	_, err = s.GetVisibleSavedViewBySlug(ctx, src, alice.ID, "no-such-view")
	assert.ErrorIs(t, err, store.ErrNotFound)
}
