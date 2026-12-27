package backup

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/nianzhibai/91/backend/internal/catalog"
	"github.com/nianzhibai/91/backend/internal/v2"
)

const v2Payload = "payload/v2.sqlite"

var ErrV2Selection = errors.New("新版媒体库需要配置数据库并同时选择用户信息")
var errV2Invalid = errors.New("新版数据库结构、版本或完整性校验失败")

func sqliteURI(path, mode string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=" + mode}).String()
}

func (m *Manager) addV2Estimate(e *Estimate) {
	e.FileCount++
	if m.v2Path == m.dbPath {
		return
	}
	for _, path := range []string{m.v2Path, m.v2Path + "-wal"} {
		if info, err := os.Stat(path); err == nil {
			e.TotalBytes += info.Size()
		}
	}
}

// The catalog barrier already covers a shared database. Reject aliases: renaming
// only one hard link would silently split a previously shared database.
func (m *Manager) lockV2(ctx context.Context) (*sql.DB, error) {
	if m.v2Path == "" {
		return nil, ErrV2Selection
	}
	if m.v2Path == m.dbPath {
		return nil, nil
	}
	legacy, err := os.Stat(m.dbPath)
	if err != nil {
		return nil, errV2Invalid
	}
	info, err := os.Lstat(m.v2Path)
	if err != nil || !info.Mode().IsRegular() || os.SameFile(info, legacy) {
		return nil, errV2Invalid
	}
	db, err := sql.Open("sqlite", sqliteURI(m.v2Path, "rw")+"&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, errV2Invalid
	}
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		db.Close()
		return nil, errors.New("无法锁定新版数据库，请稍后重试")
	}
	return db, nil
}

// Hold both write reservations only until SQLite has materialized the snapshots.
func (m *Manager) snapshotPair(ctx context.Context, catalogDest, v2Dest string) error {
	barrier, err := m.catalog.BeginWriteBarrier(ctx)
	if err != nil {
		return err
	}
	defer barrier.Close()
	lock, err := m.lockV2(ctx)
	if err != nil {
		return err
	}
	if lock != nil {
		defer lock.Close()
	}
	if err := m.catalog.BackupTo(ctx, catalogDest); err != nil {
		return err
	}
	if lock != nil {
		return snapshotSQLite(ctx, m.v2Path, v2Dest)
	}
	return nil
}

func (m *Manager) snapshotDatabases(ctx context.Context, dest string, includeV2 bool) error {
	if includeV2 {
		source := dest
		if m.v2Path != m.dbPath {
			source = filepath.Join(filepath.Dir(filepath.Dir(dest)), "v2-private.sqlite")
			defer os.Remove(source)
		}
		if err := m.snapshotPair(ctx, dest, source); err != nil {
			return err
		}
		if err := copyV2(ctx, source, filepath.Join(filepath.Dir(dest), "v2.sqlite"), nil); err != nil {
			return err
		}
	} else if err := m.catalog.BackupTo(ctx, dest); err != nil {
		return err
	}
	// A legacy-only selection must never export V2 rows from a shared catalog.
	db, err := sql.Open("sqlite", sqliteURI(dest, "rw"))
	if err != nil {
		return err
	}
	defer db.Close()
	if err := catalog.CheckDeletion(ctx, db); err != nil {
		return err
	}
	tables, err := v2Tables(ctx, db)
	if err != nil {
		return err
	}
	for _, name := range tables {
		if _, err := db.ExecContext(ctx, "DROP TABLE "+quoteIdentifier(name)); err != nil {
			return err
		}
	}
	if len(tables) > 0 {
		_, err = db.ExecContext(ctx, "DROP TABLE IF EXISTS schema_migrations; PRAGMA user_version=0")
	}
	return err
}

