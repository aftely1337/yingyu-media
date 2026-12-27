package v2

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

var (
	ErrIngestUnavailable = errors.New("请检查只读媒体挂载和 v2.ingest_root。隔离模式仅允许 v2-ingest-test 测试目录")
	ErrIngestLimit       = errors.New("目录过大或层级过深，请选择更小的子目录")
	ErrIngestStale       = errors.New("试扫已过期、清单有变化或缺少授权，请重新试扫并确认")
	ErrIngestBusy        = errors.New("正在执行目录入库或后台扫描，请稍后重试")
)

const ingestPhase = "local-ingest-v1"

type IngestRequest struct {
	Action        string            `json:"action"`
	Directory     string            `json:"directory"`
	Token         string            `json:"token"`
	Approve       bool              `json:"approve"`
	ReviewFolders bool              `json:"reviewFolders,omitempty"`
	FolderLabels  map[string]string `json:"folderLabels,omitempty"`
}

type IngestFolder struct {
	Directory string `json:"directory"`
	Videos    int    `json:"videos"`
	Published int    `json:"published"`
}

type IngestResult struct {
	Folders      []IngestFolder `json:"folders,omitempty"`
	LabelChanges int            `json:"labelChanges"`
	videos       []ingestFile
	Root         string       `json:"root"`
	Directories  []string     `json:"directories,omitempty"`
	Scanned      int          `json:"scanned"`
	Skipped      int          `json:"skipped"`
	Unchanged    int          `json:"unchanged"`
	Added        int          `json:"added"`
	Updated      int          `json:"updated"`
	Changes      []ingestFile `json:"changes,omitempty"`
	Token        string       `json:"token,omitempty"`
}

type ingestFile struct {
	Path                                 string `json:"path"`
	Size                                 int64  `json:"size"`
	Category                             string `json:"category"`
	Update                               bool   `json:"update"`
	Modified                             int64  `json:"-"`
	Device                               int64  `json:"-"`
	Inode                                int64  `json:"-"`
	workID, itemID, target, publicFolder string
}

type ingestPreview struct {
	token, dir, actor string
	expires           time.Time
	changes           []ingestFile
	videos            []ingestFile
}

var deniedIngestName = regexp.MustCompile(`(?i)(^|[ ._-])(bt|restricted|pending|unknown|private|secret|secrets|system|backup|backups|config|credentials|cache|generated|thumbnails?|recycle|trash|lost\+found|proc|sys|etc|dev|root|ssh|keys|quarantine|excluded|sensitive|passwords?)([ ._-]|$)|受限|待审|待确认|敏感|隔离|回收站|私密|未知|禁止|备份`)

func ingestKey(rel string) string { return strings.ToLower(norm.NFC.String(rel)) }

func safeIngestPath(rel string) bool {
	if len(rel) > 2048 || strings.Count(rel, "/") > 64 || ValidateRelPath(rel) != nil || ValidateRelPath(norm.NFKC.String(rel)) != nil {
		return false
	}
	for _, name := range strings.Split(norm.NFKC.String(rel), "/") {
		if strings.TrimSpace(name) != name || strings.IndexAny(name, ".@#$") == 0 || strings.Contains(name, ":") || deniedIngestName.MatchString(name) {
			return false
		}
	}
	return true
}

// For local items, a replaced file needs fresh approval even if its name is unchanged.
func openMediaSource(root *os.Root, rel, phase string, size, modified, dev, inode int64) (*os.File, error) {
	if phase != ingestPhase {
		return root.Open(filepath.FromSlash(rel))
	}
	if !safeIngestPath(rel) {
		return nil, ErrInvalidPath
	}
	return openApprovedFile(root, rel, size, modified, dev, inode)
}

