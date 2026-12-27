package mediaimport

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/nianzhibai/91/backend/internal/catalog"
)

// The library opens the exact authorized path via its own root descriptor.
// Validate that descriptor against the local publication before indexing it.
type DownloadIngest func(context.Context, string, bool, func(*os.File) error) error

const errPending = taskError("文件已下载，新版入库待完成。请检查账号、文件和授权入库目录后重试。")

func (m *Manager) publishedTarget(ctx context.Context, job *catalog.RemoteUploadJob, video *catalog.Video) (string, error) {
	if video.Hidden || video.DriveID != job.TargetDriveID || video.FileName == "" || filepath.Base(video.FileName) != video.FileName {
		return "", errPending
	}
	d, err := m.destinationForJob(ctx, job)
	if err != nil || d.localTarget == nil || d.DriveID != job.TargetDriveID || d.DirID != job.TargetDirID {
		return "", errPending
	}
	target, fileID, err := d.localTarget(ctx, video.FileName)
	if err != nil || fileID != video.FileID {
		return "", errPending
	}
	return filepath.Abs(target)
}

func downloadIdentity(target string, info os.FileInfo, digest string) string {
	inode := publishedInode(info)
	if inode == "" || !info.Mode().IsRegular() {
		return ""
	}
	value := fmt.Sprintf("%s\x00%s\x00%d\x00%d\x00%s", target, inode, info.Size(), info.ModTime().UnixNano(), digest)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(value)))
}

func (m *Manager) publicationIdentity(ctx context.Context, job *catalog.RemoteUploadJob, video *catalog.Video) string {
	target, err := m.publishedTarget(ctx, job, video)
	if err != nil {
		return ""
	}
	info, err := os.Lstat(target)
	if err != nil || info.Size() != video.Size {
		return ""
	}
	digest, ok := strings.CutPrefix(job.TempFile, ".remote-"+job.ID+"-proof-")
	if !ok {
		return ""
	}
	digest = strings.TrimSuffix(digest, ".part")
	if len(digest) != 64 {
		return ""
	}
	return downloadIdentity(target, info, digest)
}

func (m *Manager) libraryAvailable(ctx context.Context) bool {
	d, err := m.defaultDestination(ctx)
	if err != nil || d.localTarget == nil {
		return false
	}
	target, _, err := d.localTarget(ctx, "download-check.mp4")
	if err != nil {
		return false
	}
	return m.checkDownloadDir(ctx, filepath.Dir(target))
}

// The original inode-bound proof is mandatory for the first admission.
// Only after verifying it can we issue a portable commitment binding the
// complete digest to this job, account, local publication and V2 relative path.
func portableProof(job *catalog.RemoteUploadJob, video *catalog.Video, user *catalog.User, rel, digest string) string {
	fields := []string{"download-v1", job.ID, job.MediaChoice, job.TargetDriveID, job.TargetDirID, video.ID, video.FileID, video.FileName, fmt.Sprint(video.Size), user.Username, fmt.Sprint(user.CreatedAt), rel, digest}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(fields, "\x00"))))
}