func v2Tables(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type='table' AND name GLOB 'v2_*' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// Use the application's embedded migrations as the only schema authority. Never
// execute DDL from a package. A live database may also contain unrelated tables.
func validateV2(ctx context.Context, path string, packageOnly bool) error {
	latest, err := v2.LatestSchemaVersion()
	if err != nil {
		return err
	}
	return validateV2Version(ctx, path, packageOnly, latest)
}

func validateV2Version(ctx context.Context, path string, packageOnly bool, version int) error {
	ref, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return err
	}
	defer ref.Close()
	ref.SetMaxOpenConns(1)
	if err := v2.CreateSchemaAtVersion(ctx, ref, version); err != nil {
		return err
	}
	if _, err := ref.ExecContext(ctx, `PRAGMA trusted_schema=OFF`); err != nil {
		return err
	}
	if _, err := ref.ExecContext(ctx, `ATTACH DATABASE ? AS candidate`, sqliteURI(path, "ro")); err != nil {
		return errV2Invalid
	}
	var expected, got int
	if ref.QueryRowContext(ctx, "PRAGMA main.user_version").Scan(&expected) != nil || ref.QueryRowContext(ctx, "PRAGMA candidate.user_version").Scan(&got) != nil || expected != got {
		return errV2Invalid
	}
	schema := `SELECT type,name,tbl_name,sql FROM main.sqlite_schema WHERE name NOT GLOB 'sqlite_*'`
	actual := strings.Replace(schema, "main.", "candidate.", 1)
	if !packageOnly {
		actual += ` AND (tbl_name GLOB 'v2_*' OR tbl_name='schema_migrations')`
	}
	migrations := `SELECT version,name,checksum FROM main.schema_migrations`
	recorded := strings.Replace(migrations, "main.", "candidate.", 1)
	for _, check := range []string{schema + " EXCEPT " + actual, actual + " EXCEPT " + schema, migrations + " EXCEPT " + recorded, recorded + " EXCEPT " + migrations, "PRAGMA candidate.foreign_key_check"} {
		rows, err := ref.QueryContext(ctx, check)
		if err != nil {
			return errV2Invalid
		}
		invalid := rows.Next() || rows.Err() != nil
		if rows.Close() != nil || invalid {
			return errV2Invalid
		}
	}
	if packageOnly {
		var assets bool
		if err := ref.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM candidate.v2_video_assets)").Scan(&assets); err != nil || assets {
			return errV2Invalid
		}
	}
	var status string
	if ref.QueryRowContext(ctx, "PRAGMA candidate.integrity_check(1)").Scan(&status) != nil || status != "ok" {
		return errV2Invalid
	}
	if version >= 9 {
		labels, err := ref.QueryContext(ctx, `SELECT public_folder,path FROM candidate.v2_work_items WHERE public_folder<>''`)
		if err != nil {
			return errV2Invalid
		}
		for labels.Next() {
			var label, rel string
			if labels.Scan(&label, &rel) != nil || !v2.ValidPublicFolder(label, filepath.ToSlash(filepath.Dir(rel))) {
				labels.Close()
				return errV2Invalid
			}
		}
		if labels.Close() != nil || labels.Err() != nil {
			return errV2Invalid
		}
	}
	rows, err := ref.QueryContext(ctx, `SELECT path FROM candidate.v2_work_items UNION ALL SELECT legacy_rel FROM candidate.v2_path_mappings UNION ALL SELECT new_rel FROM candidate.v2_path_mappings UNION ALL SELECT target_rel FROM candidate.v2_works WHERE target_rel<>''`)
	if err != nil {
		return errV2Invalid
	}
	defer rows.Close()
	for rows.Next() {
		var rel string
		if rows.Scan(&rel) != nil || v2.ValidateRelPath(rel) != nil {
			return errV2Invalid
		}
	}
	return rows.Err()
}

// Check the relationship between both payloads before publishing or staging.
func validateV2Archive(ctx context.Context, path, catalog string, version int) error {
	if err := validateV2Version(ctx, path, true, version); err != nil {
		return err
	}
	// Only upgrade the verified extraction. Never modify the ZIP or run SQL
	// supplied by the archive. Recheck against the current schema afterwards.
	if version == 8 || version == 9 {
		extracted, err := sql.Open("sqlite", sqliteURI(path, "rw")+"&_pragma=trusted_schema(OFF)")
		if err != nil {
			return err
		}
		if err := v2.ApplyMigrations(ctx, extracted); err != nil {
			extracted.Close()
			return err
		}
		if err := extracted.Close(); err != nil {
			return err
		}
		if err := validateV2(ctx, path, true); err != nil {
			return err
		}
	}
	return validateV2Owners(ctx, path, catalog)
}

