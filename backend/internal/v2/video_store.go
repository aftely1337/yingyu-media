package v2

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nianzhibai/91/backend/internal/playback"
)

var (
	ErrVideoUnavailable         = errors.New("v2: video unavailable")
	ErrVideoProgressConflict    = errors.New("v2: video progress conflict")
	ErrVideoProgressUnavailable = errors.New("v2: video progress storage unavailable")
)

const (
	maxVideoProgressMs int64 = 7 * 24 * 60 * 60 * 1000
	videoFinishSlackMs int64 = 500
)

// VideoSource is the internal, non-serialized locator for one visible video
// item. Path is a canonical library-relative path and must never be placed in
// an API response, error message or log line.
type VideoSource struct {
	WorkID    string
	ItemID    string
	Path      string
	SizeBytes int64
	MtimeNS   int64
	Inode     int64
	phase     string
	dev       int64
	WorkTitle string
	FileName  string
	Order     int
}

// GetVisibleVideoSource resolves one visible video item by stable work and
// item ids. Hidden works, collections, non-video items and cross-work item ids
// are indistinguishable from an unknown id.
func (s *Store) GetVisibleVideoSource(ctx context.Context, workID, itemID string) (*VideoSource, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	workID, err := validateWorkID(workID)
	if err != nil {
		return nil, err
	}
	itemID, err = validateItemID(itemID)
	if err != nil {
		return nil, err
	}
	var src VideoSource
	err = s.db.QueryRowContext(ctx, `
SELECT wi.work_id, wi.item_id, wi.path, wi.size_bytes, wi.mtime_ns, wi.inode, wi.phase, wi.dev,
       w.title, wi.file_name, wi.ordinal
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE w.work_id = ? AND wi.item_id = ? AND wi.work_id = w.work_id AND wi.media_type = 'video'
  AND `+itemNotHiddenSQL("w", "wi"), workID, itemID).Scan(
		&src.WorkID, &src.ItemID, &src.Path, &src.SizeBytes, &src.MtimeNS, &src.Inode, &src.phase, &src.dev,
		&src.WorkTitle, &src.FileName, &src.Order,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := ValidateRelPath(src.Path); err != nil {
		return nil, ErrNotFound
	}
	return &src, nil
}

func requireVisibleVideoWork(ctx context.Context, q comicQueryer, workID string) (string, error) {
	var title string
	err := q.QueryRowContext(ctx, `
SELECT w.title
FROM v2_works w
WHERE w.work_id = ? AND w.kind = 'work'
  AND `+workNotHiddenSQL("w")+`
  AND EXISTS (
      SELECT 1 FROM v2_work_items wi
      WHERE wi.work_id = w.work_id AND wi.media_type = 'video'
        AND `+itemNotHiddenSQL("w", "wi")+`
  )`, workID).Scan(&title)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return title, nil
}

func requireVisibleVideoItem(ctx context.Context, q comicQueryer, workID, itemID string) error {
	var exists int
	err := q.QueryRowContext(ctx, `
SELECT 1
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE w.work_id = ? AND wi.item_id = ? AND wi.work_id = w.work_id AND wi.media_type = 'video'
  AND `+itemNotHiddenSQL("w", "wi"), workID, itemID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s *Store) requireVideoDB() (*sql.DB, error) {
	if s == nil || s.favDB == nil {
		if s != nil && s.favErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrVideoProgressUnavailable, s.favErr)
		}
		return nil, ErrVideoProgressUnavailable
	}
	return s.favDB, nil
}

func videoPercent(positionMs, durationMs int64) int {
	if durationMs <= 0 || positionMs <= 0 {
		return 0
	}
	if positionMs >= durationMs {
		return 100
	}
	return int(positionMs * 100 / durationMs)
}

func videoFinished(positionMs, durationMs int64) bool {
	return durationMs > 0 && positionMs >= durationMs-videoFinishSlackMs
}

