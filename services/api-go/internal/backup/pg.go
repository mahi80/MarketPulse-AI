package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// PGConn is a parsed PostgreSQL connection URL with the password isolated so
// it can be passed to libpq tools via PGPASSWORD instead of command arguments.
type PGConn struct {
	Host     string
	Port     string
	User     string
	Password string
	Database string
	SSLMode  string
}

// ParseDatabaseURL parses postgres:// or postgresql:// URLs. Errors never echo
// the URL because it may contain credentials.
func ParseDatabaseURL(raw string) (PGConn, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return PGConn{}, errors.New("backup: database URL is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return PGConn{}, errors.New("backup: database URL is malformed")
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return PGConn{}, errors.New("backup: database URL must use postgres:// or postgresql://")
	}
	var c PGConn
	if u.User != nil {
		c.User = u.User.Username()
		c.Password, _ = u.User.Password()
	}
	c.Host = u.Hostname()
	c.Port = u.Port()
	c.Database = strings.TrimPrefix(u.Path, "/")
	if c.Database == "" {
		if d := u.Query().Get("dbname"); d != "" {
			c.Database = d
		}
	}
	c.SSLMode = u.Query().Get("sslmode")
	if c.Database == "" {
		return PGConn{}, errors.New("backup: database URL must include a database name")
	}
	return c, nil
}

func (c PGConn) env(base []string) []string {
	drop := map[string]bool{
		"PGHOST": true, "PGPORT": true, "PGUSER": true, "PGPASSWORD": true,
		"PGDATABASE": true, "PGSSLMODE": true,
	}
	out := make([]string, 0, len(base)+6)
	for _, kv := range base {
		k := strings.ToUpper(strings.SplitN(kv, "=", 2)[0])
		if !drop[k] {
			out = append(out, kv)
		}
	}
	add := func(k, v string) {
		if v != "" {
			out = append(out, k+"="+v)
		}
	}
	add("PGHOST", c.Host)
	add("PGPORT", c.Port)
	add("PGUSER", c.User)
	add("PGPASSWORD", c.Password)
	add("PGDATABASE", c.Database)
	add("PGSSLMODE", c.SSLMode)
	return out
}

func redactOutput(s string, rawURL, password string) string {
	if len(s) > 4096 {
		s = s[:4096]
	}
	if rawURL != "" {
		s = strings.ReplaceAll(s, rawURL, "<redacted-database-url>")
	}
	if password != "" {
		s = strings.ReplaceAll(s, password, "<redacted>")
		s = strings.ReplaceAll(s, url.QueryEscape(password), "<redacted>")
	}
	return strings.TrimSpace(s)
}

func runPG(ctx context.Context, bin string, args []string, c PGConn, rawURL string) error {
	if bin == "" {
		return errors.New("backup: postgres tool binary is required")
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = c.env(os.Environ())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = &stderr
	if err := cmd.Run(); err != nil {
		msg := redactOutput(stderr.String(), rawURL, c.Password)
		if msg != "" {
			return fmt.Errorf("backup: %s failed: %v: %s", filepath.Base(bin), err, msg)
		}
		return fmt.Errorf("backup: %s failed: %v", filepath.Base(bin), err)
	}
	return nil
}

// DumpPostgres captures a custom-format pg_dump of databaseURL to outPath.
// The dump is written to a temp sibling, fsynced and renamed. Database URLs
// are split into PG* env vars so passwords never appear in argv.
func DumpPostgres(ctx context.Context, databaseURL, outPath, pgDumpBin string) error {
	c, err := ParseDatabaseURL(databaseURL)
	if err != nil {
		return err
	}
	if strings.TrimSpace(outPath) == "" {
		return errors.New("backup: postgres dump output path is required")
	}
	if pgDumpBin == "" {
		pgDumpBin = "pg_dump"
	}
	abs, err := filepath.Abs(outPath)
	if err != nil {
		return fmt.Errorf("backup: postgres dump path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return fmt.Errorf("backup: postgres dump dir: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), "."+filepath.Base(abs)+".*.tmp")
	if err != nil {
		return fmt.Errorf("backup: create postgres dump temp: %w", err)
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	_ = os.Remove(tmpPath)
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpPath)
		}
	}()
	args := []string{"--format=custom", "--no-owner", "--no-privileges", "--file=" + tmpPath}
	if err := runPG(ctx, pgDumpBin, args, c, databaseURL); err != nil {
		return err
	}
	fi, err := os.Lstat(tmpPath)
	if err != nil {
		return fmt.Errorf("backup: postgres dump was not written: %w", err)
	}
	if !fi.Mode().IsRegular() || fi.Size() == 0 {
		return errors.New("backup: postgres dump output is empty or not a regular file")
	}
	f, err := os.Open(tmpPath)
	if err != nil {
		return fmt.Errorf("backup: open postgres dump: %w", err)
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil {
		return fmt.Errorf("backup: sync postgres dump: %w", syncErr)
	}
	if closeErr != nil {
		return fmt.Errorf("backup: close postgres dump: %w", closeErr)
	}
	_ = os.Chmod(tmpPath, 0o600)
	if err := os.Rename(tmpPath, abs); err != nil {
		return fmt.Errorf("backup: finalize postgres dump: %w", err)
	}
	ok = true
	return nil
}

// RestorePostgres restores a custom-format dump into targetDatabaseURL using
// pg_restore with --clean --if-exists --no-owner --exit-on-error in a single
// transaction so a failed restore rolls back instead of leaving a partially
// dropped/restored database. The target database must already exist.
// Credentials are passed only via environment.
func RestorePostgres(ctx context.Context, targetDatabaseURL, dumpPath, pgRestoreBin string) error {
	c, err := ParseDatabaseURL(targetDatabaseURL)
	if err != nil {
		return err
	}
	if strings.TrimSpace(dumpPath) == "" {
		return errors.New("backup: postgres dump path is required")
	}
	fi, err := os.Lstat(dumpPath)
	if err != nil {
		return fmt.Errorf("backup: inspect postgres dump: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return errors.New("backup: postgres dump is not a regular file")
	}
	if pgRestoreBin == "" {
		pgRestoreBin = "pg_restore"
	}
	args := []string{
		"--clean", "--if-exists", "--no-owner", "--no-privileges",
		"--exit-on-error", "--single-transaction", "--dbname=" + c.Database, dumpPath,
	}
	return runPG(ctx, pgRestoreBin, args, c, targetDatabaseURL)
}
