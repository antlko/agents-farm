// Package dbtest gives tests a private, migrated Postgres database.
//
// Set TEST_DATABASE_URL to a superuser-ish DSN (for example the one `make
// test-db` prints). Each call creates a fresh database, migrates it and drops
// it on cleanup. Without the variable the test is skipped.
package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"
	"time"

	"agent-farm/internal/db"

	"github.com/jackc/pgx/v5/pgxpool"
)

// New returns a pool on a fresh migrated database and its DSN.
func New(t testing.TB) (*pgxpool.Pool, string) {
	t.Helper()
	return create(t, true)
}

// Empty is like New but applies no migrations.
func Empty(t testing.TB) (*pgxpool.Pool, string) {
	t.Helper()
	return create(t, false)
}

func create(t testing.TB, migrate bool) (*pgxpool.Pool, string) {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("TEST_DATABASE_URL is not set; run `make test-db`")
	}
	ctx := context.Background()
	admin, err := db.Open(ctx, base, 10*time.Second)
	if err != nil {
		t.Fatalf("connect to TEST_DATABASE_URL: %v", err)
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "farm_test_" + hex.EncodeToString(b)
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		admin.Close()
		t.Fatalf("create database: %v", err)
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	dsn := u.String()
	pool, err := db.Open(ctx, dsn, 10*time.Second)
	if err != nil {
		t.Fatalf("connect to test database: %v", err)
	}
	if migrate {
		if err := db.Migrate(ctx, pool); err != nil {
			t.Fatalf("migrate: %v", err)
		}
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(context.Background(), `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`)
		admin.Close()
	})
	return pool, dsn
}
