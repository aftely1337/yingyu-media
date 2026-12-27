package v2

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nianzhibai/91/backend/internal/mediasim"
)

type duplicateIndex struct {
	mu          sync.Mutex
	decisions   *sql.DB
	decisionDir string
	db          *sql.DB
	cancel      context.CancelFunc
	done        chan struct{}
	closed      bool
	idle        func() bool
	space       func(string) bool
	dir         string
	status      DuplicateStatus
}

type DuplicateStatus struct {
	State     string `json:"state"`
	Compared  int    `json:"compared"`
	Pairs     int    `json:"pairs"`
	Blocked   int    `json:"blocked"`
	Legacy    int    `json:"legacy"`
	Pending   int    `json:"pending"`
	Limited   int    `json:"limited"`
	Saturated bool   `json:"saturated"`
	Indexed   int    `json:"indexed"`
	Reused    int    `json:"reused"`
	Offline   int    `json:"offline"`
	Hidden    int    `json:"hidden"`
	Deleted   int    `json:"deleted"`
	BytesOnly int    `json:"bytesOnly"`
	Read      int64  `json:"read"`
}

func duplicateKey(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func (s *AdminStore) ConfigureDuplicates(dataDir string, video *VideoService, space func(string) bool) {
	d := &s.duplicates
	d.dir = filepath.Join(dataDir, ".cache", "duplicates-v2-"+duplicateKey(s.dbPath+"\x00"+s.mediaRoot))
	d.decisionDir = filepath.Join(dataDir, "duplicate-reviews", filepath.Base(d.dir))
	d.space = space
	d.idle = video.idleForDuplicates
}

func (d *duplicateIndex) close() {
	d.mu.Lock()
	d.closed = true
	if d.cancel != nil {
		d.cancel()
	}
	done := d.done
	d.mu.Unlock()
	if done != nil {
		<-done
	}
	if d.db != nil {
		d.db.Close()
		d.decisions.Close()
	}
}

// Only an explicit start creates the private cache. No paths enter its schema.
func (d *duplicateIndex) open(create bool) error {
	if d.db != nil {
		return nil
	}
	if d.dir == "" {
		return ErrAdminUnavailable
	}
	path := filepath.Join(d.dir, "index.sqlite")
	if _, err := os.Lstat(path); os.IsNotExist(err) && !create {
		return nil
	}
	db, err := d.privateDB(d.dir, "index.sqlite")
	if err != nil {
		return err
	}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS samples(id TEXT PRIMARY KEY,stamp TEXT,digest TEXT,seconds REAL,metadata BLOB,frames BLOB,size INTEGER,fullhash TEXT);
 CREATE TABLE IF NOT EXISTS seek_checked(id TEXT PRIMARY KEY REFERENCES samples(id) ON DELETE CASCADE);
 CREATE INDEX IF NOT EXISTS by_time ON samples(seconds);
 CREATE INDEX IF NOT EXISTS by_digest ON samples(digest,size);
 CREATE TABLE IF NOT EXISTS matches(token TEXT PRIMARY KEY,a TEXT REFERENCES samples(id) ON DELETE CASCADE,b TEXT REFERENCES samples(id) ON DELETE CASCADE,kind TEXT,evidence TEXT,review TEXT NOT NULL DEFAULT '');
 CREATE INDEX IF NOT EXISTS by_a ON matches(a);
 CREATE INDEX IF NOT EXISTS by_b ON matches(b);` + duplicateWindows)
	if err != nil {
		db.Close()
		return err
	}
	if err = d.openDecisions(db); err != nil {
		db.Close()
		return err
	}
	d.db = db
	d.status.State = "paused"
	return d.coverage()
}

func (s *AdminStore) DuplicateJob(action string) (DuplicateStatus, error) {
	d := &s.duplicates
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return DuplicateStatus{}, ErrAdminUnavailable
	}
	if action != "start" && action != "pause" && action != "status" {
		return DuplicateStatus{}, ErrInvalidParam
	}
	if err := d.open(action == "start"); err != nil {
		if errors.Is(err, errDuplicateSpace) {
			d.status.State = "space"
			return d.status, nil
		}
		return DuplicateStatus{}, ErrAdminUnavailable
	}
	if d.db == nil {
		if d.status.State == "" {
			d.status.State = "off"
		}
		return d.status, nil
	}
	switch action {
	case "start":
		if d.cancel != nil {
			return d.status, ErrAdminConflict
		}
		ctx, cancel := context.WithCancel(context.Background())
		d.cancel = cancel
		d.done = make(chan struct{})
		d.status = DuplicateStatus{State: "running", Pairs: d.status.Pairs, Blocked: d.status.Blocked,
			Legacy: d.status.Legacy, Saturated: d.status.Saturated, Pending: d.status.Pending, Limited: d.status.Limited}
		go func() {
			defer cancel()
			state := s.scanDuplicates(ctx)
			d.mu.Lock()
			defer d.mu.Unlock()
			if err := d.coverage(); err != nil {
				state = "error"
			}
			d.status.State = state
			d.cancel = nil
			close(d.done)
		}()
	case "pause":
		if d.cancel != nil {
			d.cancel()
			d.status.State = "stopping"
		}
	}
	return d.status, nil
}

type duplicateSource struct {
	id, work, name, path, stamp, phase string
	mtime, inode, dev                  int64
	info                               os.FileInfo
	size                               int64
	visible                            bool
}

func (s *AdminStore) duplicateSource(ctx context.Context, root *os.Root, id string) (duplicateSource, error) {
	row := duplicateSource{id: id}

	err := s.db.QueryRowContext(ctx, `SELECT i.work_id,i.file_name,i.path,i.size_bytes,i.mtime_ns,i.inode,i.dev,i.phase,w.kind='work' AND `+itemNotHiddenSQL("w", "i")+` FROM v2_work_items i JOIN v2_works w ON i.work_id=w.work_id WHERE i.item_id=? AND i.media_type='video'`, id).Scan(&row.work, &row.name, &row.path, &row.size, &row.mtime, &row.inode, &row.dev, &row.phase, &row.visible)
	if err != nil || !row.visible || root == nil || ValidateRelPath(row.path) != nil {
		return row, err
	}
	info, err := root.Stat(filepath.FromSlash(row.path))
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || row.size > 0 && row.size != info.Size() {
		return row, nil
	}
	row.info = info
	if row.phase == ingestPhase {
		file, err := row.open(root)
		if err != nil {
			return row, nil
		}
		file.Close()
	}
	row.name = filepath.Base(strings.ReplaceAll(row.name, "\\", "/"))
	row.stamp = duplicateKey(fmt.Sprintf("%s\x00%s\x00%s\x00%d:%d:%d:%d:%d:%s", row.work, row.path, row.name, row.mtime, row.inode, row.dev, info.Size(), info.ModTime().UnixNano(), duplicateFileID(info)))
	return row, nil
}

func (row duplicateSource) open(root *os.Root) (*os.File, error) {
	return openMediaSource(root, row.path, row.phase, row.size, row.mtime, row.dev, row.inode)
}

// Merge ordered keys. A missing catalog row deletes its cache. A missing
// volume or a visibility hold only suppresses presentation.
func (s *AdminStore) scanDuplicates(ctx context.Context) string {
	d := &s.duplicates
	root, err := os.OpenRoot(s.mediaRoot)
	if err != nil {
		return "offline"
	}
	defer root.Close()
	after := ""
	var cursor retryCursor
	retrying := false
	for {
		select {
		case <-ctx.Done():
			return "paused"
		case <-time.After(10 * time.Millisecond):
		}
		if !d.idle() {
			d.mu.Lock()
			d.status.State = "playback"
			d.mu.Unlock()
			select {
			case <-ctx.Done():
				return "paused"
			case <-time.After(time.Second):
			}
			continue
		}
		d.mu.Lock()
		d.status.State = "running"
		d.mu.Unlock()
		if !d.space(d.dir) {
			return "space"
		}
		if retrying {
			err = s.retryWindow(ctx, root, &cursor)
			if errors.Is(err, sql.ErrNoRows) {
				return s.verifyDuplicates(ctx, root)
			}
		} else {
			// Unary + forces a primary-key seek instead of sorting all videos per row.
			var live, cached string
			err = s.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT item_id FROM v2_work_items WHERE item_id>? AND +media_type='video' ORDER BY item_id LIMIT 1),'')`, after).Scan(&live)
			if err == nil {
				err = d.db.QueryRowContext(ctx, `SELECT COALESCE(MIN(id),'') FROM samples WHERE id>?`, after).Scan(&cached)
			}
			if err != nil {
				if ctx.Err() != nil {
					return "paused"
				}
				return "error"
			}
			if live == "" && cached == "" {
				retrying = true
				continue
			}
			id := live
			if cached != "" && (live == "" || cached < live) {
				id = cached
			}
			err = s.indexDuplicate(ctx, root, id)
			if err == nil {
				after = id
			}
		}
		if ctx.Err() != nil {
			return "paused"
		}
		if errors.Is(err, context.Canceled) {
			continue
		}
		if errors.Is(err, errComparisonBudget) {
			return "budget"
		}
		if errors.Is(err, errDuplicateSpace) {
			return "space"
		}
		if err != nil {
			return "error"
		}
	}
}

