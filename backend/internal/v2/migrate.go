package v2

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

//go:embed migrations/down/*.sql
var downMigrationFS embed.FS

const migrationsDir = "migrations"
const downMigrationsDir = "migrations/down"

// Migration is one ordered, checksummed schema change.
type Migration struct {
	Version  int
	Name     string
	SQL      string
	Checksum string
}

// OpenDB opens the isolated V2 SQLite database in WAL mode with immediate
// write transactions. Callers must only pass dedicated V2/test paths.
func OpenDB(dbPath string) (*sql.DB, error) {
	dsn := dbPath + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open v2 sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(context.Background()); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping v2 sqlite: %w", err)
	}
	return db, nil
}

// ApplyMigrations applies all embedded migrations that are not yet recorded in
// schema_migrations. Each migration runs in its own transaction together with
// its schema_migrations row and PRAGMA user_version update.
func ApplyMigrations(ctx context.Context, db *sql.DB) error {
	migrations, err := loadEmbeddedMigrations()
	if err != nil {
		return err
	}
	return applyMigrations(ctx, db, migrations)
}

// CreateSchemaAtVersion builds an exact reference schema for archive checks.
func CreateSchemaAtVersion(ctx context.Context, db *sql.DB, version int) error {
	migrations, err := loadEmbeddedMigrations()
	if err != nil {
		return err
	}
	if version < 1 || version > len(migrations) {
		return fmt.Errorf("unsupported V2 schema %d", version)
	}
	return applyMigrations(ctx, db, migrations[:version])
}

// ApplyMigrationsFS is the testable migration entry point. The fs must contain
// SQL files directly under migrations/ named <version>_<name>.sql.
func ApplyMigrationsFS(ctx context.Context, db *sql.DB, fsys fs.FS) error {
	migrations, err := loadMigrationsFromFS(fsys)
	if err != nil {
		return err
	}
	return applyMigrations(ctx, db, migrations)
}

func loadEmbeddedMigrations() ([]Migration, error) {
	sub, err := fs.Sub(migrationFS, migrationsDir)
	if err != nil {
		return nil, fmt.Errorf("open embedded migrations: %w", err)
	}
	return loadMigrationsFromFS(sub)
}

func loadMigrationsFromFS(fsys fs.FS) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("read migrations: %w", err)
	}
	migrations := make([]Migration, 0, len(entries))
	seen := make(map[int]string)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		base := strings.TrimSuffix(entry.Name(), ".sql")
		parts := strings.SplitN(base, "_", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return nil, fmt.Errorf("invalid migration filename %q (want <version>_<name>.sql)", entry.Name())
		}
		version, err := strconv.Atoi(parts[0])
		if err != nil || version <= 0 {
			return nil, fmt.Errorf("invalid migration version in %q", entry.Name())
		}
		if prev, ok := seen[version]; ok {
			return nil, fmt.Errorf("duplicate migration version %d: %s and %s", version, prev, entry.Name())
		}
		seen[version] = entry.Name()
		raw, err := fs.ReadFile(fsys, entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", entry.Name(), err)
		}
		sum := sha256.Sum256(raw)
		migrations = append(migrations, Migration{
			Version:  version,
			Name:     parts[1],
			SQL:      string(raw),
			Checksum: hex.EncodeToString(sum[:]),
		})
	}
	sort.Slice(migrations, func(i, j int) bool { return migrations[i].Version < migrations[j].Version })
	if len(migrations) == 0 {
		return nil, errors.New("no migrations found")
	}
	for i, migration := range migrations {
		if migration.Version != i+1 {
			return nil, fmt.Errorf("migration versions must be contiguous from 1: got %d at position %d", migration.Version, i+1)
		}
	}
	return migrations, nil
}

func applyMigrations(ctx context.Context, db *sql.DB, migrations []Migration) error {
	if db == nil {
		return errors.New("v2 migrations: nil database")
	}
	if _, err := db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    checksum TEXT NOT NULL,
    applied_at TEXT NOT NULL,
    duration_ms INTEGER NOT NULL
)`); err != nil {
		return fmt.Errorf("bootstrap schema_migrations: %w", err)
	}

	applied := make(map[int]string)
	rows, err := db.QueryContext(ctx, `SELECT version, checksum FROM schema_migrations ORDER BY version`)
	if err != nil {
		return fmt.Errorf("read schema_migrations: %w", err)
	}
	maxApplied := 0
	for rows.Next() {
		var version int
		var checksum string
		if err := rows.Scan(&version, &checksum); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan schema_migrations: %w", err)
		}
		applied[version] = checksum
		if version > maxApplied {
			maxApplied = version
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate schema_migrations: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close schema_migrations rows: %w", err)
	}
	latest := migrations[len(migrations)-1].Version
	if maxApplied > latest {
		return fmt.Errorf("database schema version %d is newer than supported %d", maxApplied, latest)
	}

	for _, migration := range migrations {
		if checksum, ok := applied[migration.Version]; ok {
			if checksum != migration.Checksum {
				return fmt.Errorf("migration %d (%s) checksum mismatch: database %s, embedded %s",
					migration.Version, migration.Name, checksum, migration.Checksum)
			}
			continue
		}
		if err := applyOneMigration(ctx, db, migration); err != nil {
			return err
		}
	}
	return nil
}

func applyOneMigration(ctx context.Context, db *sql.DB, migration Migration) error {
	started := time.Now()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration %d: %w", migration.Version, err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if _, err := tx.ExecContext(ctx, migration.SQL); err != nil {
		return fmt.Errorf("apply migration %d (%s): %w", migration.Version, migration.Name, err)
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO schema_migrations (version, name, checksum, applied_at, duration_ms)
VALUES (?, ?, ?, ?, ?)`,
		migration.Version, migration.Name, migration.Checksum, time.Now().UTC().Format(time.RFC3339Nano), time.Since(started).Milliseconds(),
	); err != nil {
		return fmt.Errorf("record migration %d: %w", migration.Version, err)
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", migration.Version)); err != nil {
		return fmt.Errorf("set user_version for migration %d: %w", migration.Version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %d: %w", migration.Version, err)
	}
	committed = true
	return nil
}

