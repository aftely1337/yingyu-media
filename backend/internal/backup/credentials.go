package backup

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

func redactSnapshotDatabase(ctx context.Context, databasePath string, retainAdministrators bool) error {
	location := &url.URL{
		Scheme: "file",
		Path:   filepath.ToSlash(databasePath),
	}
	query := location.Query()
	query.Set("mode", "rw")
	query.Set("_pragma", "busy_timeout(5000)")
	location.RawQuery = query.Encode()

	database, err := sql.Open("sqlite", location.String())
	if err != nil {
		return fmt.Errorf("backup: open SQLite snapshot for credential redaction: %w", err)
	}
	database.SetMaxOpenConns(1)
	defer func() {
		if database != nil {
			_ = database.Close()
		}
	}()

	var journalMode string
	if err := database.QueryRowContext(ctx, `PRAGMA journal_mode = DELETE`).Scan(&journalMode); err != nil {
		return fmt.Errorf("backup: configure SQLite snapshot journal: %w", err)
	}
	if !strings.EqualFold(strings.TrimSpace(journalMode), "delete") {
		return fmt.Errorf("backup: SQLite snapshot journal mode is %q, want delete", journalMode)
	}

	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("backup: begin credential redaction: %w", err)
	}
	defer tx.Rollback()
	statements := []string{`DELETE FROM admin_sessions`}
	if !retainAdministrators {
		statements = append(statements, `DELETE FROM users WHERE role = 'admin'`)
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("backup: redact SQLite snapshot credentials: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("backup: commit credential redaction: %w", err)
	}
	if err := database.Close(); err != nil {
		return fmt.Errorf("backup: close redacted SQLite snapshot: %w", err)
	}
	database = nil
	if err := verifySQLite(databasePath); err != nil {
		return fmt.Errorf("backup: verify redacted SQLite snapshot: %w", err)
	}
	return nil
}

// Use a synthetic root in new manifests. Older manifests supply their own
// absolute roots to the same restore path rewriter.
const portableRoot = "/__91_backup_data__"

func (m *Manager) makeSnapshotPortable(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", sqliteURI(path, "rw"))
	if err != nil {
		return err
	}
	defer db.Close()
	prefix := m.dataRoot + string(filepath.Separator)
	for _, statement := range []string{
		`UPDATE videos SET preview_local=replace(preview_local,?1,?2) WHERE instr(preview_local,?1)=1`,
		`UPDATE deleted_videos SET restore_payload=replace(restore_payload,?1,?2) WHERE instr(restore_payload,?1)>0`,
		`UPDATE drives SET credentials=json_set(credentials,'$.script_path',replace(json_extract(credentials,'$.script_path'),?1,?2)) WHERE instr(json_extract(credentials,'$.script_path'),?1)=1`,
	} {
		if _, err := db.ExecContext(ctx, statement, prefix, portableRoot+"/"); err != nil {
			return err
		}
	}
	// Local drives receive fresh target directories during restore.
	_, err = db.ExecContext(ctx, `UPDATE drives SET credentials=json_remove(credentials,'$.path') WHERE lower(kind)='localstorage'`)
	return err
}
