//go:build linux || darwin

package v2

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// Use directory descriptors throughout. Never resolve a child against a
// pathname that could have been swapped between validation and open.
func ingestOpen(parent *os.File, name string, directory bool) (*os.File, error) {
	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if directory {
		flags |= unix.O_DIRECTORY
	}
	fd, err := unix.Openat(int(parent.Fd()), name, flags, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func openApprovedFile(root *os.Root, rel string, size, modified, dev, inode int64) (*os.File, error) {
	file, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	parts := strings.Split(rel, "/")
	for i, name := range parts {
		next, err := ingestOpen(file, name, i < len(parts)-1)
		file.Close()
		if err != nil {
			return nil, err
		}
		file = next
	}
	stat, err := file.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() != size || stat.ModTime().UnixNano() != modified {
		file.Close()
		return nil, ErrIngestStale
	}
	sys := stat.Sys().(*syscall.Stat_t)
	if sys.Nlink != 1 || int64(sys.Dev) != dev || int64(sys.Ino) != inode {
		file.Close()
		return nil, ErrIngestStale
	}
	return file, nil
}

func (s *AdminStore) openIngestDirectory(dir string, blocked map[string]bool) (*os.File, error) {
	if !filepath.IsAbs(s.mediaRoot) || s.mediaRoot == "/" {
		return nil, ErrIngestUnavailable
	}
	canonical, err := filepath.EvalSymlinks(s.mediaRoot)
	expected := s.mediaRoot
	// macOS exposes its temporary directories through these system aliases.
	if runtime.GOOS == "darwin" && (strings.HasPrefix(expected, "/var/") || strings.HasPrefix(expected, "/tmp/")) {
		expected = "/private" + expected
	}
	checkPath := s.mediaRoot
	if runtime.GOOS == "darwin" && (strings.HasPrefix(checkPath, "/private/var/") || strings.HasPrefix(checkPath, "/private/tmp/")) {
		checkPath = strings.TrimPrefix(checkPath, "/private")
	}
	if err != nil || canonical != expected || !safeIngestPath(strings.TrimPrefix(checkPath, "/")) {
		return nil, ErrIngestUnavailable
	}
	info, err := os.Lstat(s.mediaRoot)
	if err != nil || !info.IsDir() {
		return nil, ErrIngestUnavailable
	}
	root, err := s.images.root.Open(".")
	if err != nil {
		return nil, err
	}
	current, err := root.Stat()
	if err != nil || !os.SameFile(info, current) {
		root.Close()
		return nil, ErrIngestUnavailable
	}
	prefix := ""
	for _, part := range strings.Split(dir, "/") {
		prefix = path.Join(prefix, part)
		if blocked[ingestKey(prefix)] {
			root.Close()
			return nil, ErrInvalidParam
		}
		next, err := ingestOpen(root, part, true)
		root.Close()
		if err != nil {
			return nil, err
		}
		root = next
	}
	return root, nil
}

func (s *AdminStore) scanIngest(ctx context.Context, dir string, list bool, blocked map[string]bool, result *IngestResult) ([]ingestFile, error) {
	root, err := s.openIngestDirectory(dir, blocked)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var files []ingestFile
	var walk func(*os.File, string, int) error
	walk = func(folder *os.File, rel string, depth int) error {
		if depth > 24 {
			return ErrIngestLimit
		}
		for {
			entries, err := folder.ReadDir(128)
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			for _, entry := range entries {
				if err := ctx.Err(); err != nil {
					return err
				}
				result.Scanned++
				if result.Scanned > 20000 {
					return ErrIngestLimit
				}
				name := entry.Name()
				target := path.Join(rel, name)
				if !safeIngestPath(target) || blocked[ingestKey(target)] || entry.Type()&os.ModeSymlink != 0 {
					result.Skipped++
					continue
				}
				if entry.IsDir() {
					if list {
						result.Directories = append(result.Directories, name)
						continue
					}
					child, err := ingestOpen(folder, name, true)
					if err != nil {
						return err
					}
					err = walk(child, target, depth+1)
					child.Close()
					if err != nil {
						return err
					}
					continue
				}
				if list {
					continue
				}
				media := ClassifyMediaType(name)
				ext := strings.ToLower(path.Ext(name))
				supportedImage := media == "image" && slices.Contains([]string{".jpg", ".jpeg", ".jfif", ".gif", ".png", ".webp"}, ext)
				supportedVideo := media == "video" && ext != ".strm"
				if !entry.Type().IsRegular() || (!supportedImage && !supportedVideo) {
					result.Skipped++
					continue
				}
				file, err := ingestOpen(folder, name, false)
				if err != nil {
					return err
				}
				stat, err := file.Stat()
				file.Close()
				if err != nil {
					return err
				}
				sys := stat.Sys().(*syscall.Stat_t)
				if !stat.Mode().IsRegular() || stat.Size() <= 0 || sys.Nlink != 1 {
					result.Skipped++
					continue
				}
				files = append(files, ingestFile{Path: target, Size: stat.Size(), Modified: stat.ModTime().UnixNano(), Device: int64(sys.Dev), Inode: int64(sys.Ino)})
				if len(files) > 2000 {
					return ErrIngestLimit
				}
			}
		}
	}
	if err := walk(root, dir, 0); err != nil {
		return nil, err
	}
	slices.Sort(result.Directories)
	slices.SortFunc(files, func(a, b ingestFile) int { return strings.Compare(a.Path, b.Path) })
	return files, nil
}

// IngestDownload admits exactly one publication. The authorized directory
// may be a read-only bind mount of uploads, but must expose the same inode.
func (s *AdminStore) IngestDownload(ctx context.Context, root, target string, verify func(*os.File) error) (string, string, error) {
	return s.AdmitDownload(ctx, root, target, false, verify)
}

func (s *AdminStore) AdmitDownload(ctx context.Context, root, target string, rebind bool, verify func(*os.File) error) (string, string, error) {
	if s == nil || s.images == nil || !safeIngestPath(root) || !filepath.IsAbs(target) || verify == nil {
		return "", "", ErrIngestUnavailable
	}
	name := filepath.Base(target)
	rel := path.Join(root, name)
	if !safeIngestPath(rel) || ClassifyMediaType(name) != "video" || strings.EqualFold(path.Ext(name), ".strm") {
		return "", "", ErrInvalidParam
	}
	if !s.ingestMu.TryLock() {
		return "", "", ErrIngestBusy
	}
	defer s.ingestMu.Unlock()
	if !s.ingestScan.TryLock() {
		return "", "", ErrIngestBusy
	}
	defer s.ingestScan.Unlock()
	blocked, err := ingestBlocked(ctx, s.db, root)
	if err != nil {
		return "", "", err
	}
	if blocked[ingestKey(rel)] {
		return "", "", ErrIngestStale
	}
	dir, err := s.openIngestDirectory(root, blocked)
	if err != nil {
		return "", "", err
	}
	defer dir.Close()
	f, err := ingestOpen(dir, name, false)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return "", "", ErrIngestStale
	}
	sys := info.Sys().(*syscall.Stat_t)
	original, err := os.Lstat(target)
	if err != nil || sys.Nlink != 1 || !os.SameFile(info, original) {
		return "", "", ErrIngestStale
	}
	directory, err := dir.Stat()
	if err != nil {
		return "", "", err
	}
	publicationDir, err := os.Lstat(filepath.Dir(target))
	if err != nil || !publicationDir.IsDir() || !os.SameFile(directory, publicationDir) {
		return "", "", ErrIngestStale
	}
	if err := verify(f); err != nil {
		return "", "", err
	}
	file := ingestFile{Path: rel, Size: info.Size(), Modified: info.ModTime().UnixNano(), Device: int64(sys.Dev), Inode: int64(sys.Ino)}
	if err := file.identify(); err != nil {
		return "", "", err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()
	blocked, err = ingestBlocked(ctx, tx, root)
	if err != nil {
		return "", "", err
	}
	for part := rel; part != "."; part = path.Dir(part) {
		if blocked[ingestKey(part)] {
			return "", "", ErrIngestStale
		}
	}
	var result IngestResult
	if err := result.plan(ctx, tx, file); err != nil {
		return "", "", err
	}
	switch {
	case rebind:
		if result.Updated+result.Unchanged != 1 {
			return "", "", ErrIngestStale
		}
		if err := rebindDownload(ctx, tx, file); err != nil {
			return "", "", err
		}
	case result.Added == 1:
		if err := applyIngest(ctx, tx, result.Changes); err != nil {
			return "", "", err
		}
	case result.Unchanged == 1:
		if err := ensureIngestWork(ctx, tx, file); err != nil {
			return "", "", err
		}
	default:
		return "", "", ErrIngestStale
	}
	if err := requireVisibleVideoItem(ctx, tx, file.workID, file.itemID); err != nil {
		return "", "", err
	}
	current, err := openApprovedFile(s.images.root, rel, file.Size, file.Modified, file.Device, file.Inode)
	if err != nil {
		return "", "", err
	}
	current.Close()
	latest, err := os.Lstat(target)
	if err != nil || !os.SameFile(info, latest) {
		return "", "", ErrIngestStale
	}
	if err := tx.Commit(); err != nil {
		return "", "", err
	}
	return file.workID, file.itemID, nil
}

// Compare directory descriptors without writing a test file or listing the mount.
func (s *AdminStore) DownloadDirMatches(ctx context.Context, root, target string) bool {
	if s == nil || s.images == nil || !safeIngestPath(root) {
		return false
	}
	blocked, err := ingestBlocked(ctx, s.db, root)
	if err != nil {
		return false
	}
	dir, err := s.openIngestDirectory(root, blocked)
	if err != nil {
		return false
	}
	defer dir.Close()
	approved, err := dir.Stat()
	if err != nil {
		return false
	}
	actual, err := os.Lstat(target)
	return err == nil && actual.IsDir() && os.SameFile(approved, actual)
}