func normalizeVideoProgress(positionMs, durationMs int64) (int64, int64, error) {
	if positionMs < 0 || positionMs > maxVideoProgressMs {
		return 0, 0, fmt.Errorf("%w: positionMs is out of range", ErrInvalidParam)
	}
	if durationMs < 0 || durationMs > maxVideoProgressMs {
		return 0, 0, fmt.Errorf("%w: durationMs is out of range", ErrInvalidParam)
	}
	if durationMs > 0 && positionMs > durationMs {
		positionMs = durationMs
	}
	return positionMs, durationMs, nil
}

func videoClockRevision(ctx context.Context, q comicQueryer, userID int64, workID string) (int64, error) {
	var revision int64
	err := q.QueryRowContext(ctx, `
SELECT last_revision FROM v2_video_progress_clock WHERE user_id = ? AND work_id = ?`,
		userID, workID).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return revision, nil
}

// GetVideoWork returns every visible video item of a work in display order
// together with the current user's per-episode progress. Works without video
// items, hidden works and collections return ErrNotFound.
func (s *Store) GetVideoWork(ctx context.Context, userID int64, workID string) (*VideoWorkDTO, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	workID, err := validateWorkID(workID)
	if err != nil {
		return nil, err
	}
	title, err := requireVisibleVideoWork(ctx, s.db, workID)
	if err != nil {
		return nil, err
	}
	clock, err := videoClockRevision(ctx, s.db, userID, workID)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT wi.item_id, wi.work_id, wi.file_name, wi.ordinal, wi.size_bytes,
       p.position_ms, p.duration_ms, p.finished, p.revision, p.updated_at
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
LEFT JOIN v2_video_progress p
       ON p.user_id = ? AND p.work_id = wi.work_id AND p.item_id = wi.item_id
WHERE wi.work_id = ? AND wi.media_type = 'video'
  AND `+itemNotHiddenSQL("w", "wi")+`
ORDER BY wi.ordinal ASC, wi.item_id ASC`, userID, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := &VideoWorkDTO{
		WorkID:   workID,
		Title:    title,
		Episodes: []VideoEpisodeDTO{},
	}
	for rows.Next() {
		var episode VideoEpisodeDTO
		var positionMs, durationMs, revision sql.NullInt64
		var finished sql.NullBool
		var updatedAt sql.NullString
		if err := rows.Scan(
			&episode.ItemID, &episode.WorkID, &episode.FileName, &episode.Order, &episode.SizeBytes,
			&positionMs, &durationMs, &finished, &revision, &updatedAt,
		); err != nil {
			return nil, err
		}
		progress := VideoProgressDTO{
			WorkID:   workID,
			ItemID:   episode.ItemID,
			Revision: clock,
		}
		if positionMs.Valid {
			progress.PositionMs = positionMs.Int64
			progress.DurationMs = durationMs.Int64
			progress.Finished = finished.Bool
			progress.Percent = videoPercent(progress.PositionMs, progress.DurationMs)
			progress.UpdatedAt = updatedAt.String
			progress.Saved = true
			if revision.Int64 > progress.Revision {
				progress.Revision = revision.Int64
			}
		}
		episode.Progress = progress
		result.Episodes = append(result.Episodes, episode)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(result.Episodes) == 0 {
		return nil, ErrNotFound
	}
	result.Total = len(result.Episodes)
	return result, nil
}

// GetVideoProgress returns one visible episode's saved position. Unsaved
// episodes still return the work's revision clock so the next write can
// advance it without a spurious conflict.
func (s *Store) GetVideoProgress(ctx context.Context, userID int64, workID, itemID string) (*VideoProgressDTO, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	workID, err := validateWorkID(workID)
	if err != nil {
		return nil, err
	}
	itemID, err = validateItemID(itemID)
	if err != nil {
		return nil, err
	}
	if err := requireVisibleVideoItem(ctx, s.db, workID, itemID); err != nil {
		return nil, err
	}
	clock, err := videoClockRevision(ctx, s.db, userID, workID)
	if err != nil {
		return nil, err
	}
	result := &VideoProgressDTO{WorkID: workID, ItemID: itemID, Revision: clock}
	var positionMs, durationMs, revision int64
	var finished bool
	var updatedAt string
	err = s.db.QueryRowContext(ctx, `
SELECT position_ms, duration_ms, finished, revision, updated_at
FROM v2_video_progress
WHERE user_id = ? AND work_id = ? AND item_id = ?`, userID, workID, itemID).Scan(
		&positionMs, &durationMs, &finished, &revision, &updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	result.PositionMs = positionMs
	result.DurationMs = durationMs
	result.Percent = videoPercent(positionMs, durationMs)
	result.Finished = finished
	result.UpdatedAt = updatedAt
	result.Saved = true
	if revision > result.Revision {
		result.Revision = revision
	}
	return result, nil
}

// SaveVideoProgress validates the episode against the visible video index and
// advances one monotonic per-user, per-work revision. A delayed write from an
// earlier episode after a rapid switch carries an older revision and returns
// ErrVideoProgressConflict instead of overwriting newer progress.
func (s *Store) SaveVideoProgress(ctx context.Context, userID int64, workID, itemID string, input VideoProgressInput) (*VideoProgressDTO, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	workID, err := validateWorkID(workID)
	if err != nil {
		return nil, err
	}
	itemID, err = validateItemID(itemID)
	if err != nil {
		return nil, err
	}
	if input.Revision <= 0 {
		return nil, fmt.Errorf("%w: revision must be >= 1", ErrInvalidParam)
	}
	if input.HistoryEpoch < 0 {
		return nil, fmt.Errorf("%w: historyEpoch must be >= 0", ErrInvalidParam)
	}
	if len(input.Pending) > 32 || int64(len(input.Pending)) >= input.Revision || (len(input.Pending) > 0 && input.WriteID == "") {
		return nil, fmt.Errorf("%w: invalid pending progress sequence", ErrInvalidParam)
	}
	writes := make([]PendingVideoWrite, len(input.Pending)+1)
	copy(writes, input.Pending)
	writes[len(input.Pending)] = PendingVideoWrite{
		WriteID: input.WriteID, ItemID: itemID, PositionMs: input.PositionMs, DurationMs: input.DurationMs,
	}
	for i := range writes {
		w := &writes[i]
		if input.WriteID != "" {
			if _, err := hex.DecodeString(w.WriteID); len(w.WriteID) != 32 || err != nil {
				return nil, fmt.Errorf("%w: invalid progress writeId", ErrInvalidParam)
			}
		}
		w.ItemID, err = validateItemID(w.ItemID)
		if err != nil {
			return nil, err
		}
		w.PositionMs, w.DurationMs, err = normalizeVideoProgress(w.PositionMs, w.DurationMs)
		if err != nil {
			return nil, err
		}
	}
	progressDB, err := s.requireVideoDB()
	if err != nil {
		return nil, err
	}
	tx, err := beginUserWrite(ctx, progressDB, userID)
	if err != nil {
		return nil, fmt.Errorf("begin video progress transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	for _, w := range writes {
		if err := requireVisibleVideoItem(ctx, tx, workID, w.ItemID); err != nil {
			return nil, err
		}
	}
	lastRevision, err := videoClockRevision(ctx, tx, userID, workID)
	if err != nil {
		return nil, err
	}
	if input.Revision <= lastRevision {
		return nil, ErrVideoProgressConflict
	}
	base := input.Revision - int64(len(writes))
	if input.WriteID != "" {
		if err := checkVideoPredecessor(ctx, tx, userID, workID, input.HistoryEpoch, writes, base, lastRevision); err != nil {
			return nil, err
		}
	}
	var saved *VideoProgressDTO
	for i, w := range writes {
		revision := base + int64(i) + 1
		if revision <= lastRevision {
			continue
		}
		saved, err = saveVideoPosition(ctx, tx, userID, workID, w, revision)
		if err != nil {
			return nil, err
		}
	}
	now := saved.UpdatedAt
	if _, err := tx.ExecContext(ctx, `
INSERT INTO v2_video_progress_clock (user_id, work_id, last_revision, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(user_id, work_id) DO UPDATE SET
    last_revision = excluded.last_revision,
    updated_at = excluded.updated_at
WHERE excluded.last_revision > v2_video_progress_clock.last_revision`,
		userID, workID, input.Revision, now); err != nil {
		return nil, err
	}
	if err := refreshHistoryFromProgress(ctx, tx, userID, workID, "video", itemID, now, input.HistoryEpoch); err != nil {
		return nil, err
	}
	if input.WriteID != "" {
		if _, err := tx.ExecContext(ctx, `
INSERT OR REPLACE INTO temp.video_receipts(user_id, work_id, revision, epoch, write_id)
VALUES (?, ?, ?, ?, ?)`, userID, workID, input.Revision, input.HistoryEpoch, input.WriteID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM temp.video_receipts WHERE rowid <= last_insert_rowid() - 1024`); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit video progress: %w", err)
	}
	committed = true
	return saved, nil
}