// CurrentSchemaVersion returns PRAGMA user_version and the max recorded
// migration version, which must agree after a successful migration run.
func CurrentSchemaVersion(ctx context.Context, db *sql.DB) (int, error) {
	var userVersion int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&userVersion); err != nil {
		return 0, fmt.Errorf("read user_version: %w", err)
	}
	var recorded sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&recorded); err != nil {
		return 0, fmt.Errorf("read schema_migrations max version: %w", err)
	}
	recordedVersion := 0
	if recorded.Valid {
		recordedVersion = int(recorded.Int64)
	}
	if userVersion != recordedVersion {
		return 0, fmt.Errorf("schema version mismatch: user_version=%d schema_migrations=%d", userVersion, recordedVersion)
	}
	return userVersion, nil
}

// migrationName is used by tests to assert filename parsing.
func migrationName(version int, name string) string {
	return path.Join(migrationsDir, fmt.Sprintf("%04d_%s.sql", version, name))
}

func loadEmbeddedDownMigrations() (map[int]Migration, error) {
	sub, err := fs.Sub(downMigrationFS, downMigrationsDir)
	if err != nil {
		return nil, fmt.Errorf("open embedded down migrations: %w", err)
	}
	entries, err := fs.ReadDir(sub, ".")
	if err != nil {
		return nil, fmt.Errorf("read down migrations: %w", err)
	}
	out := make(map[int]Migration, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		base := strings.TrimSuffix(entry.Name(), ".sql")
		parts := strings.SplitN(base, "_", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return nil, fmt.Errorf("invalid down migration filename %q (want <version>_<name>.sql)", entry.Name())
		}
		version, err := strconv.Atoi(parts[0])
		if err != nil || version <= 0 {
			return nil, fmt.Errorf("invalid down migration version in %q", entry.Name())
		}
		if _, exists := out[version]; exists {
			return nil, fmt.Errorf("duplicate down migration version %d", version)
		}
		raw, err := fs.ReadFile(sub, entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read down migration %s: %w", entry.Name(), err)
		}
		out[version] = Migration{Version: version, Name: parts[1], SQL: string(raw)}
	}
	return out, nil
}

// RollbackToVersion reverses applied migrations one version at a time until
// targetVersion is current. Each step runs its down SQL and removes the
// schema_migrations row in one transaction, so a failed rollback leaves the
// previous version intact. Down SQL must restore any display-table values a
// migration materialized before dropping its own tables.
func RollbackToVersion(ctx context.Context, db *sql.DB, targetVersion int) (int, error) {
	if db == nil {
		return 0, errors.New("v2 migrations: nil database")
	}
	if targetVersion < 0 {
		return 0, fmt.Errorf("rollback target version must be >= 0: got %d", targetVersion)
	}
	current, err := CurrentSchemaVersion(ctx, db)
	if err != nil {
		return 0, err
	}
	if targetVersion > current {
		return 0, fmt.Errorf("rollback target %d is newer than current schema %d", targetVersion, current)
	}
	if targetVersion == current {
		return current, nil
	}
	up, err := loadEmbeddedMigrations()
	if err != nil {
		return 0, err
	}
	upByVersion := make(map[int]Migration, len(up))
	for _, migration := range up {
		upByVersion[migration.Version] = migration
	}
	down, err := loadEmbeddedDownMigrations()
	if err != nil {
		return 0, err
	}
	for version := current; version > targetVersion; version-- {
		migration, ok := down[version]
		if !ok {
			return 0, fmt.Errorf("no rollback migration for schema version %d", version)
		}
		if upMigration, ok := upByVersion[version]; ok {
			var checksum string
			if err := db.QueryRowContext(ctx, `SELECT checksum FROM schema_migrations WHERE version = ?`, version).Scan(&checksum); err != nil {
				return 0, fmt.Errorf("read checksum for rollback %d: %w", version, err)
			}
			if checksum != upMigration.Checksum {
				return 0, fmt.Errorf("migration %d (%s) checksum mismatch before rollback: database %s, embedded %s",
					version, upMigration.Name, checksum, upMigration.Checksum)
			}
		}
		if err := rollbackOneMigration(ctx, db, version, migration); err != nil {
			return 0, err
		}
	}
	return targetVersion, nil
}

func rollbackOneMigration(ctx context.Context, db *sql.DB, version int, migration Migration) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin rollback %d: %w", version, err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if _, err := tx.ExecContext(ctx, migration.SQL); err != nil {
		return fmt.Errorf("apply rollback %d (%s): %w", version, migration.Name, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version = ?`, version); err != nil {
		return fmt.Errorf("delete migration record %d: %w", version, err)
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version-1)); err != nil {
		return fmt.Errorf("set user_version for rollback %d: %w", version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit rollback %d: %w", version, err)
	}
	committed = true
	return nil
}