var errComparisonBudget = errors.New("comparison budget reached")
var errDuplicateSpace = errors.New("insufficient index space")

func (s *AdminStore) indexDuplicate(ctx context.Context, root *os.Root, id string) error {
	d := &s.duplicates
	row, err := s.duplicateSource(ctx, root, id)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = d.db.ExecContext(ctx, "DELETE FROM samples WHERE id=?", id)
		d.mu.Lock()
		d.status.Deleted++
		d.mu.Unlock()
		return err
	}
	if err != nil {
		return err
	}
	if !row.visible || row.stamp == "" {
		d.mu.Lock()
		if row.visible {
			d.status.Offline++
		} else {
			d.status.Hidden++
		}
		d.mu.Unlock()
		return nil
	}
	var frames, pending bool
	err = d.db.QueryRowContext(ctx, `SELECT frames IS NOT NULL,EXISTS(SELECT 1 FROM windows WHERE windows.id=samples.id AND pending=1) FROM samples WHERE id=? AND stamp=? AND
 (frames IS NOT NULL OR size>8388608 OR EXISTS(SELECT 1 FROM seek_checked c WHERE c.id=samples.id))`, id, row.stamp).Scan(&frames, &pending)
	if err == nil {
		if pending {
			if err = d.resumeWindow(ctx, id, row.stamp, 1, false); err != nil {
				return err
			}
		}
		d.mu.Lock()
		d.status.Reused++
		if !frames {
			d.status.BytesOnly++
		}
		d.mu.Unlock()
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(150 * time.Millisecond):
	}
	if !d.hasBudget() {
		return errComparisonBudget
	}
	if !d.idle() || !s.qualityMu.TryLock() {
		return context.Canceled
	}
	sample := qualitySample{kind: "video", qualityMediaInfo: qualityMediaInfo{ItemID: id, WorkID: row.work, Name: row.name}}
	sampleCtx, cancel := context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-sampleCtx.Done():
				return
			case <-ticker.C:
				if !d.idle() {
					cancel()
					return
				}
			}
		}
	}()
	file, openErr := row.open(root)
	ok := false
	if openErr == nil {
		ok = inspectQualityFile(sampleCtx, file, row.info, row.size, &sample, s.videoCoverOptions(), true, 48<<20, func(string, string, string) {})
		file.Close()
	}
	s.qualityMu.Unlock()
	interrupted := sampleCtx.Err() != nil
	cancel()
	if interrupted {
		return context.Canceled
	}
	current, err := s.duplicateSource(ctx, root, id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !ok || row.stamp != current.stamp {
		d.mu.Lock()
		d.status.Offline++
		d.mu.Unlock()
		return nil
	}
	if !d.space(d.dir) {
		return errDuplicateSpace
	}
	if err = d.save(ctx, row.stamp, &sample); err != nil {
		return err
	}
	d.mu.Lock()
	d.status.Indexed++
	d.status.Read += sample.read
	if sample.frames == nil {
		d.status.BytesOnly++
	}
	d.mu.Unlock()
	return nil
}