// The dedicated SQLite writer owns the temporary receipts. A lost connection
// forgets them and fails closed. No permanent schema or user data is added.
func checkVideoPredecessor(ctx context.Context, tx *sql.Tx, userID int64, workID string, epoch int64, writes []PendingVideoWrite, base, last int64) error {
	if last < base {
		return ErrVideoProgressConflict
	}
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS video_receipts (
 user_id INTEGER, work_id TEXT, revision INTEGER, epoch INTEGER, write_id TEXT,
 PRIMARY KEY(user_id,work_id))`); err != nil {
		return err
	}
	if last == base {
		return nil
	}
	// Only skip a committed prefix when its last operation belongs to this
	// chain. Equal positions from a different tab are not an acknowledgement.
	prev := writes[last-base-1]
	var found int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM temp.video_receipts r JOIN v2_video_progress p
 ON p.user_id=r.user_id AND p.work_id=r.work_id AND p.revision=r.revision
 WHERE r.user_id=? AND r.work_id=? AND r.revision=? AND r.epoch=? AND r.write_id=?
 AND p.item_id=? AND p.position_ms=? AND p.duration_ms=?`, userID, workID, last, epoch, prev.WriteID, prev.ItemID, prev.PositionMs, prev.DurationMs).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrVideoProgressConflict
	}
	return err
}

