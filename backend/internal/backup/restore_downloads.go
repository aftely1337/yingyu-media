package backup

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/nianzhibai/91/backend/internal/catalog"
	"github.com/nianzhibai/91/backend/internal/drives"
	"github.com/nianzhibai/91/backend/internal/drives/localstorage"
	"github.com/nianzhibai/91/backend/internal/drives/localupload"
	"github.com/nianzhibai/91/backend/internal/mediaimport"
	"github.com/nianzhibai/91/backend/internal/v2"
)

var ErrDownloadDependency = errors.New("恢复已停止，无法核验新版下载视频的原任务、文件或授权。请在源端同时备份新版媒体库、用户信息和上传存储，本地盘还需选择本地存储。请检查原管理员、同名文件冲突及授权目录映射，或在原实例恢复。")

// Older selective archives dropped the job before recording provenance. Only
// the download center's generated ticket name in local ingest is ambiguous.
var ticketName = regexp.MustCompile(`^授权视频-[A-Z2-7]{10}(-[a-f0-9]{8})?\.[a-zA-Z0-9]+$`)

func downloadProof(id, identity string) string {
	_, portable, ok := strings.Cut(identity, ":")
	if !ok {
		portable = identity
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(id+"\x00"+portable)))
}

// Capture only opaque commitments before upload jobs are filtered out.
func snapshotDownloadProofs(ctx context.Context, catalogPath, library string) (map[string]string, error) {
	db, err := sql.Open("sqlite", sqliteURI(catalogPath, "ro"))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, "ATTACH DATABASE ? AS library", sqliteURI(library, "ro")); err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT i.item_id,i.path,j.id,j.media_identity FROM remote_upload_jobs j
 JOIN videos v ON v.id=j.completed_video_id JOIN library.v2_work_items i ON i.file_name=v.file_name
 WHERE j.media_publish=1 AND j.source_kind='http' AND j.state='completed' AND i.phase='local-ingest-v1' AND i.media_type='video'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	proofs := make(map[string]string)
	for rows.Next() {
		var item, rel, id, identity string
		if err := rows.Scan(&item, &rel, &id, &identity); err != nil {
			return nil, err
		}
		if len(identity) == 64 || strings.HasSuffix(identity, ":"+rel) {
			proofs[item] = downloadProof(id, identity)
		}
	}
	return proofs, rows.Err()
}

// Inspect only snapshots while the target write barrier is held. Target files
// win upload collisions, so never verify the archive over a conflicting file.
func (m *Manager) checkRestoredDownloads(ctx context.Context, catalogPath, library, stageRoot string, manifest Manifest) error {
	db, err := sql.Open("sqlite", sqliteURI(catalogPath, "ro"))
	if err != nil {
		return err
	}
	defer db.Close()
	display, err := sql.Open("sqlite", sqliteURI(library, "ro"))
	if err != nil {
		return err
	}
	defer display.Close()
	rows, err := display.QueryContext(ctx, `SELECT item_id,path,size_bytes FROM v2_work_items WHERE phase='local-ingest-v1' AND media_type='video'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	matched := 0
	for rows.Next() {
		var item, rel string
		var size int64
		if err := rows.Scan(&item, &rel, &size); err != nil {
			return err
		}
		proof, marked := manifest.DownloadProofs[item]
		if marked {
			if len(proof) != 64 {
				return ErrDownloadDependency
			}
			matched++
		} else if !ticketName.MatchString(path.Base(rel)) {
			continue
		}
		if !m.downloadRestorable(ctx, db, library, stageRoot, manifest.Selection.UploadStorage, item, rel, size, proof) {
			return ErrDownloadDependency
		}
	}
	if matched != len(manifest.DownloadProofs) {
		return ErrDownloadDependency
	}
	return rows.Err()
}

func (m *Manager) downloadRestorable(ctx context.Context, db *sql.DB, library, stageRoot string, uploads bool, item, rel string, size int64, proof string) bool {
	var job catalog.RemoteUploadJob
	var video catalog.Video
	var user catalog.User
	err := db.QueryRowContext(ctx, `SELECT j.id,j.media_choice,j.media_identity,j.target_drive_id,j.target_dir_id,v.id,v.file_id,v.file_name,v.size_bytes,u.username,u.created_at
 FROM remote_upload_jobs j JOIN videos v ON v.id=j.completed_video_id AND v.drive_id=j.target_drive_id
 JOIN users u ON u.id=j.media_actor AND u.role='admin' AND u.banned=0
 WHERE j.source_kind='http' AND j.state='completed' AND j.media_publish=1 AND j.stage IN ('library_ready','library_reauthorize')
 AND v.file_name=? AND v.hidden=0 AND v.size_bytes=?`, path.Base(rel), size).Scan(&job.ID, &job.MediaChoice, &job.MediaIdentity, &job.TargetDriveID, &job.TargetDirID, &video.ID, &video.FileID, &video.FileName, &video.Size, &user.Username, &user.CreatedAt)
	if err != nil || size <= 0 || (proof != "" && proof != downloadProof(job.ID, job.MediaIdentity)) {
		return false
	}
	var publisher drives.LocalFilePublisher
	if job.TargetDriveID == localupload.DriveID {
		publisher = localupload.New(filepath.Join(m.assetRoot, "uploads"))
	} else {
		var raw string
		var creds map[string]string
		if err := db.QueryRowContext(ctx, "SELECT credentials FROM drives WHERE id=? AND kind='localstorage'", job.TargetDriveID).Scan(&raw); err != nil || json.Unmarshal([]byte(raw), &creds) != nil {
			return false
		}
		publisher = localstorage.New(localstorage.Config{ID: job.TargetDriveID, RootPath: creds["path"], AllowUpload: strings.EqualFold(creds["allow_upload"], "true")})
	}
	target, id, err := publisher.PublicationTarget(ctx, job.TargetDirID, video.FileName)
	if err != nil || id != video.FileID {
		return false
	}
	original, err := v2.RestoreDownloadBinding(ctx, library, m.v2MediaRoot, m.appConfig.V2.IngestRoot, rel, item, target)
	if err != nil {
		return false
	}
	// Without an archive commitment or an included job, a matching name
	// alone cannot establish that another instance owns this publication.
	if !original && !uploads && proof == "" {
		return false
	}
	if _, err := os.Lstat(target); os.IsNotExist(err) && uploads && job.TargetDriveID == localupload.DriveID {
		target = filepath.Join(stageRoot, "payload", "uploads", video.FileName)
		original = false
	}
	return mediaimport.VerifyRestoredDownload(ctx, &job, &video, &user, rel, target, original)
}
