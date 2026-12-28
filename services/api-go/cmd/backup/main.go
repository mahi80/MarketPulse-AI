// mp-backup creates, verifies and restores archives of the API's local
// persistence (DATA_DIR) together with the append-only audit log.
//
// With -include-postgres it captures a pg_dump from the database URL in the
// named environment variable (default DATABASE_URL) at the same point and
// stores it as postgres.dump inside the archive. Archives can be encrypted and
// authenticated with a 32-byte AES-256-GCM key supplied via -key-file; key
// files are never written into archives or logs.
//
// Usage:
//
//	go run ./cmd/backup create -data data -audit audit.jsonl -out backups/mp.tar.gz [-version 0.1.0]
//	    [-include-postgres] [-pg-url-env DATABASE_URL] [-pg-dump-bin pg_dump] [-key-file KEYFILE]
//	go run ./cmd/backup verify -in backups/mp.tar.gz [-key-file KEYFILE]
//	go run ./cmd/backup restore -in backups/mp.tar.gz -dest restored [-key-file KEYFILE]
//	    [-restore-postgres] [-pg-url-env TARGET_DATABASE_URL] [-pg-restore-bin pg_restore]
//
// Every subcommand prints the archive manifest as JSON on success. Exit codes:
// 0 ok, 1 failure (I/O, tampered archive, existing destination), 2 usage.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/backup"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd := os.Args[1]
	args := os.Args[2:]
	switch cmd {
	case "create":
		os.Exit(runCreate(args))
	case "verify":
		os.Exit(runVerify(args))
	case "restore":
		os.Exit(runRestore(args))
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "backup: unknown command %q\n", cmd)
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage:")
	fmt.Fprintln(os.Stderr, "  backup create  -data DATA_DIR [-audit AUDIT_FILE] -out ARCHIVE [-version VERSION] [-include-postgres] [-pg-url-env NAME] [-key-file KEYFILE]")
	fmt.Fprintln(os.Stderr, "  backup verify  -in ARCHIVE [-key-file KEYFILE]")
	fmt.Fprintln(os.Stderr, "  backup restore -in ARCHIVE -dest NEW_DIR [-key-file KEYFILE] [-restore-postgres] [-pg-url-env NAME]")
	fmt.Fprintln(os.Stderr, "restored layout: DEST/data/..., DEST/audit.jsonl, and DEST/postgres.dump when included")
	fmt.Fprintln(os.Stderr, "consistency: stop the API (releases the single-writer lock) before create so files and PostgreSQL share one recovery point")
	fmt.Fprintln(os.Stderr, "encryption: -key-file holds a 32-byte raw/hex/base64 key; store and rotate keys outside backups; unencrypted archives are unsigned")
}

func runCreate(args []string) int {
	fs := flag.NewFlagSet("create", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dataDir := fs.String("data", "", "data root directory to archive (required)")
	auditFile := fs.String("audit", "", "audit JSONL file to include when present (optional)")
	out := fs.String("out", "", "output archive path (required; must not exist)")
	version := fs.String("version", "", "app version recorded in the manifest (optional)")
	includePG := fs.Bool("include-postgres", false, "capture pg_dump and store it as postgres.dump (requires database URL env)")
	pgEnv := fs.String("pg-url-env", "DATABASE_URL", "environment variable holding the PostgreSQL URL for -include-postgres")
	pgDumpBin := fs.String("pg-dump-bin", "pg_dump", "pg_dump binary path")
	keyFile := fs.String("key-file", "", "32-byte encryption key file for authenticated encryption (optional)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dataDir == "" || *out == "" || fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "backup create: -data and -out are required")
		return 2
	}
	if _, err := os.Lstat(*out); err == nil {
		fail(fmt.Errorf("output %q already exists", *out))
		return 1
	} else if !errors.Is(err, os.ErrNotExist) {
		fail(err)
		return 1
	}
	if dir := filepath.Dir(*out); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fail(err)
			return 1
		}
	}
	var opts backup.Options
	opts.AppVersion = *version
	cleanup := []string{}
	defer func() {
		for _, p := range cleanup {
			_ = os.Remove(p)
		}
	}()
	if *includePG {
		urlEnv := *pgEnv
		if urlEnv == "" {
			fail(errors.New("-pg-url-env is required with -include-postgres"))
			return 2
		}
		dbURL := os.Getenv(urlEnv)
		if dbURL == "" {
			fail(fmt.Errorf("missing database backup: environment variable %s is empty", urlEnv))
			return 1
		}
		pgTmp, err := os.CreateTemp(filepath.Dir(*out), ".pgdump-*.tmp")
		if err != nil {
			fail(err)
			return 1
		}
		pgPath := pgTmp.Name()
		_ = pgTmp.Close()
		_ = os.Remove(pgPath)
		cleanup = append(cleanup, pgPath)
		if err := backup.DumpPostgres(context.Background(), dbURL, pgPath, *pgDumpBin); err != nil {
			fail(err)
			return 1
		}
		opts.PostgresDump = pgPath
	}
	var key []byte
	if *keyFile != "" {
		k, err := backup.ReadKeyFile(*keyFile)
		if err != nil {
			fail(err)
			return 1
		}
		key = k
	}
	tmp, err := os.CreateTemp(filepath.Dir(*out), filepath.Base(*out)+".*.tmp")
	if err != nil {
		fail(err)
		return 1
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()

	var createErr error
	var man *backup.Manifest
	if len(key) == 0 {
		man, createErr = backup.Create(tmp, *dataDir, *auditFile, opts)
	} else {
		plain, perr := os.CreateTemp(filepath.Dir(*out), ".plain-*.tmp")
		if perr != nil {
			_ = tmp.Close()
			fail(perr)
			return 1
		}
		plainPath := plain.Name()
		cleanup = append(cleanup, plainPath)
		man, createErr = backup.Create(plain, *dataDir, *auditFile, opts)
		if createErr == nil {
			if _, serr := plain.Seek(0, 0); serr != nil {
				createErr = serr
			} else {
				createErr = backup.SealStream(tmp, plain, key)
			}
		}
		if cerr := plain.Close(); createErr == nil {
			createErr = cerr
		}
	}
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if createErr != nil {
		fail(createErr)
		return 1
	}
	if syncErr != nil {
		fail(syncErr)
		return 1
	}
	if closeErr != nil {
		fail(closeErr)
		return 1
	}
	if err := os.Rename(tmpName, *out); err != nil {
		fail(err)
		return 1
	}
	ok = true
	printManifest(man)
	return 0
}

