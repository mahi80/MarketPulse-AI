package backup

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func pgServerMajor(t *testing.T, dsn string) int {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open for server version: %v", err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var version string
	if err := db.QueryRowContext(ctx, `SHOW server_version_num`).Scan(&version); err != nil {
		t.Fatalf("server version: %v", err)
	}
	num, err := strconv.Atoi(version)
	if err != nil || num < 10000 {
		t.Fatalf("unexpected server_version_num %q", version)
	}
	return num / 10000
}

func pgToolMajor(t *testing.T, path string) int {
	t.Helper()
	out, err := exec.Command(path, "--version").Output()
	if err != nil {
		t.Fatalf("%s --version: %v", path, err)
	}
	for _, field := range strings.Fields(string(out)) {
		parts := strings.Split(field, ".")
		if len(parts) < 2 {
			continue
		}
		if n, err := strconv.Atoi(parts[0]); err == nil {
			return n
		}
	}
	t.Fatalf("cannot parse %s version: %q", path, strings.TrimSpace(string(out)))
	return 0
}

func findPGBinary(t *testing.T, dsn, name string) string {
	t.Helper()
	major := pgServerMajor(t, dsn)
	versioned := fmt.Sprintf("/usr/lib/postgresql/%d/bin/%s", major, name)
	if st, err := os.Stat(versioned); err == nil && !st.IsDir() {
		return versioned
	}
	if p, err := exec.LookPath(name); err == nil {
		if got := pgToolMajor(t, p); got != major {
			t.Fatalf("%s on PATH is major %d but PostgreSQL server is major %d; install matching client tools", p, got, major)
		}
		return p
	}
	for _, v := range []int{16, 17, 15} {
		p := fmt.Sprintf("/usr/lib/postgresql/%d/bin/%s", v, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && pgToolMajor(t, p) == major {
			return p
		}
	}
	t.Fatalf("%s not found; PostgreSQL client tools are required for backup integration tests", name)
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
	dumpBin := findPGBinary(t, dsn, "pg_dump")
	restoreBin := findPGBinary(t, dsn, "pg_restore")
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

// TestIntegrationPostgresRestoreFailureIsAtomic proves that a restore error is
// surfaced clearly and does not leave a half-restored database: both a corrupt
// dump and a mid-restore dependency error must preserve the pre-restore state.
func TestIntegrationPostgresRestoreFailureIsAtomic(t *testing.T) {
	dsn := tempIntegrationDSN(t)
	dumpBin := findPGBinary(t, dsn, "pg_dump")
	restoreBin := findPGBinary(t, dsn, "pg_restore")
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
	const table = "mp_backup_restore_failure_test"
	const view = "mp_backup_restore_failure_view"
	_, _ = db.ExecContext(ctx, `DROP VIEW IF EXISTS `+view)
	_, _ = db.ExecContext(ctx, `DROP TABLE IF EXISTS `+table)
	if _, err := db.ExecContext(ctx, `CREATE TABLE `+table+` (id INT PRIMARY KEY, v TEXT NOT NULL)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	defer func() {
		_, _ = db.ExecContext(context.Background(), `DROP VIEW IF EXISTS `+view)
		_, _ = db.ExecContext(context.Background(), `DROP TABLE IF EXISTS `+table)
	}()
	if _, err := db.ExecContext(ctx, `INSERT INTO `+table+` VALUES (1, 'original')`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	dumpPath := filepath.Join(t.TempDir(), "postgres.dump")
	if err := DumpPostgres(ctx, dsn, dumpPath, dumpBin); err != nil {
		t.Fatalf("DumpPostgres: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE `+table+` SET v='changed' WHERE id=1`); err != nil {
		t.Fatalf("update: %v", err)
	}
	// A dependent object created after the dump makes pg_restore's DROP TABLE
	// fail midway. With --single-transaction the entire restore must roll back.
	if _, err := db.ExecContext(ctx, `CREATE VIEW `+view+` AS SELECT v FROM `+table); err != nil {
		t.Fatalf("create view: %v", err)
	}
	err = RestorePostgres(ctx, dsn, dumpPath, restoreBin)
	if err == nil {
		t.Fatal("expected restore to fail while dropping a table with a dependent view")
	}
	if u, perr := url.Parse(dsn); perr == nil && u.User != nil {
		if pw, ok := u.User.Password(); ok && pw != "" && strings.Contains(err.Error(), pw) {
			t.Fatalf("restore error leaked database password: %v", err)
		}
	}
	if strings.Contains(err.Error(), dsn) {
		t.Fatalf("restore error leaked database URL: %v", err)
	}
	var v string
	if err := db.QueryRowContext(ctx, `SELECT v FROM `+table+` WHERE id=1`).Scan(&v); err != nil {
		t.Fatalf("select after failed restore: %v", err)
	}
	if v != "changed" {
		t.Fatalf("row after failed restore = %q, want pre-restore value changed", v)
	}
	var dep int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM `+view).Scan(&dep); err != nil || dep != 1 {
		t.Fatalf("dependent view after failed restore = %d err=%v, want intact with 1 row", dep, err)
	}

	// A corrupt dump file must also fail cleanly without touching existing data.
	corruptPath := filepath.Join(t.TempDir(), "corrupt.dump")
	if err := os.WriteFile(corruptPath, []byte("not a custom-format dump"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RestorePostgres(ctx, dsn, corruptPath, restoreBin); err == nil {
		t.Fatal("expected corrupt dump restore to fail")
	}
	if err := db.QueryRowContext(ctx, `SELECT v FROM `+table+` WHERE id=1`).Scan(&v); err != nil {
		t.Fatalf("select after corrupt restore: %v", err)
	}
	if v != "changed" {
		t.Fatalf("row after corrupt restore = %q, want changed", v)
	}
	got, rerr := os.ReadFile(corruptPath)
	if rerr != nil || string(got) != "not a custom-format dump" {
		t.Fatalf("corrupt dump modified by restore: %q err=%v", got, rerr)
	}
}
