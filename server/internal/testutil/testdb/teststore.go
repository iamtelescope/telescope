package testdb

import (
	"context"
	"testing"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/store"
)

type TestStore interface {
	CreateGroup(name string) int64

	Exec(sqlText string, args ...any)
	InsertReturningID(sqlText string, args ...any) int64
	QueryRowInt64(sqlText string, args ...any) int64
}

func New(t testing.TB, s store.Store) TestStore {
	t.Helper()
	return &testStore{
		t: t,
		d: newDialect(t, s),
	}
}

type testStore struct {
	t testing.TB
	d *dialect
}

func (s *testStore) CreateGroup(name string) int64 {
	s.t.Helper()
	slug := name
	if !common.IsSlug(slug) {
		slug = common.SlugWithSuffix(common.SlugFromName("grp "+name), common.RandomSlugTail(8))
	}
	id := s.insertReturningID(
		`INSERT INTO groups (slug, name) VALUES (?, ?) RETURNING id`, slug, name)
	s.t.Cleanup(func() {
		_ = s.d.exec(context.Background(), `DELETE FROM groups WHERE id = ?`, id)
	})
	return id
}

func (s *testStore) Exec(sqlText string, args ...any) {
	s.t.Helper()
	if err := s.d.exec(context.Background(), sqlText, args...); err != nil {
		s.t.Fatalf("testdb.Exec: %v\nSQL: %s\nargs: %v", err, sqlText, args)
	}
}

func (s *testStore) InsertReturningID(sqlText string, args ...any) int64 {
	s.t.Helper()
	return s.insertReturningID(sqlText, args...)
}

func (s *testStore) QueryRowInt64(sqlText string, args ...any) int64 {
	s.t.Helper()
	var v int64
	if err := s.d.queryRowScan(context.Background(), sqlText, args, &v); err != nil {
		s.t.Fatalf("testdb.QueryRowInt64: %v\nSQL: %s\nargs: %v", err, sqlText, args)
	}
	return v
}

func (s *testStore) insertReturningID(sqlText string, args ...any) int64 {
	s.t.Helper()
	var id int64
	if err := s.d.queryRowScan(context.Background(), sqlText, args, &id); err != nil {
		s.t.Fatalf("testdb.insertReturningID: %v\nSQL: %s\nargs: %v", err, sqlText, args)
	}
	return id
}
