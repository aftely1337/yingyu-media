package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"
)

var (
	ErrUserStorage   = errors.New("无法安全核对账号数据，请检查原账号库和新版媒体库的配对、版本及权限后重试")
	ErrUserOrphan    = errors.New("新版记录缺少对应用户，请停写并保留两库副本，核对账号映射或从同一时点的完整备份恢复")
	ErrDeletePending = errors.New("分库删号未完成，请保留两库，检查原库配置与权限后对同一封禁账号重试删除，再备份或恢复")
)

const deletionKey = "auth.pending_v2_delete"
const lastDeletedKey = "auth.max_deleted_user_id"

// ConfigureUserStorage is called at startup before initial account setup.
func (c *Catalog) ConfigureUserStorage(path string) error {
	if c.v2Path != "" && path != c.v2Path {
		return ErrUserStorage
	}
	if path != "" && c.v2Path == "" {
		c.v2Path = path
	}
	return nil
}

func CheckDeletion(ctx context.Context, db *sql.DB) error {
	var pending bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM settings WHERE key=?)", deletionKey).Scan(&pending); err != nil {
		return err
	}
	if pending {
		return ErrDeletePending
	}
	return nil
}

func (c *Catalog) CheckDeletion(ctx context.Context) error { return CheckDeletion(ctx, c.db) }

var ownerTables = []string{"v2_comic_progress", "v2_image_favorites", "v2_shorts_feedback", "v2_user_history", "v2_user_history_state", "v2_video_progress", "v2_video_progress_clock", "v2_video_reactions"}

// Never guess how to clean up a partial or newer schema.
func userTables(ctx context.Context, tx *sql.Tx, required bool) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT m.name FROM sqlite_schema m JOIN pragma_table_info(m.name) p
 WHERE m.type='table' AND m.name GLOB 'v2_*' AND p.name='user_id' ORDER BY m.name`)
	if err != nil {
		return nil, ErrUserStorage
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, ErrUserStorage
		}
		names = append(names, name)
	}
	if rows.Err() != nil || (required || len(names) > 0) && !slices.Equal(names, ownerTables) {
		return nil, ErrUserStorage
	}
	return names, nil
}

// Reserve writers in the same order as backup/restore. A clean legacy-only
// catalog needs no external file. Never create a missing configured database.
func (c *Catalog) ownerTx(ctx context.Context, tx *sql.Tx) (*sql.Tx, []string, func(), error) {
	shared := c.v2Path == "" || filepath.Clean(c.v2Path) == filepath.Clean(c.path)
	tables, err := userTables(ctx, tx, shared && c.v2Path != "")
	if err != nil {
		return nil, nil, nil, err
	}
	if shared {
		return tx, tables, func() {}, nil
	}
	legacy, err := os.Stat(c.path)
	if err != nil || len(tables) > 0 {
		return nil, nil, nil, ErrUserStorage
	}
	info, err := os.Lstat(c.v2Path)
	if err != nil || !info.Mode().IsRegular() || os.SameFile(info, legacy) {
		return nil, nil, nil, ErrUserStorage
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(c.v2Path), RawQuery: "mode=rw&_txlock=immediate&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, nil, nil, ErrUserStorage
	}
	other, err := db.BeginTx(ctx, nil)
	if err != nil {
		db.Close()
		return nil, nil, nil, ErrUserStorage
	}
	closeDB := func() { other.Rollback(); db.Close() }
	tables, err = userTables(ctx, other, true)
	if err != nil {
		closeDB()
		return nil, nil, nil, err
	}
	return other, tables, closeDB, nil
}

func checkNoOwnerRows(ctx context.Context, tx *sql.Tx, tables []string, id int64) error {
	for _, table := range tables {
		var found bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+table+" WHERE user_id=?)", id).Scan(&found); err != nil {
			return ErrUserStorage
		}
		if found {
			return ErrUserOrphan
		}
	}
	return nil
}

func (c *Catalog) checkNewOwner(ctx context.Context, tx *sql.Tx, id int64) error {
	owners, tables, closeDB, err := c.ownerTx(ctx, tx)
	if err != nil {
		return err
	}
	defer closeDB()
	if err := checkNoOwnerRows(ctx, owners, tables, id); err != nil {
		return err
	}
	// AUTOINCREMENT normally prevents reuse. Also reject sequence rollback
	// while a prior account's feed tokens could still exist in memory.
	var stale bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_sessions WHERE user_id=?) OR EXISTS(SELECT 1 FROM online_detail_jobs WHERE owner_id=?) OR
 EXISTS(SELECT 1 FROM settings WHERE key=? AND CAST(value AS INTEGER)>=?)`, id, id, lastDeletedKey, id).Scan(&stale); err != nil || stale {
		return ErrUserStorage
	}
	return nil
}

