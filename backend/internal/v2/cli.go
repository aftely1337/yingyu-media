package v2

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// RunCLI runs the v2import command. It returns a process exit code and is also
// used by the crash-recovery test helper subprocess.
func RunCLI(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("v2import", flag.ContinueOnError)
	fs.SetOutput(stderr)
	mode := fs.String("mode", ModeDryRun, "dry-run, import, migrate, verify or rollback")
	manifestPath := fs.String("manifest", "", "path to read-only manifest.json")
	dbPath := fs.String("db", "", "isolated SQLite database path (required for import, migrate, verify and rollback; optional local-record check for dry-run)")
	expectSHA := fs.String("expect-sha256", "", "optional expected manifest SHA-256")
	rollbackTo := fs.Int("to-version", -1, "target schema version for --mode rollback")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	modeValue := strings.ToLower(strings.TrimSpace(*mode))
	ctx := context.Background()
	if modeValue == "verify" {
		if err := verifyCatalog(ctx, *dbPath, stdout); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
	if modeValue == "migrate" {
		info, err := os.Stat(*dbPath)
		if err != nil || !info.Mode().IsRegular() {
			fmt.Fprintln(stderr, "v2import: --db must name an existing V2 database")
			return 2
		}
		db, err := OpenDB(*dbPath)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		defer db.Close()
		version, err := CurrentSchemaVersion(ctx, db)
		if err != nil || version < 1 {
			fmt.Fprintln(stderr, "v2import: invalid V2 schema")
			return 1
		}
		if err := ApplyMigrations(ctx, db); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
	if modeValue == "rollback" {
		if strings.TrimSpace(*dbPath) == "" {
			fmt.Fprintln(stderr, "v2import: --db is required for --mode rollback")
			return 2
		}
		if *rollbackTo < 0 {
			fmt.Fprintln(stderr, "v2import: --to-version is required for --mode rollback")
			return 2
		}
		db, openErr := OpenDB(*dbPath)
		if openErr != nil {
			fmt.Fprintf(stderr, "v2import: %v\n", openErr)
			return 1
		}
		defer db.Close()
		target, rollbackErr := RollbackToVersion(ctx, db, *rollbackTo)
		if rollbackErr != nil {
			fmt.Fprintf(stderr, "v2import: %v\n", rollbackErr)
			return 1
		}
		version, versionErr := CurrentSchemaVersion(ctx, db)
		if versionErr != nil {
			fmt.Fprintf(stderr, "v2import: %v\n", versionErr)
			return 1
		}
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(map[string]any{"rolled_back_to": target, "schema_version": version}); err != nil {
			fmt.Fprintf(stderr, "v2import: encode rollback result: %v\n", err)
			return 1
		}
		return 0
	}
	if strings.TrimSpace(*manifestPath) == "" {
		fmt.Fprintln(stderr, "v2import: --manifest is required")
		return 2
	}
	var (
		summary *Summary
		err     error
	)
	switch modeValue {
	case ModeDryRun:
		var dryRunDB []string
		if strings.TrimSpace(*dbPath) != "" {
			dryRunDB = append(dryRunDB, *dbPath)
		}
		summary, err = DryRun(ctx, *manifestPath, *expectSHA, dryRunDB...)
	case ModeImport:
		if strings.TrimSpace(*dbPath) == "" {
			fmt.Fprintln(stderr, "v2import: --db is required for --mode import")
			return 2
		}
		summary, err = Import(ctx, *dbPath, *manifestPath, *expectSHA)
	default:
		fmt.Fprintf(stderr, "v2import: invalid --mode %q (want dry-run, import, migrate, verify or rollback)\n", *mode)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "v2import: %v\n", err)
		return 1
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(summary); err != nil {
		fmt.Fprintf(stderr, "v2import: encode summary: %v\n", err)
		return 1
	}
	for _, warning := range summary.Warnings {
		fmt.Fprintf(stderr, "v2import: 警告: %s\n", warning)
	}
	return 0
}

// verifyCatalog exercises the same read path as the video listing without writing user state.
func verifyCatalog(ctx context.Context, path string, out io.Writer) error {
	store, err := OpenReadOnly(path)
	if err != nil {
		return err
	}
	defer store.Close()
	migrations, err := loadEmbeddedMigrations()
	if err != nil {
		return err
	}
	var count int
	if err = store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM schema_migrations").Scan(&count); err != nil {
		return err
	}
	if count != len(migrations) {
		return fmt.Errorf("unexpected migration count: %d", count)
	}
	for _, m := range migrations {
		var checksum string
		if err = store.db.QueryRowContext(ctx, "SELECT checksum FROM schema_migrations WHERE version=?", m.Version).Scan(&checksum); err != nil {
			return err
		}
		if checksum != m.Checksum {
			return fmt.Errorf("migration %d checksum mismatch", m.Version)
		}
	}
	var integrity string
	if err = store.db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil {
		return err
	}
	if integrity != "ok" {
		return fmt.Errorf("V2 integrity check: %s", integrity)
	}
	list, err := store.ListVisibleVideos(ctx, VideoListParams{Page: 1, PageSize: 1, UserID: 1})
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(map[string]int{"schema_version": count, "visible_videos": list.Total})
}
