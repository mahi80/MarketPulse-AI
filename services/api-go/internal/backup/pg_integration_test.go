package backup

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func findPGBinary(t *testing.T, name string) string {
	t.Helper()
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, p := range []string{
		"/usr/lib/postgresql/16/bin/" + name,
		"/usr/lib/postgresql/15/bin/" + name,
		"/usr/lib/postgresql/17/bin/" + name,
	} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	t.Skipf("%s not found; skipping PostgreSQL backup integration test", name)
	return ""
}

// tempIntegrationDSN creates a fresh database for the backup round trip so the
// dump/restore never touches tables created by concurrent integration tests.
func tempIntegrationDSN(t *testing.T) string {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping PostgreSQL backup integration test")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatalf("TEST_DATABASE_URL must be a postgres:// URL: %v", err)
	}
	admin, err := sql.Open("pgx", raw)
	if err != nil {
		t.Fatalf("open admin: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := admin.PingContext(ctx); err != nil {
		_ = admin.Close()
		t.Fatalf("ping admin: %v", err)
	}
	name := fmt.Sprintf("mp_backup_it_%d_%d", os.Getpid(), time.Now().UnixNano())
	if _, err := admin.ExecContext(ctx, `CREATE DATABASE `+name); err != nil {
		_ = admin.Close()
		t.Fatalf("create temp database: %v", err)
	}
	t.Cleanup(func() {
		dropCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = admin.ExecContext(dropCtx,
			`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()`, name)
		_, _ = admin.ExecContext(dropCtx, `DROP DATABASE IF EXISTS `+name)
		_ = admin.Close()
	})
	u.Path = "/" + name
	return u.String()
}

// TestIntegrationPostgresDumpRestoreRoundTrip requires TEST_DATABASE_URL to a
// disposable database (it creates and drops a dedicated test table).
func TestIntegrationPostgresDumpRestoreRoundTrip(t *testing.T) {
	dsn := tempIntegrationDSN(t)
	dumpBin := findPGBinary(t, "pg_dump")
	restoreBin := findPGBinary(t, "pg_restore")
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}
	const table = "mp_backup_roundtrip_test"
	if _, err := db.ExecContext(ctx, `DROP TABLE IF EXISTS `+table); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE `+table+` (id INT PRIMARY KEY, v TEXT NOT NULL)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	defer func() { _, _ = db.ExecContext(context.Background(), `DROP TABLE IF EXISTS `+table) }()
	if _, err := db.ExecContext(ctx, `INSERT INTO `+table+` VALUES (1, 'original')`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	dumpPath := filepath.Join(t.TempDir(), "postgres.dump")
	if err := DumpPostgres(ctx, dsn, dumpPath, dumpBin); err != nil {
		t.Fatalf("DumpPostgres: %v", err)
	}
	if fi, err := os.Stat(dumpPath); err != nil || fi.Size() == 0 || fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("dump file metadata invalid: %v err=%v", fi, err)
	}

	// Mutate the database after the dump to prove restore returns to the
	// coordinated recovery point.
	if _, err := db.ExecContext(ctx, `UPDATE `+table+` SET v='changed' WHERE id=1`); err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO `+table+` VALUES (2, 'after-dump')`); err != nil {
		t.Fatalf("insert after dump: %v", err)
	}
	if err := RestorePostgres(ctx, dsn, dumpPath, restoreBin); err != nil {
		t.Fatalf("RestorePostgres: %v", err)
	}
	var v string
	if err := db.QueryRowContext(ctx, `SELECT v FROM `+table+` WHERE id=1`).Scan(&v); err != nil {
		t.Fatalf("select restored: %v", err)
	}
	if v != "original" {
		t.Fatalf("restored value = %q, want original", v)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&count); err != nil {
		t.Fatalf("count restored: %v", err)
	}
	if count != 1 {
		t.Fatalf("restored row count = %d, want 1", count)
	}
}
