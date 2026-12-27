// Package store holds every SQL statement of the server (hand-written, pgx).
// Q runs on a pool or inside a transaction; Store.Tx and Store.FlowTx open
// transactions. FlowTx also takes the global flow lock so every state-machine
// transition is serialised (the farm is small; correctness beats throughput).
package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Sentinel errors mapped to API codes by the callers.
var (
	ErrNotFound  = errors.New("not found")
	ErrDuplicate = errors.New("already exists")
)

// flowLockKey is the pg_advisory_xact_lock key of the flow lock.
const flowLockKey = 727001

// DBTX is what both *pgxpool.Pool and pgx.Tx provide.
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Store owns the pool.
type Store struct{ pool *pgxpool.Pool }

// New wraps a migrated pool.
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Pool returns the underlying pool (health checks).
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// Q runs statements directly on the pool.
func (s *Store) Q() Q { return Q{db: s.pool} }

// Tx runs fn in a transaction (no global lock).
func (s *Store) Tx(ctx context.Context, fn func(Q) error) error {
	return s.tx(ctx, false, fn)
}

// FlowTx runs fn in a transaction holding the global flow lock.
func (s *Store) FlowTx(ctx context.Context, fn func(Q) error) error {
	return s.tx(ctx, true, fn)
}

func (s *Store) tx(ctx context.Context, lock bool, fn func(Q) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if lock {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(flowLockKey)); err != nil {
			return err
		}
	}
	if err := fn(Q{db: tx}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Q is the query set.
type Q struct{ db DBTX }

// mapErr converts driver errors into the sentinels.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return ErrDuplicate
	}
	return err
}

var colCache sync.Map

// cols returns "a, b, c" from the db tags of T.
func cols[T any]() string {
	t := reflect.TypeFor[T]()
	if v, ok := colCache.Load(t); ok {
		return v.(string)
	}
	var names []string
	for i := 0; i < t.NumField(); i++ {
		if tag := t.Field(i).Tag.Get("db"); tag != "" && tag != "-" {
			names = append(names, tag)
		}
	}
	s := strings.Join(names, ", ")
	colCache.Store(t, s)
	return s
}

func one[T any](ctx context.Context, db DBTX, sql string, args ...any) (T, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		var z T
		return z, mapErr(err)
	}
	v, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[T])
	return v, mapErr(err)
}

func many[T any](ctx context.Context, db DBTX, sql string, args ...any) ([]T, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	v, err := pgx.CollectRows(rows, pgx.RowToStructByName[T])
	if v == nil {
		v = []T{}
	}
	return v, mapErr(err)
}

func scalar[T any](ctx context.Context, db DBTX, sql string, args ...any) (T, error) {
	var v T
	err := db.QueryRow(ctx, sql, args...).Scan(&v)
	return v, mapErr(err)
}

func exec(ctx context.Context, db DBTX, sql string, args ...any) (int64, error) {
	ct, err := db.Exec(ctx, sql, args...)
	return ct.RowsAffected(), mapErr(err)
}

// CreateGitAccount inserts the account and writes its sealed token in one
// transaction. seal receives the new id (the token's AAD depends on it).
func (s *Store) CreateGitAccount(ctx context.Context, a GitAccount, token string, seal func(id int64, token string) []byte, now time.Time) (GitAccount, error) {
	var out GitAccount
	err := s.Tx(ctx, func(q Q) error {
		row, err := q.InsertGitAccount(ctx, a, now)
		if err != nil {
			return err
		}
		enc := seal(row.ID, token)
		if err := q.SetGitAccountToken(ctx, row.ID, enc); err != nil {
			return err
		}
		row.TokenEnc = enc
		out = row
		return nil
	})
	return out, err
}

// DeleteGitAccount removes an account unless an active (not archived) project
// still uses it; then it returns those projects' names and deletes nothing.
// Links held by archived projects are cleared first, so the token never stays
// stored for a project nobody can open.
func (s *Store) DeleteGitAccount(ctx context.Context, id int64) (usedBy []string, err error) {
	err = s.Tx(ctx, func(q Q) error {
		uses, err := q.GitAccountUses(ctx, id)
		if err != nil {
			return err
		}
		for _, u := range uses {
			if !u.Archived {
				usedBy = append(usedBy, u.Name)
			}
		}
		if len(usedBy) > 0 {
			return nil
		}
		if err := q.ClearArchivedGitAccountLinks(ctx, id); err != nil {
			return err
		}
		return q.DeleteGitAccount(ctx, id)
	})
	return usedBy, err
}
