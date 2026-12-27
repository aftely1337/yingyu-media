package v2

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"
)

const (
	digestWindow      = 8
	timeWindow        = 16
	comparisonsPerRun = 768
	matchLimit        = 8192
)

// Each fingerprint receives at most two windows. LIMIT and the small fixed
// offsets apply to indexed keys before reading any potentially large frames.
const duplicateWindows = `
CREATE TABLE IF NOT EXISTS windows(id TEXT PRIMARY KEY REFERENCES samples(id) ON DELETE CASCADE,pending INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS window_state ON windows(pending);
CREATE TABLE IF NOT EXISTS stock(singleton INTEGER PRIMARY KEY, pairs INTEGER NOT NULL);
INSERT INTO stock SELECT 1,(SELECT COUNT(*) FROM matches) WHERE NOT EXISTS(SELECT 1 FROM stock);
CREATE TRIGGER IF NOT EXISTS match_added AFTER INSERT ON matches BEGIN UPDATE stock SET pairs=pairs+1; END;
CREATE TRIGGER IF NOT EXISTS match_removed AFTER DELETE ON matches BEGIN UPDATE stock SET pairs=pairs-1; END;`

// Called with d.mu held only before a run or after its last transaction.
func (d *duplicateIndex) coverage() error {
	err := d.db.QueryRow(`SELECT COUNT(*) FILTER(WHERE pending=1), COUNT(*) FILTER(WHERE pending=-1),
 COUNT(*) FILTER(WHERE pending IN (2,3)), COUNT(*) FILTER(WHERE pending=0), (SELECT pairs FROM stock) FROM windows`).Scan(&d.status.Pending, &d.status.Limited, &d.status.Blocked, &d.status.Legacy, &d.status.Pairs)
	d.status.Saturated = d.status.Pairs >= matchLimit
	return err
}

func (d *duplicateIndex) hasBudget() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.status.Compared+digestWindow+timeWindow <= comparisonsPerRun
}

// windows.pending: -1 exhausted, 0 ambiguous pre-upgrade completion, 1 second
// window due, 2/3 first/second window interrupted by capacity. Old versions
// wrote 0 for both exhaustion and saturation, even if slots were later freed.
type retryCursor struct {
	after        int64
	legacyBefore int64
}