func validateV2Owners(ctx context.Context, path, accountsPath string) error {
	db, err := sql.Open("sqlite", sqliteURI(path, "ro")+"&_pragma=trusted_schema(OFF)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, "ATTACH DATABASE ? AS accounts", sqliteURI(accountsPath, "ro")); err != nil {
		return errV2Invalid
	}
	rows, err := db.QueryContext(ctx, `SELECT m.name FROM main.sqlite_schema m JOIN pragma_table_info(m.name,'main') p WHERE m.type='table' AND m.name GLOB 'v2_*' AND p.name='user_id'`)
	if err != nil {
		return errV2Invalid
	}
	var tables []string
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			rows.Close()
			return err
		}
		tables = append(tables, table)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, table := range tables {
		var orphan bool
		if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM main."+quoteIdentifier(table)+" a WHERE NOT EXISTS(SELECT 1 FROM accounts.users WHERE id=a.user_id))").Scan(&orphan); err != nil {
			return errV2Invalid
		}
		if orphan {
			return catalog.ErrUserOrphan
		}
	}
	return nil
}

// Export into a clean, locally migrated database, or restore into a private
// snapshot of the target. Only V2 tables change, regardless of storage layout.
func copyV2(ctx context.Context, source, target string, owners map[int64]int64) error {
	restoring := owners != nil
	if err := validateV2(ctx, source, restoring); err != nil {
		return err
	}
	if restoring {
		if err := validateV2(ctx, target, false); err != nil {
			return err
		}
	}
	db, err := sql.Open("sqlite", sqliteURI(target, "rwc")+"&_pragma=trusted_schema(OFF)&_pragma=foreign_keys(0)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if !restoring {
		if err := v2.ApplyMigrations(ctx, db); err != nil {
			return err
		}
	}
	tables, err := v2Tables(ctx, db)
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "ATTACH DATABASE ? AS incoming", sqliteURI(source, "ro")); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if restoring {
		if err := createRestoreUserMap(ctx, tx, owners); err != nil {
			return err
		}
	}
	for _, name := range tables {
		table := quoteIdentifier(name)
		columns, err := tableColumnNames(ctx, tx, "main", name)
		if err != nil {
			return err
		}
		values := quoteIdentifiers(columns)
		clear := "DELETE FROM main." + table
		for i, column := range columns {
			switch {
			case column == "summary_json" && (name == "v2_import_runs" || name == "v2_dataset_state"):
				values[i] = `CASE WHEN json_valid(summary_json) THEN json_remove(summary_json,'$.manifest_path') ELSE '{}' END`
			case name == "v2_admin_scan_runs" && column == "error_message":
				values[i] = "''"
			case name == "v2_path_mappings" && column == "previous_path":
				values[i] = `CASE WHEN previous_path LIKE '/%' OR instr(previous_path,char(92))>0 THEN '' ELSE previous_path END`
			case restoring && column == "user_id":
				// Never assign an orphaned record to the same numeric ID on another host.
				var unknown bool
				if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM incoming."+table+" WHERE user_id NOT IN (SELECT old_id FROM user_map))").Scan(&unknown); err != nil || unknown {
					return errV2Invalid
				}
				values[i] = "(SELECT new_id FROM user_map WHERE old_id=src.user_id)"
				clear += " WHERE user_id IN (SELECT new_id FROM user_map)"
			}
		}
		if _, err := tx.ExecContext(ctx, clear); err != nil {
			return err
		}
		// Generated playback files are host-local. Never import a path that
		// could cause the playback server to serve an arbitrary local file.
		if name == "v2_video_assets" {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO main."+table+" SELECT "+strings.Join(values, ",")+" FROM incoming."+table+" src"); err != nil {
			return errV2Invalid
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM main.sqlite_sequence WHERE name GLOB 'v2_*';
 INSERT INTO main.sqlite_sequence(name,seq) SELECT name,seq FROM incoming.sqlite_sequence WHERE name IN (SELECT name FROM main.sqlite_schema WHERE type='table' AND name GLOB 'v2_*')`); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if err := db.Close(); err != nil {
		return err
	}
	return validateV2(ctx, target, !restoring)
}

func snapshotSQLite(ctx context.Context, source, dest string) error {
	db, err := sql.Open("sqlite", sqliteURI(source, "ro"))
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", dest); err != nil {
		return err
	}
	return os.Chmod(dest, 0600)
}
