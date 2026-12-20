package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/iamtelescope/telescope/internal/store"
)

const signupAdvisoryLockKey int64 = 0x73_6e_75_70_31_75_73_72

type Store struct {
	pool        *pgxpool.Pool
	q           querier
	afterCommit *[]func()
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
}

type Options struct {
	MaxConns int
}

func Open(ctx context.Context, dsn string) (*Store, error) {
	return OpenWith(ctx, dsn, Options{})
}

func OpenWith(ctx context.Context, dsn string, opts Options) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("postgres: pgxpool.ParseConfig: %w", err)
	}
	if opts.MaxConns > 0 {
		cfg.MaxConns = int32(opts.MaxConns)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("postgres: pgxpool.New: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres: pool.Ping: %w", err)
	}
	return &Store{pool: pool, q: pool}, nil
}

func (s *Store) Ping(ctx context.Context) error {
	if s.pool == nil {
		return errors.New("postgres: Ping on a tx-bound Store is unsupported")
	}
	return s.pool.Ping(ctx)
}

func (s *Store) Pool() *pgxpool.Pool { return s.pool }

func (s *Store) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

func (s *Store) WithTx(ctx context.Context, fn func(tx store.Store) error) error {
	if s.pool == nil {
		return fn(s)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: begin: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	hooks := []func(){}
	inner := &Store{pool: nil, q: tx, afterCommit: &hooks}
	if err := fn(inner); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit: %w", err)
	}
	for _, hook := range hooks {
		hook()
	}
	return nil
}

func (s *Store) KeepIf(ctx context.Context, fn func(tx store.Store) (bool, error)) error {
	tx, ok := s.q.(pgx.Tx)
	if !ok {
		return errors.New("postgres: KeepIf outside a transaction")
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: savepoint: %w", err)
	}
	defer func() { _ = sp.Rollback(ctx) }()
	hooks := []func(){}
	keep, err := fn(&Store{q: sp, afterCommit: &hooks})
	if err != nil || !keep {
		return err
	}
	if err := sp.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: release savepoint: %w", err)
	}
	for _, hook := range hooks {
		s.AfterCommit(hook)
	}
	return nil
}

func (s *Store) AfterCommit(fn func()) {
	if s.afterCommit == nil {
		fn()
		return
	}
	*s.afterCommit = append(*s.afterCommit, fn)
}

func (s *Store) CreateFirstUser(ctx context.Context, in store.CreateUserParams) (store.User, error) {
	var user store.User
	err := s.WithTx(ctx, func(tx store.Store) error {
		ps := tx.(*Store)
		if _, err := ps.q.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", signupAdvisoryLockKey); err != nil {
			return fmt.Errorf("postgres: signup advisory lock: %w", err)
		}

		n, err := tx.CountUsers(ctx)
		if err != nil {
			return err
		}
		if n > 0 {
			return store.ErrFirstUserExists
		}
		u, err := tx.CreateUser(ctx, in)
		if err != nil {
			return err
		}
		user = u
		return nil
	})
	if err != nil {
		return store.User{}, err
	}
	return user, nil
}
