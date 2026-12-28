package backup

import (
	"context"
	"database/sql"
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

// TestIntegrationPostgresDumpRestoreRoundTrip requires TEST_DATABASE_URL to a
// disposable database (it creates and drops a dedicated test table).
func TestIntegrationPostgresDumpRestoreRoundTrip(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping PostgreSQL backup integration test")
	}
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