const frameBytesPerPoint = mediasim.FrameSignatureGridSize * mediasim.FrameSignatureGridSize

func unpackDuplicate(meta, raw []byte) (qualitySample, error) {
	sample := qualitySample{kind: "video"}
	if err := json.Unmarshal(meta, &sample.qualityMediaInfo); err != nil {
		return sample, err
	}
	sample.full = sample.Size <= 8<<20
	if len(raw) == qualityFrameCount*frameBytesPerPoint {
		sample.frames = &mediasim.FrameSignature{}
		for len(raw) > 0 {
			sample.frames.Frames = append(sample.frames.Frames, raw[:frameBytesPerPoint])
			raw = raw[frameBytesPerPoint:]
		}
	}
	return sample, nil
}

// Commit one fingerprint and all of its cross-batch matches atomically.
func (d *duplicateIndex) save(ctx context.Context, stamp string, sample *qualitySample) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	meta, err := json.Marshal(sample.qualityMediaInfo)
	if err != nil {
		return err
	}
	var raw []byte
	if sample.frames != nil {
		for _, p := range sample.frames.Frames {
			raw = append(raw, p...)
		}
	}
	var fullHash *string
	if sample.full {
		fullHash = &sample.Revision
	}
	// Upgrading a byte-only fingerprint must preserve existing exact reviews.
	if _, err = tx.ExecContext(ctx, "DELETE FROM samples WHERE id=? AND (stamp<>? OR digest<>?)", sample.ItemID, stamp, sample.Revision); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO samples VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET
 seconds=excluded.seconds, metadata=excluded.metadata, frames=excluded.frames`, sample.ItemID, stamp, sample.Revision, sample.Seconds, meta, raw, sample.Size, fullHash); err != nil {
		return err
	}
	if sample.full && sample.frames == nil {
		if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO seek_checked VALUES(?)", sample.ItemID); err != nil {
			return err
		}
	}
	return d.compareWindow(ctx, tx, stamp, sample, 0, false)
}
