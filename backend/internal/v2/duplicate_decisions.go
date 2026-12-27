package v2

import (
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
)

// Decisions live outside .cache. Bind both stable item IDs to their exact
// bytes: a replacement cannot inherit a decision, even with the same name.
func decisionKey(a, b, left, right string) string {
	for _, digest := range []string{left, right} {
		if len(digest) != 64 {
			return ""
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return ""
		}
	}
	return duplicateKey(a + "\x00" + left + "\x00" + b + "\x00" + right)
}

func (d *duplicateIndex) privateDB(dir, name string) (*sql.DB, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, ErrAdminUnavailable
	}
	path := filepath.Join(dir, name)
	if _, err = os.Lstat(path); os.IsNotExist(err) {
		if !d.space(dir) {
			return nil, errDuplicateSpace
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		if err = f.Close(); err != nil {
			return nil, err
		}
	}
	info, err = os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, ErrAdminUnavailable
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=rw&_pragma=foreign_keys(1)&_pragma=busy_timeout(2000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func (d *duplicateIndex) openDecisions(index *sql.DB) error {
	db, err := d.privateDB(d.decisionDir, "reviews.sqlite")
	if err != nil {
		return err
	}
	if err = d.migrateDecisions(index, db); err != nil {
		db.Close()
		return err
	}
	d.decisions = db
	return nil
}

// An undo is a tombstone so restoring an older cache cannot resurrect a
// migrated mark. Legacy pairs lacking original full hashes cannot be rebound.
func (d *duplicateIndex) migrateDecisions(index, db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS decisions(key TEXT PRIMARY KEY,review TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS reviewed_pairs(key TEXT PRIMARY KEY REFERENCES decisions(key) ON DELETE CASCADE,a TEXT,b TEXT);
 CREATE INDEX IF NOT EXISTS reviewed_a ON reviewed_pairs(a);
 CREATE INDEX IF NOT EXISTS reviewed_b ON reviewed_pairs(b)`); err != nil {
		return err
	}
	var version int
	if err := index.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version >= 1 {
		return nil
	}
	rows, err := index.Query(`SELECT m.a,m.b,COALESCE(x.fullhash,''),COALESCE(y.fullhash,''),m.review
 FROM matches m JOIN samples x ON m.a=x.id JOIN samples y ON m.b=y.id WHERE m.review IN ('confirm','ignore')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for rows.Next() {
		var a, b, left, right, review string
		if err = rows.Scan(&a, &b, &left, &right, &review); err != nil {
			return err
		}
		if key := decisionKey(a, b, left, right); key != "" {
			if !d.space(d.decisionDir) {
				return errDuplicateSpace
			}
			if _, err = tx.Exec("INSERT OR IGNORE INTO decisions VALUES(?,?)", key, review); err != nil {
				return err
			}
			if _, err = tx.Exec("INSERT OR IGNORE INTO reviewed_pairs VALUES(?,?,?)", key, a, b); err != nil {
				return err
			}
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	_, err = index.Exec("PRAGMA user_version=1")
	return err
}
