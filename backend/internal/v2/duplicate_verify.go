package v2

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// Strong identity is required for automatic candidates and prior decisions.
// Checkpoint each verified file and yield between MiB reads.
func (s *AdminStore) verifyDuplicates(ctx context.Context, root *os.Root) string {
	d := &s.duplicates
	after := ""
	for {
		var id, stamp string
		var size int64
		var candidate bool
		err := d.db.QueryRowContext(ctx, `SELECT id,stamp,size,EXISTS(SELECT 1 FROM matches WHERE a=s.id OR b=s.id)
 FROM samples s WHERE id>? AND fullhash IS NULL ORDER BY id LIMIT 1`, after).Scan(&id, &stamp, &size, &candidate)
		if ctx.Err() != nil {
			return "paused"
		}
		if errors.Is(err, sql.ErrNoRows) {
			return "done"
		}
		if err != nil {
			return "error"
		}
		after = id
		if !candidate {
			var marked bool
			if err = d.decisions.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM reviewed_pairs WHERE a=? OR b=?)", id, id).Scan(&marked); err != nil {
				return "error"
			}
			if !marked {
				continue
			}
		}
		row, err := s.duplicateSource(ctx, root, id)
		if err != nil || row.stamp != stamp {
			continue
		}
		hash, err := d.hashDuplicate(ctx, root, row, size)
		if ctx.Err() != nil {
			return "paused"
		}
		if err != nil {
			d.mu.Lock()
			d.status.Offline++
			d.mu.Unlock()
			continue
		}
		current, err := s.duplicateSource(ctx, root, id)
		if err != nil || current.stamp != stamp {
			continue
		}
		if !d.space(d.dir) {
			return "space"
		}
		if _, err = d.db.ExecContext(ctx, "UPDATE samples SET fullhash=? WHERE id=? AND stamp=?", hash, id, stamp); err != nil {
			if ctx.Err() != nil {
				return "paused"
			}
			return "error"
		}
	}
}

func (d *duplicateIndex) hashDuplicate(ctx context.Context, root *os.Root, row duplicateSource, size int64) (string, error) {
	file, err := row.open(root)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !os.SameFile(info, row.info) || !info.Mode().IsRegular() || info.Size() != size {
		return "", ErrAdminConflict
	}
	digest := sha256.New()
	buf := make([]byte, 1<<20)
	for remaining := size; remaining > 0; {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(65 * time.Millisecond):
		}
		idle := d.idle()
		d.mu.Lock()
		if idle {
			d.status.State = "verifying"
		} else {
			d.status.State = "playback"
		}
		d.mu.Unlock()
		if !idle {
			continue
		}
		n, err := io.ReadFull(file, buf[:min(remaining, int64(len(buf)))])
		if err != nil {
			return "", err
		}
		digest.Write(buf[:n])
		remaining -= int64(n)
		d.mu.Lock()
		d.status.Read += int64(n)
		d.mu.Unlock()
	}
	return fmt.Sprintf("%x", digest.Sum(nil)), nil
}