// Only the filesystem scan can block indefinitely on a disconnected mount.
// Keep its single slot until it returns, even after the HTTP deadline.
func (s *AdminStore) Ingest(ctx context.Context, root string, isolated bool, actor string, req IngestRequest) (*IngestResult, error) {
	if s == nil || !safeIngestPath(root) || (isolated && root != "v2-ingest-test") {
		return nil, ErrIngestUnavailable
	}
	if actor == "" || (req.Action != "list" && req.Action != "preview" && req.Action != "import") || (req.Directory != "" && !safeIngestPath(req.Directory)) {
		return nil, ErrInvalidParam
	}
	dir := path.Join(root, req.Directory)
	if !safeIngestPath(dir) {
		return nil, ErrInvalidParam
	}
	if !s.ingestMu.TryLock() {
		return nil, ErrIngestBusy
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	defer s.ingestMu.Unlock()
	if s.images == nil {
		return nil, ErrIngestUnavailable
	}
	if req.Action == "import" && (!req.Approve || req.Token == "" || req.Token != s.preview.token ||
		actor != s.preview.actor || dir != s.preview.dir || time.Now().After(s.preview.expires)) {
		return nil, ErrIngestStale
	}
	blocked, err := ingestBlocked(ctx, s.db, root)
	if err != nil {
		return nil, err
	}
	result := &IngestResult{Root: root}
	var files []ingestFile
	if !s.ingestScan.TryLock() {
		return nil, ErrIngestBusy
	}
	done := make(chan error, 1)
	s.scanWG.Add(1)
	go func() {
		defer s.scanWG.Done()
		var scanErr error
		files, scanErr = s.scanIngest(ctx, dir, req.Action == "list", blocked, result)
		s.ingestScan.Unlock()
		done <- scanErr
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case err := <-done:
		if err != nil {
			return nil, err
		}
	}
	if req.Action == "list" {
		return result, nil
	}
	var db ingestDB = s.db
	var tx *sql.Tx
	if req.Action == "import" {
		tx, err = s.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		db = tx
		// The V8 manifest may have changed while the disk was being scanned.
		blocked, err = ingestBlocked(ctx, tx, root)
		if err != nil {
			return nil, err
		}
	}
	for _, file := range files {
		for name := file.Path; name != "."; name = path.Dir(name) {
			if blocked[ingestKey(name)] {
				return nil, ErrIngestStale
			}
		}
		if err := result.plan(ctx, db, file); err != nil {
			return nil, err
		}
	}
	if (req.Action == "preview" && req.ReviewFolders) || (req.Action == "import" && len(s.preview.videos) > 0) {
		result.groupVideos(root)
	} else {
		result.videos = nil
	}
	if req.Action == "preview" {
		if len(result.Changes) > 0 || len(result.videos) > 0 {
			result.Token = rand.Text()
			s.preview = ingestPreview{result.Token, dir, actor, time.Now().Add(10 * time.Minute), slices.Clone(result.Changes), result.videos}
		} else {
			s.preview = ingestPreview{}
		}
		return result, nil
	}
	if !slices.Equal(result.Changes, s.preview.changes) || !slices.Equal(result.videos, s.preview.videos) || time.Now().After(s.preview.expires) {
		return nil, ErrIngestStale
	}
	if len(result.Changes) > 0 {
		if err := applyIngest(ctx, tx, result.Changes); err != nil {
			return nil, err
		}
	} else if len(req.FolderLabels) == 0 {
		return nil, ErrInvalidParam
	}
	if err := result.applyFolderLabels(ctx, tx, root, req.FolderLabels); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.preview = ingestPreview{}
	return result, nil
}

type ingestDB interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Mappings include non-display resources and loose files. Reserve all three
// path aliases and the containing directory of excluded resources.
func ingestBlocked(ctx context.Context, db ingestDB, root string) (map[string]bool, error) {
	// Keep unrelated manifest rows in SQLite when browsing a dedicated mount.
	first, _, _ := strings.Cut(root, "/")
	prefix := first + "/%"
	if strings.IndexFunc(first, func(r rune) bool { return r > 127 }) >= 0 {
		prefix = "%"
	}
	rows, err := db.QueryContext(ctx, `SELECT legacy_rel,new_rel,previous_path,display_eligible FROM v2_path_mappings
 WHERE legacy_rel LIKE ? OR new_rel LIKE ? OR previous_path LIKE ? OR previous_path LIKE '/%'`, prefix, prefix, prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	blocked := map[string]bool{}
	root = ingestKey(root)
	for rows.Next() {
		var legacy, current, previous string
		var eligible bool
		if err := rows.Scan(&legacy, &current, &previous, &eligible); err != nil {
			return nil, err
		}
		for _, rel := range []string{legacy, current, previous} {
			if rel == "" {
				continue
			}
			rel = strings.TrimPrefix(rel, LegacySourceRoot+"/")
			rel = strings.TrimPrefix(rel, LegacyLibraryRoot+"/")
			key := ingestKey(path.Clean(rel))
			if !strings.HasPrefix(key, root+"/") && !strings.HasPrefix(root+"/", path.Dir(key)+"/") {
				continue
			}
			blocked[key] = true
			if !eligible && path.Dir(key) != root {
				blocked[path.Dir(key)] = true
			}
		}
	}
	return blocked, rows.Err()
}

func (f *ingestFile) identify() error {
	f.target = f.Path
	f.Category = "video_work"
	if ClassifyMediaType(f.Path) == "image" {
		f.target = path.Dir(f.Path)
		f.Category = "image_gallery"
		for _, name := range strings.Split(f.target, "/") {
			switch strings.ToLower(name) {
			case "漫画", "漫畫", "comic", "comics", "manga":
				f.Category = "comic"
			}
		}
		if f.Category == "comic" && isExplicitChapterDir(path.Base(f.target)) && path.Dir(f.target) != "." {
			f.target = path.Dir(f.target)
		}
	}
	sum := sha256.Sum256([]byte(ingestPhase + "\x00" + f.Category + "\x00" + f.target))
	f.workID = fmt.Sprintf("rc-%x", sum[:5])
	var err error
	f.itemID, err = ItemID(f.workID, f.Path)
	return err
}

func (r *IngestResult) plan(ctx context.Context, db ingestDB, file ingestFile) error {
	if err := file.identify(); err != nil {
		return err
	}
	var id, phase string
	var size, modified, dev, inode int64
	err := db.QueryRowContext(ctx, `SELECT item_id,phase,size_bytes,mtime_ns,dev,inode,public_folder FROM v2_work_items WHERE path=?`, file.Path).Scan(&id, &phase, &size, &modified, &dev, &inode, &file.publicFolder)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		r.Added++
	case err != nil:
		return err
	case phase != ingestPhase || id != file.itemID:
		r.Skipped++
		return nil
	case size == file.Size && modified == file.Modified && dev == file.Device && inode == file.Inode:
		r.Unchanged++
		if file.Category == "video_work" {
			r.videos = append(r.videos, file)
		}
		return nil
	default:
		file.Update = true
		r.Updated++
	}
	if file.Category == "video_work" {
		r.videos = append(r.videos, file)
	}
	r.Changes = append(r.Changes, file)
	return nil
}

// Only direct children of a reviewed subdirectory can share a label. Keep
// unchanged files in the approval snapshot so a rescan can safely label them.
func (r *IngestResult) groupVideos(root string) {
	groups := map[string]int{}
	eligible := r.videos[:0]
	for _, file := range r.videos {
		dir, ok := strings.CutPrefix(path.Dir(file.Path), root+"/")
		if !ok || dir == "" {
			continue
		}
		eligible = append(eligible, file)
		i, exists := groups[dir]
		if !exists {
			i = len(r.Folders)
			groups[dir] = i
			r.Folders = append(r.Folders, IngestFolder{Directory: dir})
		}
		r.Folders[i].Videos++
		if file.publicFolder != "" {
			r.Folders[i].Published++
		}
	}
	r.videos = eligible
}

// ValidPublicFolder checks an administrator's alias against the file's
// relative location, including when restoring a previously approved label.
func ValidPublicFolder(label, dir string) bool {
	if label == "" {
		return true
	}
	normalized := norm.NFKC.String(label)
	if !safeIngestPath(label) || strings.Contains(normalized, "/") || utf8.RuneCountInString(label) > 80 {
		return false
	}
	if strings.IndexFunc(label, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return false
	}
	if !safeIngestPath(dir) || path.Dir(dir) == "." {
		return false
	}
	for _, ancestor := range strings.Split(path.Dir(dir), "/") {
		if strings.EqualFold(normalized, norm.NFKC.String(ancestor)) {
			return false
		}
	}
	return true
}

func (r *IngestResult) applyFolderLabels(ctx context.Context, tx *sql.Tx, root string, labels map[string]string) error {
	if len(labels) == 0 {
		return nil
	}
	matched := 0
	for _, group := range r.Folders {
		if label, ok := labels[group.Directory]; ok {
			if !ValidPublicFolder(label, path.Join(root, group.Directory)) {
				return ErrInvalidParam
			}
			matched++
		}
	}
	if matched != len(labels) {
		return ErrIngestStale
	}
	for _, file := range r.videos {
		dir := strings.TrimPrefix(path.Dir(file.Path), root+"/")
		label, ok := labels[dir]
		if !ok || label == file.publicFolder {
			continue
		}
		res, err := tx.ExecContext(ctx, `UPDATE v2_work_items SET public_folder=?
   WHERE item_id=? AND work_id=? AND path=? AND phase=? AND media_type='video' AND public_folder=?`, label, file.itemID, file.workID, file.Path, ingestPhase, file.publicFolder)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return ErrIngestStale
		}
		r.LabelChanges++
	}
	return nil
}