func (c *Catalog) DeleteUser(ctx context.Context, id int64) error {
	return c.deleteUser(ctx, id, 0)
}

// DeleteUserAsAdmin rechecks the actor while holding the catalog writer lock.
// Two administrators cannot simultaneously delete one another.
func (c *Catalog) DeleteUserAsAdmin(ctx context.Context, id, actor int64) error {
	if actor <= 0 || actor == id {
		return ErrUserStorage
	}
	return c.deleteUser(ctx, id, actor)
}

func (c *Catalog) deleteUser(ctx context.Context, id, actor int64) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if actor != 0 {
		var allowed bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND role='admin' AND banned=0)", actor).Scan(&allowed); err != nil || !allowed {
			return ErrUserStorage
		}
	}
	var pending string
	err = tx.QueryRowContext(ctx, "SELECT COALESCE((SELECT value FROM settings WHERE key=?),'') FROM users WHERE id=?", deletionKey, id).Scan(&pending)
	if err != nil {
		return err
	}
	intent := fmt.Sprintf("%d:%s", id, c.v2Path)
	if pending != "" && pending != intent {
		return ErrDeletePending
	}
	owners, tables, closeDB, err := c.ownerTx(ctx, tx)
	if err != nil {
		return err
	}
	defer closeDB()
	if _, err = tx.ExecContext(ctx, "DELETE FROM admin_sessions WHERE user_id=?", id); err != nil {
		return err
	}
	var sessions bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM admin_sessions WHERE user_id=?)", id).Scan(&sessions); err != nil || sessions {
		return ErrUserStorage
	}
	for _, table := range tables {
		if _, err = owners.ExecContext(ctx, "DELETE FROM "+table+" WHERE user_id=?", id); err != nil {
			return ErrUserStorage
		}
	}
	if err := checkNoOwnerRows(ctx, owners, tables, id); err != nil {
		return ErrUserStorage
	}
	failure := ErrUserStorage
	if owners != tx {
		// Exercise catalog constraints before crossing the first commit boundary.
		if _, err = tx.ExecContext(ctx, "SAVEPOINT preflight"); err != nil {
			return err
		}
		if err = removeUser(ctx, tx, id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "ROLLBACK TO preflight; RELEASE preflight"); err != nil {
			return err
		}
		// WAL cannot commit two files atomically. Fence the account durably before
		// committing cleanup. Even a crash leaves a real owner and a retryable intent.
		if _, err = tx.ExecContext(ctx, "UPDATE users SET banned=1 WHERE id=?", id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO settings(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO NOTHING", deletionKey, intent, time.Now().UnixMilli()); err != nil {
			return err
		}
		var fenced bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users,settings WHERE users.id=? AND banned=1 AND settings.key=? AND settings.value=?)`, id, deletionKey, intent).Scan(&fenced); err != nil || !fenced {
			return ErrUserStorage
		}
		failure = ErrDeletePending
		if tx.Commit() != nil || owners.Commit() != nil {
			return ErrDeletePending
		}
		tx, err = c.db.BeginTx(ctx, nil)
		if err != nil {
			return ErrDeletePending
		}
		defer tx.Rollback()
		result, err := tx.ExecContext(ctx, "DELETE FROM settings WHERE key=? AND value=?", deletionKey, intent)
		if err != nil {
			return ErrDeletePending
		}
		n, err := result.RowsAffected()
		if err != nil || n != 1 {
			return ErrDeletePending
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at
 WHERE CAST(settings.value AS INTEGER)<CAST(excluded.value AS INTEGER)`, lastDeletedKey, id, time.Now().UnixMilli()); err != nil {
		return failure
	}
	if removeUser(ctx, tx, id) != nil || tx.Commit() != nil {
		return failure
	}
	return nil
}

func removeUser(ctx context.Context, tx *sql.Tx, id int64) error {
	result, err := tx.ExecContext(ctx, "DELETE FROM users WHERE id=?", id)
	if err != nil {
		return ErrUserStorage
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return ErrUserStorage
	}
	return nil
}