func (m *Manager) reconcileDownloads(ctx context.Context) error {
	jobs, err := m.catalog.LibraryDownloads(ctx)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		ready, err := m.bindingValid(ctx, job)
		if err != nil {
			return err
		}
		if !ready && job.Stage == "library_ready" {
			if err := m.catalog.RequireMediaApproval(ctx, job); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Manager) bindingValid(ctx context.Context, job *catalog.RemoteUploadJob) (bool, error) {
	if m.checkBinding == nil {
		return false, nil
	}
	_, rest, _ := strings.Cut(job.MediaIdentity, ":")
	_, rel, _ := strings.Cut(rest, ":")
	video, err := m.catalog.GetVideo(ctx, job.CompletedVideoID)
	var target string
	if err == nil {
		if rel == "" {
			rel = path.Join(m.ingestRoot, video.FileName)
		}
		if len(job.MediaIdentity) >= 64 && job.MediaActor > 0 {
			target, _ = m.publishedTarget(ctx, job, video)
		}
	}
	return m.checkBinding(ctx, rel, target)
}

func (m *Manager) DownloadReady(ctx context.Context, job *catalog.RemoteUploadJob) bool {
	ready, err := m.bindingValid(ctx, job)
	return err == nil && ready
}

func (m *Manager) IngestCompleted(ctx context.Context, id string, actor int64) error {
	return m.admitCompleted(ctx, id, actor, false)
}

func (m *Manager) ReauthorizeDownload(ctx context.Context, id string, actor int64) error {
	return m.admitCompleted(ctx, id, actor, true)
}

func (m *Manager) admitCompleted(ctx context.Context, id string, actor int64, rebind bool) error {
	job, err := m.catalog.GetRemoteUploadJob(ctx, id)
	if err != nil || actor <= 0 || actor != job.MediaActor || !job.MediaPublish || job.SourceKind != "http" || job.State != catalog.RemoteUploadCompleted {
		return catalog.ErrRemoteUploadInvalidTransition
	}
	owner, err := m.catalog.GetUserByID(ctx, actor)
	if err != nil || owner.Banned || owner.Role != "admin" {
		return errPending
	}
	if job.Stage == "library_ready" {
		if m.DownloadReady(ctx, job) {
			return nil
		}
		if !rebind {
			return errPending
		}
	} else if (rebind && job.Stage != "library_reauthorize") || (!rebind && job.Stage != "library_pending") {
		return errPending
	}
	if job.MediaIdentity == "" || m.ingestDownload == nil {
		return errPending
	}
	video, err := m.catalog.GetVideo(ctx, job.CompletedVideoID)
	if err != nil {
		return errPending
	}
	target, err := m.publishedTarget(ctx, job, video)
	if err != nil {
		return errPending
	}
	rel := path.Join(m.ingestRoot, video.FileName)
	original, rest, _ := strings.Cut(job.MediaIdentity, ":")
	expected, priorRel, _ := strings.Cut(rest, ":")
	if rebind && (len(original) != 64 || len(expected) != 64 || priorRel != rel) {
		return errPending
	}
	var proof string
	verify := func(f *os.File) error {
		info, err := f.Stat()
		if err != nil || !singleLink(f) || info.Size() != video.Size {
			return errPending
		}
		digest, err := fileDigest(ctx, f)
		if err != nil {
			return errPending
		}
		local := downloadIdentity(target, info, digest)
		if local == "" || (!rebind && local != original) {
			return errPending
		}
		current, err := m.catalog.GetVideo(ctx, video.ID)
		if err != nil || current.Hidden || current.FileID != video.FileID || current.DriveID != video.DriveID || current.FileName != video.FileName || current.Size != video.Size {
			return errPending
		}
		user, err := m.catalog.GetUserByID(ctx, actor)
		if err != nil || user.Banned || user.Role != "admin" {
			return errPending
		}
		portable := portableProof(job, video, user, rel, digest)
		if rebind && expected != portable {
			return errPending
		}
		proof = local + ":" + portable + ":" + rel
		return nil
	}
	if err := m.ingestDownload(ctx, target, rebind, verify); err != nil || proof == "" {
		return errPending
	}
	return m.catalog.MarkMediaIngested(ctx, id, actor, job.MediaIdentity, proof)
}

// VerifyRestoredDownload checks an existing commitment without issuing a new
// one. A legacy, inode-only commitment is usable only at its original binding.
func VerifyRestoredDownload(ctx context.Context, job *catalog.RemoteUploadJob, video *catalog.Video, user *catalog.User, rel, target string, originalBinding bool) bool {
	before, err := os.Lstat(target)
	if err != nil || !before.Mode().IsRegular() || before.Size() != video.Size {
		return false
	}
	f, err := os.Open(target)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) || !singleLink(f) {
		return false
	}
	digest, err := fileDigest(ctx, f)
	if err != nil {
		return false
	}
	after, err := os.Lstat(target)
	if err != nil || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) || info.Size() != after.Size() {
		return false
	}
	local, rest, portable := strings.Cut(job.MediaIdentity, ":")
	if len(local) != 64 {
		return false
	}
	if !portable {
		return originalBinding && local == downloadIdentity(target, info, digest)
	}
	return rest == portableProof(job, video, user, rel, digest)+":"+rel
}
