package v2

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path"
	"path/filepath"
)

// A reserved non-item ID holds just this one-file work independently of any
// administrator hides. Only explicit download approval may release it.
func (s *AdminStore) CheckDownloadBinding(ctx context.Context, root, rel, target string, play func(context.Context, string, string) error) (bool, error) {
	if s == nil || !safeIngestPath(rel) {
		return false, nil
	}
	file := ingestFile{Path: rel}
	if err := file.identify(); err != nil {
		return false, err
	}
	s.ingestMu.Lock()
	defer s.ingestMu.Unlock()
	err := s.db.QueryRowContext(ctx, `SELECT size_bytes,mtime_ns,dev,inode FROM v2_work_items
 WHERE path=? AND phase=? AND work_id=? AND item_id=? AND media_type='video'`, rel, ingestPhase, file.workID, file.itemID).Scan(&file.Size, &file.Modified, &file.Device, &file.Inode)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	valid := s.images != nil && play != nil && path.Dir(rel) == root && path.Base(rel) == filepath.Base(target)
	if valid {
		f, e := openApprovedFile(s.images.root, rel, file.Size, file.Modified, file.Device, file.Inode)
		valid = e == nil
		if valid {
			stat, e := f.Stat()
			f.Close()
			local, le := os.Lstat(target)
			valid = e == nil && le == nil && os.SameFile(stat, local)
		}
	}
	if valid {
		// Existing administrative holds stay independent of a file replacement.
		if err := requireVisibleVideoItem(ctx, s.db, file.workID, file.itemID); err != nil {
			return false, nil
		}
		if play(ctx, file.workID, file.itemID) == nil {
			return true, nil
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
	}
	_, err = s.db.ExecContext(ctx, `INSERT OR IGNORE INTO v2_admin_hidden(work_id,item_id,reason,hidden_at,hidden_by)
 VALUES(?,'!download','下载文件需要重新授权',datetime('now'),'system')`, file.workID)
	return false, err
}

func rebindDownload(ctx context.Context, tx *sql.Tx, file ingestFile) error {
	if err := ensureIngestWork(ctx, tx, file); err != nil {
		return err
	}
	// Keep both IDs and every dependent row. A missing or changed association
	// never becomes a new import, and a manual hide rolls back this release.
	if _, err := tx.ExecContext(ctx, `DELETE FROM v2_admin_hidden WHERE work_id=? AND item_id='!download'`, file.workID); err != nil {
		return err
	}
	if err := requireVisibleVideoItem(ctx, tx, file.workID, file.itemID); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE v2_work_items SET mtime_ns=?,dev=?,inode=?
 WHERE item_id=? AND work_id=? AND phase=? AND path=? AND file_name=? AND size_bytes=? AND media_type='video'
 AND (SELECT COUNT(*) FROM v2_work_items WHERE work_id=?)=1`, file.Modified, file.Device, file.Inode, file.itemID, file.workID, ingestPhase, file.Path, path.Base(file.Path), file.Size, file.workID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return ErrIngestStale
	}
	return nil
}

// RestoreDownloadBinding validates the staged item and authorized directory.
// A copied file can pass preflight with a portable proof, but still needs the
// original administrator's explicit approval before playback.
func RestoreDownloadBinding(ctx context.Context, dbPath, mediaRoot, root, rel, itemID, target string) (bool, error) {
	if !safeIngestPath(rel) || path.Dir(rel) != root || path.Base(rel) != filepath.Base(target) {
		return false, ErrIngestStale
	}
	file := ingestFile{Path: rel}
	if err := file.identify(); err != nil || file.itemID != itemID {
		return false, ErrIngestStale
	}
	s, err := openAdmin(dbPath, mediaRoot, false)
	if err != nil {
		return false, err
	}
	defer s.Close()
	if !s.DownloadDirMatches(ctx, root, filepath.Dir(target)) {
		return false, ErrIngestStale
	}
	blocked, err := ingestBlocked(ctx, s.db, root)
	if err != nil || blocked[ingestKey(rel)] {
		return false, ErrIngestStale
	}
	if err := s.db.QueryRowContext(ctx, `SELECT size_bytes,mtime_ns,dev,inode FROM v2_work_items
 WHERE path=? AND phase=? AND work_id=? AND item_id=? AND media_type='video' AND file_name=?
 AND (SELECT COUNT(*) FROM v2_work_items WHERE work_id=?)=1`, rel, ingestPhase, file.workID, itemID, path.Base(rel), file.workID).Scan(&file.Size, &file.Modified, &file.Device, &file.Inode); err != nil {
		return false, err
	}
	f, err := openApprovedFile(s.images.root, rel, file.Size, file.Modified, file.Device, file.Inode)
	if err != nil {
		return false, nil
	}
	f.Close()
	return true, nil
}
