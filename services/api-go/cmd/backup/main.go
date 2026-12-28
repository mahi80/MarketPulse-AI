// mp-backup creates, verifies and restores archives of the API's local
// persistence (DATA_DIR) together with the append-only audit log.
//
// It does not archive the PostgreSQL accounts/assistant database (take a
// pg_dump at the same recovery point) and is not a globally consistent snapshot
// of live writes; stop the API or snapshot the volume while archiving.
//
// Usage:
//
//	go run ./cmd/backup create -data data -audit audit.jsonl -out backups/mp.tar.gz [-version 0.1.0]
//	go run ./cmd/backup verify -in backups/mp.tar.gz
//	go run ./cmd/backup restore -in backups/mp.tar.gz -dest restored
//
// Every subcommand prints the archive manifest as JSON on success. Exit codes:
// 0 ok, 1 failure (I/O, tampered archive, existing destination), 2 usage.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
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
	fmt.Fprintln(os.Stderr, "  backup create  -data DATA_DIR [-audit AUDIT_FILE] -out ARCHIVE [-version VERSION]")
	fmt.Fprintln(os.Stderr, "  backup verify  -in ARCHIVE")
	fmt.Fprintln(os.Stderr, "  backup restore -in ARCHIVE -dest NEW_DIR")
	fmt.Fprintln(os.Stderr, "restored layout: DEST/data/... and DEST/audit.jsonl (run the API with DATA_DIR=DEST/data AUDIT_FILE=DEST/audit.jsonl)")
	fmt.Fprintln(os.Stderr, "scope: file stores and audit log only; PostgreSQL accounts/assistant data needs a separate pg_dump/restore")
	fmt.Fprintln(os.Stderr, "consistency: quiesce the API or snapshot the volume before create; archives are unencrypted/unsigned")
}

func runCreate(args []string) int {
	fs := flag.NewFlagSet("create", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dataDir := fs.String("data", "", "data root directory to archive (required)")
	auditFile := fs.String("audit", "", "audit JSONL file to include when present (optional)")
	out := fs.String("out", "", "output archive path (required; must not exist)")
	version := fs.String("version", "", "app version recorded in the manifest (optional)")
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
	man, err := backup.Create(tmp, *dataDir, *auditFile, backup.Options{AppVersion: *version})
	closeErr := tmp.Close()
	if err != nil {
		fail(err)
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

func runVerify(args []string) int {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	in := fs.String("in", "", "archive path to verify (required)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *in == "" || fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "backup verify: -in is required")
		return 2
	}
	f, err := os.Open(*in)
	if err != nil {
		fail(err)
		return 1
	}
	defer f.Close()
	man, err := backup.Verify(f)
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
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *in == "" || *dest == "" || fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "backup restore: -in and -dest are required")
		return 2
	}
	f, err := os.Open(*in)
	if err != nil {
		fail(err)
		return 1
	}
	defer f.Close()
	man, err := backup.Restore(f, *dest)
	if err != nil {
		fail(err)
		return 1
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