func saveVideoPosition(ctx context.Context, tx *sql.Tx, userID int64, workID string, w PendingVideoWrite, revision int64) (*VideoProgressDTO, error) {
	itemID, positionMs, durationMs := w.ItemID, w.PositionMs, w.DurationMs
	finished := videoFinished(positionMs, durationMs)
	now := time.Now().UTC().Format(progressTimeLayout)
	result, err := tx.ExecContext(ctx, `
INSERT INTO v2_video_progress (
    user_id, work_id, item_id, position_ms, duration_ms, finished, revision, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(user_id, item_id) DO UPDATE SET
    work_id = excluded.work_id,
    position_ms = excluded.position_ms,
    duration_ms = excluded.duration_ms,
    finished = excluded.finished,
    revision = excluded.revision,
    updated_at = excluded.updated_at
WHERE excluded.revision > v2_video_progress.revision`,
		userID, workID, itemID, positionMs, durationMs, boolInt(finished), revision, now)
	if err != nil {
		return nil, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, ErrVideoProgressConflict
	}
	return &VideoProgressDTO{
		WorkID:     workID,
		ItemID:     itemID,
		PositionMs: positionMs,
		DurationMs: durationMs,
		Percent:    videoPercent(positionMs, durationMs),
		Finished:   finished,
		Revision:   revision,
		UpdatedAt:  now,
		Saved:      true,
	}, nil
}

