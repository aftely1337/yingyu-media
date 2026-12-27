package backup

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"math"
	"path/filepath"
	"strings"

	"github.com/nianzhibai/91/backend/internal/catalog"
	"golang.org/x/crypto/bcrypt"
)

var ErrAccountConflict = errors.New("账号身份冲突或无法核实，已停止恢复。请保留两边数据，核对原账号名称、角色和备份来源。仅本地编号重复可自动分配新号。")

type restoreAccount struct {
	id, created               int64
	name, role, uid, verifier string
}

// The verifier is only used to establish continuity for old archives without
// account_uid. Never include account fields in errors or progress events.
func readRestoreAccounts(ctx context.Context, tx *sql.Tx, schema string) ([]restoreAccount, error) {
	var hasUID bool
	var columns int
	if err := tx.QueryRowContext(ctx, "SELECT count(*),coalesce(max(name='account_uid'),0) FROM pragma_table_info('users',?)", schema).Scan(&columns, &hasUID); err != nil || (hasUID && columns != 7) || (!hasUID && columns != 6) {
		return nil, ErrAccountConflict
	}
	uid := "''"
	if hasUID {
		uid = "account_uid"
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,created_at,username,role,"+uid+",password FROM "+schema+".users ORDER BY id")
	if err != nil {
		return nil, ErrAccountConflict
	}
	defer rows.Close()
	var result []restoreAccount
	names := map[string]bool{}
	uids := map[string]bool{}
	for rows.Next() {
		var a restoreAccount
		if err := rows.Scan(&a.id, &a.created, &a.name, &a.role, &a.uid, &a.verifier); err != nil {
			return nil, ErrAccountConflict
		}
		key := strings.ToLower(a.name)
		if a.id <= 0 || a.created <= 0 || strings.TrimSpace(a.name) == "" || a.verifier == "" || (a.role != "admin" && a.role != "user") || names[key] {
			return nil, ErrAccountConflict
		}
		if hasUID {
			raw, err := hex.DecodeString(a.uid)
			if err != nil || len(raw) != 16 || a.uid == strings.Repeat("0", 32) || strings.ToLower(a.uid) != a.uid || uids[a.uid] {
				return nil, ErrAccountConflict
			}
			uids[a.uid] = true
		}
		names[key] = true
		result = append(result, a)
	}
	if rows.Err() != nil {
		return nil, ErrAccountConflict
	}
	return result, nil
}

func (a restoreAccount) matches(target restoreAccount) bool {
	if a.name != target.name || a.created != target.created || a.role != target.role {
		return false
	}
	if a.uid != "" {
		return a.uid == target.uid
	}
	// Legacy accounts must share the complete original salted verifier and
	// creation metadata. Equal plaintext passwords generate independent salts.
	return a.validLegacyVerifier() && a.verifier == target.verifier
}

func (a restoreAccount) validLegacyVerifier() bool {
	_, err := bcrypt.Cost([]byte(a.verifier))
	return err == nil && len(a.verifier) == 60
}

type accountMapping struct {
	source, target int64
	create         bool
}

// Check every account, including owners with no source rows: replacing their
// empty scope would otherwise silently clear a live user's private records.
func planAccountRestore(ctx context.Context, tx *sql.Tx) ([]accountMapping, error) {
	source, err := readRestoreAccounts(ctx, tx, "backup_source")
	if err != nil {
		return nil, err
	}
	target, err := readRestoreAccounts(ctx, tx, "main")
	if err != nil {
		return nil, err
	}
	// Numeric IDs only bound allocation. They cannot identify an account
	// across installations, including on a repeat restore.
	verifiers := map[string]bool{}
	byName := map[string]restoreAccount{}
	byUID := map[string]restoreAccount{}
	var next int64
	if err := tx.QueryRowContext(ctx, `SELECT max(COALESCE((SELECT seq FROM main.sqlite_sequence WHERE name='users'),0),
 COALESCE((SELECT CAST(value AS INTEGER) FROM main.settings WHERE key='auth.max_deleted_user_id'),0),
 COALESCE((SELECT max(owner_id) FROM main.online_detail_jobs),0))`).Scan(&next); err != nil {
		return nil, ErrAccountConflict
	}
	for _, a := range target {
		verifiers[a.verifier] = true
		byName[strings.ToLower(a.name)] = a
		byUID[a.uid] = a
		next = max(next, a.id)
	}
	for _, a := range source {
		next = max(next, a.id)
	}
	var plan []accountMapping
	for _, a := range source {
		if t, found := byUID[a.uid]; a.uid != "" && found && !a.matches(t) {
			return nil, ErrAccountConflict
		}
		t, found := byName[strings.ToLower(a.name)]
		if found {
			if !a.matches(t) {
				return nil, ErrAccountConflict
			}
			plan = append(plan, accountMapping{a.id, t.id, false})
		} else {
			// For a legacy account, a shared salted verifier under another
			// name makes the purportedly independent identity ambiguous.
			if a.uid == "" {
				if !a.validLegacyVerifier() || verifiers[a.verifier] {
					return nil, ErrAccountConflict
				}
				verifiers[a.verifier] = true
			}
			if next == math.MaxInt64 {
				return nil, ErrAccountConflict
			}
			next++
			plan = append(plan, accountMapping{a.id, next, true})
		}
	}
	return plan, nil
}

func preflightAccounts(ctx context.Context, source, target string) error {
	db, err := sql.Open("sqlite", sqliteURI(target, "ro")+"&_pragma=trusted_schema(OFF)")
	if err != nil {
		return ErrAccountConflict
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, "ATTACH DATABASE ? AS backup_source", sqliteURI(source, "ro")); err != nil {
		return ErrAccountConflict
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return ErrAccountConflict
	}
	defer tx.Rollback()
	_, err = planAccountRestore(ctx, tx)
	return err
}

func importAccounts(ctx context.Context, tx *sql.Tx, owners map[int64]int64) error {
	plan, err := planAccountRestore(ctx, tx)
	if err != nil {
		return err
	}
	var hasUID bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_table_info('users','backup_source') WHERE name='account_uid')").Scan(&hasUID); err != nil {
		return ErrAccountConflict
	}
	uid := "lower(hex(randomblob(16)))"
	if hasUID {
		uid = "account_uid"
	}
	for _, entry := range plan {
		if entry.create {
			res, err := tx.ExecContext(ctx, `INSERT INTO main.users(id,username,password,role,banned,created_at,account_uid)
 SELECT ?,username,password,role,banned,created_at,`+uid+` FROM backup_source.users WHERE id=?`, entry.target, entry.source)
			if err != nil {
				return ErrAccountConflict
			}
			if n, err := res.RowsAffected(); err != nil || n != 1 {
				return ErrAccountConflict
			}
		}
		if owners != nil {
			owners[entry.source] = entry.target
		}
	}
	return nil
}

