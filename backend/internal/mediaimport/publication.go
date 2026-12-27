package mediaimport

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/nianzhibai/91/backend/internal/catalog"
)

// A temporary hard link pins the original inode across a process exit. Its
// digest, persisted in temp_file, detects edits made through either link.
func publicationName(ctx context.Context, id, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	digest, err := fileDigest(ctx, f)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(".remote-%s-proof-%s.part", id, digest), nil
}

func fileDigest(ctx context.Context, f *os.File) (string, error) {
	hash := sha256.New()
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := f.Read(buf)
		hash.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func (m *Manager) linkPublication(ctx context.Context, id, path string) (string, error) {
	name, err := publicationName(ctx, id, path)
	if err != nil {
		return "", err
	}
	link, err := m.artifactPath(name)
	if err != nil {
		return "", err
	}
	if err := os.Link(path, link); err != nil {
		// Staging can be on a filesystem without hard-link support. In that
		// case keep ordinary publication but never infer ownership at restart.
		return "", nil
	}
	return name, nil
}

var errUnconfirmed = errors.New("无法确认已落盘文件的归属，已保留文件，请先核对。手动重试可能另存一份文件。")

// A candidate name was saved before Publish. It is never proof of ownership.
func (m *Manager) verifiedPublication(ctx context.Context, job *catalog.RemoteUploadJob, d UploadDestination) (*catalog.Video, error) {
	path, fileID, err := d.localTarget(ctx, job.FinalFile)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if d.DriveID != job.TargetDriveID || d.DirID != job.TargetDirID || !info.Mode().IsRegular() ||
		job.CompletedVideoID == "" || job.BytesDownloaded != info.Size() ||
		!strings.HasPrefix(job.TempFile, ".remote-"+job.ID+"-proof-") {
		return nil, errUnconfirmed
	}
	anchor, err := m.artifactPath(job.TempFile)
	if err != nil {
		return nil, errUnconfirmed
	}
	original, err := os.Lstat(anchor)
	if err != nil || !original.Mode().IsRegular() || !os.SameFile(original, info) {
		return nil, errUnconfirmed
	}
	name, err := publicationName(ctx, job.ID, anchor)
	if os.IsNotExist(err) {
		return nil, errUnconfirmed
	}
	if err != nil {
		return nil, err
	}
	if name != job.TempFile {
		return nil, errUnconfirmed
	}
	if _, err := m.catalog.FindVideoByDriveFileID(ctx, d.DriveID, fileID); err == nil {
		return nil, errUnconfirmed
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, current) || !info.ModTime().Equal(current.ModTime()) {
		return nil, errUnconfirmed
	}
	return &catalog.Video{
		ID:            job.CompletedVideoID,
		DriveID:       d.DriveID,
		FileID:        fileID,
		FileName:      job.FinalFile,
		Title:         job.ResolvedTitle,
		Size:          info.Size(),
		Ext:           strings.TrimPrefix(filepath.Ext(job.FinalFile), "."),
		PreviewStatus: "pending",
	}, nil
}

func (m *Manager) rollbackPublication(ctx context.Context, job *catalog.RemoteUploadJob, d UploadDestination) error {
	_, err := m.verifiedPublication(ctx, job, d)
	if errors.Is(err, errUnconfirmed) || os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return d.Remove(ctx, job.FinalFile)
}

func (m *Manager) recoverPublications(ctx context.Context) error {
	refs, err := m.catalog.ListInterruptedRemoteUploadArtifacts(ctx)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		if ref.FinalFile == "" {
			continue
		}
		job, err := m.catalog.GetRemoteUploadJob(ctx, ref.JobID)
		if err != nil {
			return err
		}
		if job.State != catalog.RemoteUploadSaving || job.SourceKind == "telegram" {
			continue
		}
		d, err := m.destinationForCleanup(ref)
		if err != nil {
			if err = m.catalog.FailRemoteUploadJob(ctx, job.ID, "下载保存位置不可用，请核对已落盘文件"); err != nil {
				return err
			}
			continue
		}
		if d.localTarget == nil {
			continue
		}
		if job.CancelRequested {
			if err := m.rollbackPublication(ctx, job, d); err != nil {
				return err
			}
			continue
		}
		video, err := m.verifiedPublication(ctx, job, d)
		if os.IsNotExist(err) {
			continue
		}
		if errors.Is(err, errUnconfirmed) {
			if err := m.catalog.FailRemoteUploadJob(ctx, job.ID, errUnconfirmed.Error()); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if err := m.commitVideo(ctx, job, video); err != nil {
			return err
		}
		m.notifyPublished(ctx, video)
	}
	return nil
}