// openArchiveForRead returns an archive reader, decrypting through a temp file
// when a key is supplied. The caller must invoke the returned cleanup.
func openArchiveForRead(path, keyFile string) (io.Reader, func(), error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	if keyFile == "" {
		return f, func() { _ = f.Close() }, nil
	}
	key, err := backup.ReadKeyFile(keyFile)
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	plain, err := os.CreateTemp(filepath.Dir(path), ".decrypt-*.tmp")
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	plainPath := plain.Name()
	derr := backup.DecryptStream(plain, f, key)
	_ = f.Close()
	if derr != nil {
		_ = plain.Close()
		_ = os.Remove(plainPath)
		return nil, nil, derr
	}
	if _, err := plain.Seek(0, 0); err != nil {
		_ = plain.Close()
		_ = os.Remove(plainPath)
		return nil, nil, err
	}
	cleanup := func() {
		_ = plain.Close()
		_ = os.Remove(plainPath)
	}
	return plain, cleanup, nil
}

func runVerify(args []string) int {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	in := fs.String("in", "", "archive path to verify (required)")
	keyFile := fs.String("key-file", "", "32-byte encryption key file when archive is encrypted")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *in == "" || fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "backup verify: -in is required")
		return 2
	}
	r, cleanup, err := openArchiveForRead(*in, *keyFile)
	if err != nil {
		fail(err)
		return 1
	}
	defer cleanup()
	man, err := backup.Verify(r)
	if err != nil {
		fail(err)
		return 1
	}
	printManifest(man)
	return 0
}

func runRestore(args []string) int {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	in := fs.String("in", "", "archive path to restore (required)")
	dest := fs.String("dest", "", "new destination directory (required; must not exist)")
	keyFile := fs.String("key-file", "", "32-byte encryption key file when archive is encrypted")
	restorePG := fs.Bool("restore-postgres", false, "restore DEST/postgres.dump into the database URL env after file restore")
	pgEnv := fs.String("pg-url-env", "TARGET_DATABASE_URL", "environment variable holding the target PostgreSQL URL")
	pgRestoreBin := fs.String("pg-restore-bin", "pg_restore", "pg_restore binary path")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *in == "" || *dest == "" || fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "backup restore: -in and -dest are required")
		return 2
	}
	r, cleanup, err := openArchiveForRead(*in, *keyFile)
	if err != nil {
		fail(err)
		return 1
	}
	defer cleanup()
	man, err := backup.Restore(r, *dest)
	if err != nil {
		fail(err)
		return 1
	}
	if *restorePG {
		if man.PostgresDump == nil {
			fail(errors.New("missing database backup: archive has no postgres.dump"))
			return 1
		}
		urlEnv := *pgEnv
		if urlEnv == "" {
			fail(errors.New("-pg-url-env is required with -restore-postgres"))
			return 2
		}
		dbURL := os.Getenv(urlEnv)
		if dbURL == "" {
			fail(fmt.Errorf("missing database restore target: environment variable %s is empty", urlEnv))
			return 1
		}
		dumpPath := filepath.Join(*dest, backup.PostgresDumpName)
		if err := backup.RestorePostgres(context.Background(), dbURL, dumpPath, *pgRestoreBin); err != nil {
			fail(err)
			return 1
		}
	}
	printManifest(man)
	return 0
}

func printManifest(man *backup.Manifest) {
	b, err := json.MarshalIndent(man, "", "  ")
	if err != nil {
		fail(err)
		os.Exit(1)
	}
	fmt.Println(string(b))
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "backup: %v\n", err)
}