// ListVideoProgress returns the current user's visible video watch history,
// newest first. Rows whose work or episode is no longer visible are filtered
// out by the joins without deleting the stored progress.
func (s *Store) ListVideoProgress(ctx context.Context, userID int64, page, pageSize int) (*VideoProgressListResult, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	progressDB, err := s.requireVideoDB()
	if err != nil {
		return nil, err
	}
	page, pageSize, err = normalizePage(page, pageSize)
	if err != nil {
		return nil, err
	}
	from := `FROM v2_video_progress p
	JOIN v2_works w ON w.work_id = p.work_id AND w.kind = 'work'
	JOIN v2_work_items wi ON wi.item_id = p.item_id AND wi.work_id = p.work_id AND wi.media_type = 'video'
	WHERE p.user_id = ? AND ` + itemNotHiddenSQL("w", "wi")
	result := &VideoProgressListResult{
		Items:    []VideoProgressItemDTO{},
		Page:     page,
		PageSize: pageSize,
	}
	if err := progressDB.QueryRowContext(ctx, `SELECT COUNT(*) `+from, userID).Scan(&result.Total); err != nil {
		return nil, err
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	offset := (page - 1) * pageSize
	rows, err := progressDB.QueryContext(ctx, `
SELECT p.work_id, w.title, p.item_id, wi.file_name, wi.ordinal,
       (SELECT COUNT(*) FROM v2_work_items e
        WHERE e.work_id = wi.work_id AND e.media_type = 'video' AND `+itemNotHiddenSQL("w", "e")+`
          AND (e.ordinal < wi.ordinal OR (e.ordinal = wi.ordinal AND e.item_id <= wi.item_id))) AS episode_index,
       (SELECT COUNT(*) FROM v2_work_items e2
        WHERE e2.work_id = wi.work_id AND e2.media_type = 'video' AND `+itemNotHiddenSQL("w", "e2")+`) AS episode_count,
       p.position_ms, p.duration_ms, p.finished, p.revision, p.updated_at
`+from+`
ORDER BY p.updated_at DESC, p.item_id ASC
LIMIT ? OFFSET ?`, userID, pageSize, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item VideoProgressItemDTO
		var finished bool
		if err := rows.Scan(
			&item.WorkID, &item.WorkTitle, &item.ItemID, &item.FileName, &item.Order,
			&item.EpisodeIndex, &item.EpisodeCount,
			&item.PositionMs, &item.DurationMs, &finished, &item.Revision, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		item.Percent = videoPercent(item.PositionMs, item.DurationMs)
		item.Finished = finished || videoFinished(item.PositionMs, item.DurationMs)
		result.Items = append(result.Items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// GetPlaybackAsset implements playback.AssetStore using the V2 database.
func (s *Store) GetPlaybackAsset(ctx context.Context, id, signature string) (*playback.Asset, error) {
	db, err := s.requireVideoDB()
	if err != nil {
		return nil, err
	}
	asset := &playback.Asset{}
	err = db.QueryRowContext(ctx, `
SELECT item_id, source_signature, local_path, status, error_message
FROM v2_video_assets
WHERE item_id = ? AND source_signature = ?`,
		strings.TrimSpace(id), strings.TrimSpace(signature)).Scan(
		&asset.ID, &asset.SourceSignature, &asset.LocalPath, &asset.Status, &asset.ErrorMessage,
	)
	if err != nil {
		return nil, err
	}
	return asset, nil
}

// UpsertPlaybackAsset implements playback.AssetStore using the V2 database.
func (s *Store) UpsertPlaybackAsset(ctx context.Context, asset *playback.Asset) error {
	if asset == nil {
		return errors.New("v2: playback asset is nil")
	}
	id := strings.TrimSpace(asset.ID)
	signature := strings.TrimSpace(asset.SourceSignature)
	status := strings.TrimSpace(asset.Status)
	if id == "" || signature == "" || status == "" {
		return errors.New("v2: playback asset identity and status are required")
	}
	db, err := s.requireVideoDB()
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(progressTimeLayout)
	completedAt := ""
	if status == playback.StatusReady || status == playback.StatusDirect || status == playback.StatusFailed {
		completedAt = now
	}
	_, err = db.ExecContext(ctx, `
INSERT INTO v2_video_assets (
    item_id, source_signature, status, local_path, error_message,
    created_at, updated_at, completed_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(item_id, source_signature) DO UPDATE SET
    status = excluded.status,
    local_path = excluded.local_path,
    error_message = excluded.error_message,
    updated_at = excluded.updated_at,
    completed_at = CASE WHEN excluded.completed_at <> '' THEN excluded.completed_at ELSE v2_video_assets.completed_at END`,
		id, signature, status, strings.TrimSpace(asset.LocalPath), strings.TrimSpace(asset.ErrorMessage),
		now, now, completedAt)
	return err
}
