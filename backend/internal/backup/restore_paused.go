package backup

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/nianzhibai/91/backend/internal/catalog"
	"github.com/nianzhibai/91/backend/internal/mediaimport"
)

// Imported active tasks have already been canceled. Only paused jobs retained
// from the target may carry a checkpoint across the upload directory switch.
func (m *Manager) preservePausedDownloads(ctx context.Context, database, merged string) error {
	db, err := sql.Open("sqlite", sqliteURI(database, "rw"))
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT id,source_payload FROM remote_upload_jobs WHERE state IN ('queued','downloading') AND stage='paused' AND source_kind='http' AND cancel_requested=0`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var reset []string
	for rows.Next() {
		var job catalog.RemoteUploadJob
		if err := rows.Scan(&job.ID, &job.SourcePayload); err != nil {
			return err
		}
		ok, err := m.copyPausedPrefix(ctx, merged, &job)
		if err != nil {
			return err
		}
		if !ok {
			reset = append(reset, job.ID)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range reset {
		if _, err := db.ExecContext(ctx, `UPDATE remote_upload_jobs SET source_payload='',bytes_downloaded=0,total_bytes=0,
 error_message='恢复时未找到可验证的断点，继续下载将从头开始' WHERE id=? AND stage='paused'`, id); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) copyPausedPrefix(ctx context.Context, merged string, job *catalog.RemoteUploadJob) (bool, error) {
	f, offset, digest := mediaimport.OpenPausedPrefix(filepath.Join(m.assetRoot, "uploads"), job)
	if f == nil {
		return false, nil
	}
	defer f.Close()
	available, err := m.availableBytes(merged)
	if err != nil {
		return false, err
	}
	if available-offset < m.appConfig.RemoteUpload.DiskReserveBytes {
		return false, ErrInsufficientSpace
	}
	// A hard link to the rollback tree would fail the downloader's single-link
	// check and let a subsequent append modify the rollback copy.
	target := filepath.Join(merged, filepath.Base(f.Name()))
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return false, err
	}
	hash := sha256.New()
	n, err := copyWithContext(ctx, io.MultiWriter(out, hash), io.LimitReader(f, offset), nil)
	if err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err != nil {
		return false, err
	}
	if closeErr != nil {
		return false, closeErr
	}
	if n != offset || fmt.Sprintf("%x", hash.Sum(nil)) != digest {
		return false, os.Remove(target)
	}
	return true, nil
}