// Reconcile all catalog removals before spending freed slots. Use indexed
// rowid seeks for each pass, rotating a partially completed row to the tail.
// Legacy completions are revisited newest first, once per unchanged sample.
func (s *AdminStore) retryWindow(ctx context.Context, root *os.Root, cursor *retryCursor) error {
	d := &s.duplicates
	var pairs int
	if err := d.db.QueryRowContext(ctx, "SELECT pairs FROM stock").Scan(&pairs); err != nil {
		return err
	}
	if pairs >= matchLimit {
		return sql.ErrNoRows
	}
	var id string
	var seq int64
	var state int
	err := d.db.QueryRowContext(ctx, `SELECT rowid,id,pending FROM windows WHERE pending=2 AND rowid>?1
 UNION ALL SELECT rowid,id,pending FROM windows WHERE pending=3 AND rowid>?1 ORDER BY rowid LIMIT 1`, cursor.after).Scan(&seq, &id, &state)
	if errors.Is(err, sql.ErrNoRows) {
		if cursor.legacyBefore == 0 {
			cursor.legacyBefore = 1<<63 - 1
		}
		err = d.db.QueryRowContext(ctx, `SELECT rowid,id,pending FROM windows WHERE pending=0 AND rowid<? ORDER BY rowid DESC LIMIT 1`, cursor.legacyBefore).Scan(&seq, &id, &state)
	}
	if err != nil {
		return err
	}
	row, err := s.duplicateSource(ctx, root, id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if row.stamp != "" {
		pass := 0
		if state == 3 {
			pass = 1
		}
		err = d.resumeWindow(ctx, id, row.stamp, pass, true)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	if state == 0 {
		cursor.legacyBefore = seq
	} else {
		cursor.after = seq
	}
	return nil
}

func (d *duplicateIndex) resumeWindow(ctx context.Context, id, stamp string, pass int, retry bool) error {
	if !d.hasBudget() {
		return errComparisonBudget
	}
	var meta, frames []byte
	if err := d.db.QueryRowContext(ctx, "SELECT metadata,frames FROM samples WHERE id=? AND stamp=?", id, stamp).Scan(&meta, &frames); err != nil {
		return err
	}
	sample, err := unpackDuplicate(meta, frames)
	if err != nil {
		return err
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return d.compareWindow(ctx, tx, stamp, &sample, pass, retry)
}

func (d *duplicateIndex) compareWindow(ctx context.Context, tx *sql.Tx, stamp string, sample *qualitySample, pass int, retry bool) error {
	var pairs int
	var queued bool
	if err := tx.QueryRowContext(ctx, `SELECT pairs, EXISTS(SELECT 1 FROM windows WHERE pending IN (2,3)) FROM stock`).Scan(&pairs, &queued); err != nil {
		return err
	}
	// A new arrival cannot take a slot from a waiting fingerprint.
	if pairs >= matchLimit || queued && !retry {
		return d.finishWindow(ctx, tx, sample.ItemID, 2+pass, 0)
	}
	var keys []string
	more := false
	collect := func(limit int, query string, args ...any) error {
		args = append(args, sample.ItemID, limit+1, pass*limit)
		rows, err := tx.QueryContext(ctx, query+" LIMIT ? OFFSET ?", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for n := 0; rows.Next(); n++ {
			if n == limit {
				more = true
				break
			}
			var id string
			if err = rows.Scan(&id); err != nil {
				return err
			}
			if !slices.Contains(keys, id) {
				keys = append(keys, id)
			}
		}
		return rows.Err()
	}
	// rowid is the tie-breaker in these two existing SQLite indexes.
	if err := collect(digestWindow, `SELECT id FROM samples INDEXED BY by_digest WHERE digest=? AND size=? AND id<>? ORDER BY rowid`, sample.Revision, sample.Size); err != nil {
		return err
	}
	if sample.frames != nil {
		if err := collect(timeWindow, `SELECT id FROM samples INDEXED BY by_time WHERE seconds BETWEEN ? AND ? AND id<>? ORDER BY seconds,rowid`, sample.Seconds-0.25, sample.Seconds+0.25); err != nil {
			return err
		}
	}
	count := 0
	for _, id := range keys {
		if pairs >= matchLimit {
			// Replay this bounded window idempotently after membership changes.
			return d.finishWindow(ctx, tx, sample.ItemID, 2+pass, count)
		}
		if !d.idle() {
			return context.Canceled
		}
		var otherStamp string
		var metadata, frames []byte
		if err := tx.QueryRowContext(ctx, "SELECT stamp,metadata,frames FROM samples WHERE id=?", id).Scan(&otherStamp, &metadata, &frames); err != nil {
			return err
		}
		other, err := unpackDuplicate(metadata, frames)
		if err != nil {
			return err
		}
		count++
		kind, evidence := compareQuality(sample, &other)
		if kind == "" {
			continue
		}
		a, b := sample.ItemID, id
		left, right := stamp, otherStamp
		if a > b {
			a, b = b, a
			left, right = right, left
		}
		token := duplicateKey(a + left + b + right)
		result, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO matches(token,a,b,kind,evidence) VALUES(?,?,?,?,?)", token, a, b, kind, evidence)
		if err != nil {
			return err
		}
		inserted, err := result.RowsAffected()
		if err != nil {
			return err
		}
		pairs += int(inserted)
	}
	state := -1
	if more && pass == 0 {
		state = 1
	}
	if !more {
		if _, err := tx.ExecContext(ctx, "DELETE FROM windows WHERE id=?", sample.ItemID); err != nil {
			return err
		}
		return d.commitWindow(tx, count)
	}
	return d.finishWindow(ctx, tx, sample.ItemID, state, count)
}

func (d *duplicateIndex) finishWindow(ctx context.Context, tx *sql.Tx, id string, state, count int) error {
	if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO windows VALUES(?,?)", id, state); err != nil {
		return err
	}
	return d.commitWindow(tx, count)
}

func (d *duplicateIndex) commitWindow(tx *sql.Tx, count int) error {
	if !d.space(d.dir) {
		return errDuplicateSpace
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	d.mu.Lock()
	d.status.Compared += count
	d.mu.Unlock()
	return nil
}
