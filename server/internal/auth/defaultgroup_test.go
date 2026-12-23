package auth_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/store"
)

type groupStoreStub struct {
	store.Store
	existing  map[string]bool
	ensured   []string
	ensureErr error

	joinedGroup int64
	joinedUser  int64
	joinCalls   int
	joinErr     error
	audited     []string
}

func newGroupStoreStub() *groupStoreStub {
	return &groupStoreStub{existing: map[string]bool{}}
}

func (s *groupStoreStub) WithTx(_ context.Context, fn func(tx store.Store) error) error {
	return fn(s)
}

func (s *groupStoreStub) GroupSlugExists(_ context.Context, slug string) (bool, error) {
	return s.existing[slug], nil
}

func (s *groupStoreStub) EnsureGroup(_ context.Context, slug string) (bool, error) {
	if s.ensureErr != nil {
		return false, s.ensureErr
	}
	s.ensured = append(s.ensured, slug)
	created := !s.existing[slug]
	s.existing[slug] = true
	return created, nil
}

func (s *groupStoreStub) GetGroupBySlug(_ context.Context, slug string) (store.Group, error) {
	return store.Group{ID: 42, Slug: slug, Name: slug}, nil
}

func (s *groupStoreStub) LockServiceAccountGraph(context.Context) error { return nil }

func (s *groupStoreStub) ListGroupsOf(context.Context, int64) ([]store.Group, error) { return nil, nil }

func (s *groupStoreStub) AddUsersToGroup(_ context.Context, groupID int64, userIDs []int64) error {
	s.joinCalls++
	if s.joinErr != nil {
		return s.joinErr
	}
	s.joinedGroup, s.joinedUser = groupID, userIDs[0]
	return nil
}

func (s *groupStoreStub) InsertAuditEvent(_ context.Context, e store.AuditEvent) (store.AuditEvent, error) {
	s.audited = append(s.audited, e.Action)
	return e, nil
}

func (s *groupStoreStub) AfterCommit(fn func()) { fn() }

var rec = audit.NewRecorder(audit.Privacy{}, false, nil)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestEnsureDefaultGroups_CreatesEveryConfiguredGroup(t *testing.T) {
	s := newGroupStoreStub()
	s.existing["viewers"] = true

	require.NoError(t, auth.EnsureDefaultGroups(context.Background(), s, rec, testLogger(),
		map[string]string{"github": "developers", "oidc:kc": "viewers"}))

	assert.ElementsMatch(t, []string{"developers", "viewers"}, s.ensured)
	assert.Equal(t, []string{"group.create"}, s.audited, "only the group that was missing is recorded")
}

func TestEnsureDefaultGroups_SkipsUnsetProviders(t *testing.T) {
	s := newGroupStoreStub()

	require.NoError(t, auth.EnsureDefaultGroups(context.Background(), s, rec, testLogger(),
		map[string]string{"github": "", "oidc:kc": ""}))

	assert.Empty(t, s.ensured)
}

func TestEnsureDefaultGroups_FailureNamesProviderAndGroup(t *testing.T) {
	s := newGroupStoreStub()
	s.ensureErr = errors.New("boom")

	err := auth.EnsureDefaultGroups(context.Background(), s, rec, testLogger(), map[string]string{"oidc:kc": "viewers"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "oidc:kc")
	assert.Contains(t, err.Error(), "viewers")
}

func TestJoinDefaultGroup_NoGroupConfiguredIsNoop(t *testing.T) {
	s := newGroupStoreStub()

	require.NoError(t, auth.JoinDefaultGroup(context.Background(), rec, s, "", store.User{ID: 1}, "github"))

	assert.Zero(t, s.joinCalls)
}

func TestJoinDefaultGroup_AddsTheUserBySlug(t *testing.T) {
	s := newGroupStoreStub()

	s.existing["developers"] = true
	require.NoError(t, auth.JoinDefaultGroup(context.Background(), rec, s, "developers", store.User{ID: 7}, "github"))

	assert.Equal(t, int64(42), s.joinedGroup)
	assert.Equal(t, int64(7), s.joinedUser)
	assert.Equal(t, []string{"group.member.add"}, s.audited)
}

func TestJoinDefaultGroup_PropagatesStoreError(t *testing.T) {
	s := newGroupStoreStub()
	s.joinErr = errors.New("boom")

	require.Error(t, auth.JoinDefaultGroup(context.Background(), rec, s, "developers", store.User{ID: 7}, "github"))
}