// Reopening a staged restore can happen after a service outage. Compare the
// original safety snapshot to the live accounts before the first rename. Once
// renames have started, the recovery journal owns the file set (including WAL).
func checkAccountSwitch(marker restoreMarker) error {
	if marker.State != "pending" || marker.Report.Manifest.Selection == nil || !marker.Report.Manifest.Selection.UserInfo {
		return nil
	}
	if !marker.AccountsChecked {
		return ErrAccountConflict
	}
	var target string
	for _, op := range marker.Operations {
		if op.State != "pending" {
			return nil
		}
		if op.Name == "database" {
			target = op.Target
		}
	}
	if target == "" {
		return ErrAccountConflict
	}
	previous := filepath.Join(marker.DataRoot, "backups", ".before-restore-"+filepath.Base(marker.StageRoot), "database.sqlite")
	db, err := sql.Open("sqlite", sqliteURI(target, "ro")+"&_pragma=trusted_schema(OFF)")
	if err != nil {
		return ErrAccountConflict
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("ATTACH DATABASE ? AS previous", sqliteURI(previous, "ro")); err != nil {
		return ErrAccountConflict
	}
	if err := catalog.CheckDeletion(context.Background(), db); err != nil {
		return err
	}
	var changed bool
	if err = db.QueryRow(`SELECT EXISTS(SELECT username COLLATE BINARY,* FROM main.users EXCEPT SELECT username COLLATE BINARY,* FROM previous.users)
 OR EXISTS(SELECT username COLLATE BINARY,* FROM previous.users EXCEPT SELECT username COLLATE BINARY,* FROM main.users)
 OR (SELECT seq FROM main.sqlite_sequence WHERE name='users') IS NOT (SELECT seq FROM previous.sqlite_sequence WHERE name='users')`).Scan(&changed); err != nil || changed {
		return ErrAccountConflict
	}
	return nil
}

// Use the verified account plan for both private records and download approvals.
func createRestoreUserMap(ctx context.Context, tx *sql.Tx, owners map[int64]int64) error {
	if _, err := tx.ExecContext(ctx, "CREATE TEMP TABLE user_map (old_id INTEGER PRIMARY KEY,new_id INTEGER NOT NULL UNIQUE)"); err != nil {
		return err
	}
	for oldID, newID := range owners {
		if _, err := tx.ExecContext(ctx, "INSERT INTO user_map VALUES(?,?)", oldID, newID); err != nil {
			return ErrAccountConflict
		}
	}
	return nil
}
