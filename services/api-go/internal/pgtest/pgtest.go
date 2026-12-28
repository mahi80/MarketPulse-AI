// Package pgtest opens isolated PostgreSQL connections for integration tests.
//
// `go test ./...` runs packages in parallel. Integration tests in different
// packages share the database named by TEST_DATABASE_URL and reset the same
// tables, so without isolation one package can drop another's tables mid-test.
// Open gives each caller a fresh schema of its own and pins every pooled
// connection to it through search_path, so unqualified table names resolve
// only inside that schema.
package pgtest

import (
	"context"
	"database/sql"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// EnvVar names the environment variable holding the test database URL.
const EnvVar = "TEST_DATABASE_URL"

var schemaRe = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// Open returns a *sql.DB whose connections use a freshly created schema. It
// skips the test when TEST_DATABASE_URL is unset. Any previous schema of the
// same name is dropped first, and the schema is dropped again when the test
// ends. Use one schema name per test package.
func Open(t testing.TB, schema string) *sql.DB {
	t.Helper()
	dsn := os.Getenv(EnvVar)
	if dsn == "" {
		t.Skip(EnvVar + " not set; skipping PostgreSQL integration test")
	}
	if !schemaRe.MatchString(schema) {
		t.Fatalf("pgtest: invalid schema name %q", schema)
	}
	quoted := pgx.Identifier{schema}.Sanitize()

	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("pgtest: sql.Open: %v", err)
	}
	defer admin.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := admin.PingContext(ctx); err != nil {
		t.Fatalf("pgtest: database unreachable: %v", err)
	}
	if _, err := admin.ExecContext(ctx, `DROP SCHEMA IF EXISTS `+quoted+` CASCADE`); err != nil {
		t.Fatalf("pgtest: drop schema %s: %v", schema, err)
	}
	if _, err := admin.ExecContext(ctx, `CREATE SCHEMA `+quoted); err != nil {
		t.Fatalf("pgtest: create schema %s: %v", schema, err)
	}

	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("pgtest: parse %s: %v", EnvVar, err)
	}
	cfg.RuntimeParams["search_path"] = schema
	db := stdlib.OpenDB(*cfg)
	t.Cleanup(func() {
		_ = db.Close()
		cleanupDB, err := sql.Open("pgx", dsn)
		if err != nil {
			return
		}
		defer cleanupDB.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = cleanupDB.ExecContext(ctx, `DROP SCHEMA IF EXISTS `+quoted+` CASCADE`)
	})
	return db
}
