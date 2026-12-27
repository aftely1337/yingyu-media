package v2

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrHistoryUnavailable = errors.New("v2: history storage unavailable")

func (s *Store) requireHistoryDB() (*sql.DB, error) {
	if s == nil || s.favDB == nil {
		if s != nil && s.favErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrHistoryUnavailable, s.favErr)
		}
		return nil, ErrHistoryUnavailable
	}
	return s.favDB, nil
}

func historyEpochFor(ctx context.Context, q comicQueryer, userID int64) (int64, string, error) {
	var epoch int64
	var clearedAt string
	err := q.QueryRowContext(ctx,
		`SELECT epoch, cleared_at FROM v2_user_history_state WHERE user_id = ?`, userID).Scan(&epoch, &clearedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return 1, "", nil
	}
	if err != nil {
		return 0, "", err
	}
	if epoch < 1 {
		epoch = 1
	}
	return epoch, clearedAt, nil
}

// requireVisibleWork resolves one visible work (never a collection) and
// returns its title and category.
func requireVisibleWork(ctx context.Context, q comicQueryer, workID string) (string, string, error) {
	var title, category string
	err := q.QueryRowContext(ctx,
		`SELECT w.title, w.category FROM v2_works w WHERE w.work_id = ? AND w.kind = 'work' AND `+workNotHiddenSQL("w"), workID).Scan(&title, &category)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", err
	}
	return title, category, nil
}

func requireVisibleImageItem(ctx context.Context, q comicQueryer, workID, itemID string) (string, int, error) {
	itemID, err := validateItemID(itemID)
	if err != nil {
		return "", 0, err
	}
	var fileName string
	var order int
	err = q.QueryRowContext(ctx, `
SELECT wi.file_name, wi.ordinal
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE wi.work_id = ? AND wi.item_id = ? AND wi.media_type = 'image'`,
		workID, itemID).Scan(&fileName, &order)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, ErrNotFound
	}
	if err != nil {
		return "", 0, err
	}
	return fileName, order, nil
}

// historyVisibleSQL is the strict admission predicate for a history row. The
// outer query must expose the visible work as workAlias and the history row as
// hAlias. Hidden works are already excluded by the join; this predicate also
// drops rows whose recorded item or media kind is no longer visible so hidden
// ids never appear in lists or counts.
func historyVisibleSQL(workAlias, hAlias string) string {
	return fmt.Sprintf(`(
	(%[2]s.kind = 'view'
	OR (%[2]s.kind = 'image' AND EXISTS (
		SELECT 1 FROM v2_work_items hwi
		WHERE hwi.item_id = %[2]s.item_id AND hwi.work_id = %[2]s.work_id AND hwi.media_type = 'image'
		  AND %[3]s))
	OR (%[2]s.kind = 'comic' AND %[1]s.category = 'comic' AND EXISTS (
		SELECT 1 FROM v2_comic_pages hpg
		JOIN v2_comic_chapters hc ON hc.chapter_id = hpg.chapter_id AND hc.work_id = hpg.work_id
		JOIN v2_work_items hwi2 ON hwi2.item_id = hpg.page_id AND hwi2.work_id = hpg.work_id AND hwi2.media_type = 'image'
		WHERE hpg.work_id = %[2]s.work_id AND %[4]s))
	OR (%[2]s.kind = 'video' AND EXISTS (
		SELECT 1 FROM v2_work_items hwi3
		WHERE hwi3.item_id = %[2]s.item_id AND hwi3.work_id = %[2]s.work_id AND hwi3.media_type = 'video'
		  AND %[5]s)))
	AND %[6]s
)`, workAlias, hAlias,
		itemNotHiddenSQL(workAlias, "hwi"),
		itemNotHiddenSQL(workAlias, "hwi2"),
		itemNotHiddenSQL(workAlias, "hwi3"),
		workNotHiddenSQL(workAlias))
}
func normalizeHistoryType(value string) (string, error) {
	switch strings.TrimSpace(value) {
	case "", "all":
		return "all", nil
	case "comic", "video", "image", "view", "browse":
		return strings.TrimSpace(value), nil
	default:
		return "", fmt.Errorf("%w: unsupported history type %q", ErrInvalidParam, value)
	}
}

func normalizeFavoriteType(value string) (string, error) {
	switch strings.TrimSpace(value) {
	case "", "all":
		return "all", nil
	case "work", "image":
		return strings.TrimSpace(value), nil
	default:
		return "", fmt.Errorf("%w: unsupported favorite type %q", ErrInvalidParam, value)
	}
}

func normalizeContinueType(value string) (string, error) {
	switch strings.TrimSpace(value) {
	case "", "all":
		return "all", nil
	case "comic", "video":
		return strings.TrimSpace(value), nil
	default:
		return "", fmt.Errorf("%w: unsupported continue type %q", ErrInvalidParam, value)
	}
}

func upsertHistoryTx(ctx context.Context, tx *sql.Tx, userID int64, workID, kind, itemID, now string, preserveKind bool) error {
	if preserveKind {
		_, err := tx.ExecContext(ctx, `
INSERT INTO v2_user_history (user_id, work_id, kind, item_id, activity_at)
VALUES (?, ?, 'view', '', ?)
ON CONFLICT(user_id, work_id) DO UPDATE SET
    activity_at = excluded.activity_at`,
			userID, workID, now)
		return err
	}
	_, err := tx.ExecContext(ctx, `
INSERT INTO v2_user_history (user_id, work_id, kind, item_id, activity_at)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT(user_id, work_id) DO UPDATE SET
    kind = excluded.kind,
    item_id = excluded.item_id,
    activity_at = excluded.activity_at`,
		userID, workID, kind, itemID, now)
	return err
}

// refreshHistoryFromProgress updates the activity row from a progress save
// only when the caller carries the current history epoch. Progress itself is
// always saved; stale epoch saves cannot resurrect cleared history.
func refreshHistoryFromProgress(ctx context.Context, tx *sql.Tx, userID int64, workID, kind, itemID, now string, historyEpoch int64) error {
	if historyEpoch <= 0 {
		return nil
	}
	epoch, _, err := historyEpochFor(ctx, tx, userID)
	if err != nil {
		return err
	}
	if historyEpoch != epoch {
		return nil
	}
	return upsertHistoryTx(ctx, tx, userID, workID, kind, itemID, now, false)
}

func favoriteCounts(ctx context.Context, q comicQueryer, userID int64) (FavoriteCounts, error) {
	var counts FavoriteCounts
	if err := q.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM v2_image_favorites f
JOIN v2_works w ON w.work_id = f.work_id AND w.kind = 'work'
WHERE f.user_id = ? AND f.item_id = 'work:' || f.work_id AND `+workNotHiddenSQL("w"), userID).Scan(&counts.Works); err != nil {
		return counts, err
	}
	if err := q.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM v2_image_favorites f
JOIN v2_works w ON w.work_id = f.work_id AND w.kind = 'work'
JOIN v2_work_items wi ON wi.item_id = f.item_id AND wi.work_id = f.work_id AND wi.media_type = 'image'
WHERE f.user_id = ? AND `+workNotHiddenSQL("w")+` AND `+itemNotHiddenSQL("w", "wi"), userID).Scan(&counts.Images); err != nil {
		return counts, err
	}
	counts.All = counts.Works + counts.Images
	return counts, nil
}

// ListFavorites returns the unified favorites list: work-level favorites and
// image favorites from the same v2_image_favorites source. Both branches join
// visible works/items so hidden rows are excluded from items and counts.
func (s *Store) ListFavorites(ctx context.Context, userID int64, targetType string, page, pageSize int) (*FavoriteListResult, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	favDB, err := s.requireFavoritesDB()
	if err != nil {
		return nil, err
	}
	targetType, err = normalizeFavoriteType(targetType)
	if err != nil {
		return nil, err
	}
	page, pageSize, err = normalizePage(page, pageSize)
	if err != nil {
		return nil, err
	}
	counts, err := favoriteCounts(ctx, favDB, userID)
	if err != nil {
		return nil, err
	}
	result := &FavoriteListResult{
		Items:    []FavoriteItemDTO{},
		Page:     page,
		PageSize: pageSize,
		Counts:   counts,
	}
	switch targetType {
	case "work":
		result.Total = counts.Works
	case "image":
		result.Total = counts.Images
	default:
		result.Total = counts.All
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	if result.Total == 0 {
		return result, nil
	}
	offset := (page - 1) * pageSize
	workSelect := `SELECT 'work' AS target_type, f.work_id, w.title, w.category, '' AS item_id, '' AS file_name, 0 AS ordinal, f.created_at
FROM v2_image_favorites f
JOIN v2_works w ON w.work_id = f.work_id AND w.kind = 'work'
WHERE f.user_id = ? AND f.item_id = 'work:' || f.work_id AND ` + workNotHiddenSQL("w")
	imageSelect := `SELECT 'image' AS target_type, f.work_id, w.title, w.category, f.item_id, wi.file_name, wi.ordinal, f.created_at
FROM v2_image_favorites f
JOIN v2_works w ON w.work_id = f.work_id AND w.kind = 'work'
JOIN v2_work_items wi ON wi.item_id = f.item_id AND wi.work_id = f.work_id AND wi.media_type = 'image'
WHERE f.user_id = ? AND ` + workNotHiddenSQL("w") + ` AND ` + itemNotHiddenSQL("w", "wi")
	var query string
	var args []any
	switch targetType {
	case "work":
		query = workSelect + ` ORDER BY f.created_at DESC, f.work_id ASC LIMIT ? OFFSET ?`
		args = []any{userID, pageSize, offset}
	case "image":
		query = imageSelect + ` ORDER BY f.created_at DESC, f.item_id ASC LIMIT ? OFFSET ?`
		args = []any{userID, pageSize, offset}
	default:
		query = workSelect + ` UNION ALL ` + imageSelect + `
ORDER BY created_at DESC, target_type ASC, item_id ASC
LIMIT ? OFFSET ?`
		args = []any{userID, userID, pageSize, offset}
	}
	rows, err := favDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item FavoriteItemDTO
		if err := rows.Scan(
			&item.TargetType, &item.WorkID, &item.WorkTitle, &item.WorkCategory,
			&item.ItemID, &item.FileName, &item.Order, &item.CreatedAt,
		); err != nil {
			return nil, err
		}
		result.Items = append(result.Items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// GetWorkFavorite returns the current user's favorite state for one visible
// work. Hidden or non-work ids are indistinguishable from unknown ids.
func (s *Store) GetWorkFavorite(ctx context.Context, userID int64, workID string) (*WorkFavoriteDTO, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	workID, err := validateWorkID(workID)
	if err != nil {
		return nil, err
	}
	favDB, err := s.requireFavoritesDB()
	if err != nil {
		return nil, err
	}
	title, category, err := requireVisibleWork(ctx, s.db, workID)
	if err != nil {
		return nil, err
	}
	result := &WorkFavoriteDTO{WorkID: workID, WorkTitle: title, WorkCategory: category}
	err = favDB.QueryRowContext(ctx, `
SELECT created_at FROM v2_image_favorites
WHERE user_id = ? AND item_id = 'work:' || ?`, userID, workID).Scan(&result.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	result.Favorited = true
	return result, nil
}

// SetWorkFavorite idempotently favorites one visible work using a sentinel row
// in v2_image_favorites; the image favorite list ignores it by join.
func (s *Store) SetWorkFavorite(ctx context.Context, userID int64, workID string) (*WorkFavoriteDTO, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	workID, err := validateWorkID(workID)
	if err != nil {
		return nil, err
	}
	favDB, err := s.requireFavoritesDB()
	if err != nil {
		return nil, err
	}
	title, category, err := requireVisibleWork(ctx, s.db, workID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := execUserWrite(ctx, favDB, userID, `
INSERT INTO v2_image_favorites (user_id, work_id, item_id, created_at)
VALUES (?, ?, 'work:' || ?, ?)
ON CONFLICT(user_id, item_id) DO NOTHING`, userID, workID, workID, now); err != nil {
		return nil, err
	}
	var createdAt string
	if err := favDB.QueryRowContext(ctx, `
SELECT created_at FROM v2_image_favorites
WHERE user_id = ? AND item_id = 'work:' || ?`, userID, workID).Scan(&createdAt); err != nil {
		return nil, err
	}
	return &WorkFavoriteDTO{
		WorkID:       workID,
		WorkTitle:    title,
		WorkCategory: category,
		Favorited:    true,
		CreatedAt:    createdAt,
	}, nil
}

// DeleteWorkFavorite removes a work-level favorite for a visible work.
func (s *Store) DeleteWorkFavorite(ctx context.Context, userID int64, workID string) (*WorkFavoriteState, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	workID, err := validateWorkID(workID)
	if err != nil {
		return nil, err
	}
	favDB, err := s.requireFavoritesDB()
	if err != nil {
		return nil, err
	}
	if _, _, err := requireVisibleWork(ctx, s.db, workID); err != nil {
		return nil, err
	}
	if _, err := execUserWrite(ctx, favDB, userID, `
DELETE FROM v2_image_favorites
WHERE user_id = ? AND item_id = 'work:' || ?`, userID, workID); err != nil {
		return nil, err
	}
	return &WorkFavoriteState{WorkID: workID, Favorited: false}, nil
}

func historyCounts(ctx context.Context, q comicQueryer, userID int64) (HistoryCounts, error) {
	var counts HistoryCounts
	err := q.QueryRowContext(ctx, `
SELECT COUNT(*),
       COALESCE(SUM(CASE WHEN h.kind = 'comic' THEN 1 ELSE 0 END), 0),
       COALESCE(SUM(CASE WHEN h.kind = 'video' THEN 1 ELSE 0 END), 0),
       COALESCE(SUM(CASE WHEN h.kind = 'image' THEN 1 ELSE 0 END), 0),
       COALESCE(SUM(CASE WHEN h.kind = 'view' THEN 1 ELSE 0 END), 0)
FROM v2_user_history h
JOIN v2_works w ON w.work_id = h.work_id AND w.kind = 'work'
WHERE h.user_id = ? AND `+historyVisibleSQL("w", "h"), userID).Scan(
		&counts.All, &counts.Comic, &counts.Video, &counts.Image, &counts.View)
	if err != nil {
		return counts, err
	}
	counts.Browse = counts.Image + counts.View
	return counts, nil
}

func historyTypeTotal(counts HistoryCounts, historyType string) int {
	switch historyType {
	case "comic":
		return counts.Comic
	case "video":
		return counts.Video
	case "image":
		return counts.Image
	case "view":
		return counts.View
	case "browse":
		return counts.Browse
	default:
		return counts.All
	}
}

func historyTypeClause(historyType string) string {
	switch historyType {
	case "comic":
		return ` AND h.kind = 'comic'`
	case "video":
		return ` AND h.kind = 'video'`
	case "image":
		return ` AND h.kind = 'image'`
	case "view":
		return ` AND h.kind = 'view'`
	case "browse":
		return ` AND h.kind IN ('image', 'view')`
	default:
		return ""
	}
}

func getVisibleComicProgressItem(ctx context.Context, q comicQueryer, userID int64, workID string) (*ComicProgressItemDTO, error) {
	var item ComicProgressItemDTO
	err := q.QueryRowContext(ctx, `
SELECT p.work_id, w.title, p.chapter_id, c.title, c.chapter_index,
       (SELECT COUNT(*) FROM v2_comic_chapters c2 WHERE c2.work_id = p.work_id),
       p.page_id, pg.global_index, pg.page_index,
       (SELECT COUNT(*)
        FROM v2_comic_pages p2
        JOIN v2_work_items wi2 ON wi2.item_id = p2.page_id AND wi2.work_id = p2.work_id AND wi2.media_type = 'image'
        WHERE p2.work_id = p.work_id AND `+itemNotHiddenForSQL("wi2.work_id", "wi2.item_id")+`),
       p.revision, p.updated_at
FROM v2_comic_progress p
JOIN v2_works w ON w.work_id = p.work_id AND w.kind = 'work' AND w.category = 'comic' AND `+workNotHiddenSQL("w")+`
JOIN v2_comic_chapters c ON c.chapter_id = p.chapter_id AND c.work_id = p.work_id
JOIN v2_comic_pages pg ON pg.page_id = p.page_id AND pg.work_id = p.work_id AND pg.chapter_id = p.chapter_id
JOIN v2_work_items wi ON wi.item_id = pg.page_id AND wi.work_id = pg.work_id AND wi.media_type = 'image' AND `+itemNotHiddenSQL("w", "wi")+`
WHERE p.user_id = ? AND p.work_id = ?
LIMIT 1`, userID, workID).Scan(
		&item.WorkID, &item.WorkTitle, &item.ChapterID, &item.ChapterTitle, &item.ChapterIndex,
		&item.ChapterCount, &item.PageID, &item.GlobalIndex, &item.PageIndex,
		&item.TotalPages, &item.Revision, &item.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	item.Percent = comicPercent(item.GlobalIndex, item.TotalPages)
	item.Finished = comicFinished(item.GlobalIndex, item.TotalPages)
	return &item, nil
}

func getVisibleVideoProgressItem(ctx context.Context, q comicQueryer, userID int64, workID string) (*VideoProgressItemDTO, error) {
	var item VideoProgressItemDTO
	var finished bool
	err := q.QueryRowContext(ctx, `
SELECT p.work_id, w.title, p.item_id, wi.file_name, wi.ordinal,
       (SELECT COUNT(*) FROM v2_work_items e
        WHERE e.work_id = wi.work_id AND e.media_type = 'video' AND `+itemNotHiddenSQL("w", "e")+`
          AND (e.ordinal < wi.ordinal OR (e.ordinal = wi.ordinal AND e.item_id <= wi.item_id))) AS episode_index,
       (SELECT COUNT(*) FROM v2_work_items e2
        WHERE e2.work_id = wi.work_id AND e2.media_type = 'video' AND `+itemNotHiddenSQL("w", "e2")+`) AS episode_count,
       p.position_ms, p.duration_ms, p.finished, p.revision, p.updated_at
FROM v2_video_progress p
JOIN v2_works w ON w.work_id = p.work_id AND w.kind = 'work'
JOIN v2_work_items wi ON wi.item_id = p.item_id AND wi.work_id = p.work_id AND wi.media_type = 'video'
WHERE p.user_id = ? AND p.work_id = ? AND `+itemNotHiddenSQL("w", "wi")+` AND `+workNotHiddenSQL("w")+`
ORDER BY p.updated_at DESC, p.item_id ASC
LIMIT 1`, userID, workID).Scan(
		&item.WorkID, &item.WorkTitle, &item.ItemID, &item.FileName, &item.Order,
		&item.EpisodeIndex, &item.EpisodeCount,
		&item.PositionMs, &item.DurationMs, &finished, &item.Revision, &item.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	item.Percent = videoPercent(item.PositionMs, item.DurationMs)
	item.Finished = finished || videoFinished(item.PositionMs, item.DurationMs)
	return &item, nil
}

// RecordHistory upserts the current user's activity row for one visible work.
// Stale epochs are ignored without error so in-flight writes cannot recreate
// cleared history; direct new activity may omit the epoch.
func (s *Store) RecordHistory(ctx context.Context, userID int64, input HistoryRecordInput) (*HistoryRecordResult, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	workID, err := validateWorkID(input.WorkID)
	if err != nil {
		return nil, err
	}
	if input.HistoryEpoch < 0 {
		return nil, fmt.Errorf("%w: historyEpoch must be >= 0", ErrInvalidParam)
	}
	kind := strings.TrimSpace(input.Kind)
	itemID := strings.TrimSpace(input.ItemID)
	switch kind {
	case "view", "image", "comic", "video":
	default:
		return nil, fmt.Errorf("%w: unsupported history kind %q", ErrInvalidParam, input.Kind)
	}
	favDB, err := s.requireHistoryDB()
	if err != nil {
		return nil, err
	}
	tx, err := beginUserWrite(ctx, favDB, userID)
	if err != nil {
		return nil, fmt.Errorf("begin history transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if _, _, err := requireVisibleWork(ctx, tx, workID); err != nil {
		return nil, err
	}
	switch kind {
	case "view":
		itemID = ""
	case "image":
		if _, _, err := requireVisibleImageItem(ctx, tx, workID, itemID); err != nil {
			return nil, err
		}
	case "video":
		if itemID, err = validateItemID(itemID); err != nil {
			return nil, err
		}
		if err := requireVisibleVideoItem(ctx, tx, workID, itemID); err != nil {
			return nil, err
		}
	case "comic":
		if _, err := requireVisibleComic(ctx, tx, workID); err != nil {
			return nil, err
		}
		total, err := comicPageCount(ctx, tx, workID)
		if err != nil {
			return nil, err
		}
		if total <= 0 {
			return nil, ErrNotFound
		}
	}
	epoch, _, err := historyEpochFor(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if input.HistoryEpoch > 0 && input.HistoryEpoch != epoch {
		return &HistoryRecordResult{Recorded: false, Stale: true, HistoryEpoch: epoch}, nil
	}
	now := time.Now().UTC().Format(progressTimeLayout)
	if err := upsertHistoryTx(ctx, tx, userID, workID, kind, itemID, now, kind == "view"); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit history: %w", err)
	}
	committed = true
	return &HistoryRecordResult{Recorded: true, Stale: false, HistoryEpoch: epoch, ActivityAt: now}, nil
}

// ListHistory returns the current user's unified visible activity history.
// Progress details come from the existing progress tables and are attached
// even when the activity kind is view/image.
func (s *Store) ListHistory(ctx context.Context, userID int64, historyType string, page, pageSize int) (*HistoryListResult, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	historyDB, err := s.requireHistoryDB()
	if err != nil {
		return nil, err
	}
	historyType, err = normalizeHistoryType(historyType)
	if err != nil {
		return nil, err
	}
	page, pageSize, err = normalizePage(page, pageSize)
	if err != nil {
		return nil, err
	}
	epoch, clearedAt, err := historyEpochFor(ctx, historyDB, userID)
	if err != nil {
		return nil, err
	}
	counts, err := historyCounts(ctx, historyDB, userID)
	if err != nil {
		return nil, err
	}
	result := &HistoryListResult{
		Items:        []HistoryItemDTO{},
		Total:        historyTypeTotal(counts, historyType),
		Page:         page,
		PageSize:     pageSize,
		Counts:       counts,
		HistoryEpoch: epoch,
		ClearedAt:    clearedAt,
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	if result.Total == 0 {
		return result, nil
	}
	offset := (page - 1) * pageSize
	rows, err := historyDB.QueryContext(ctx, `
SELECT h.work_id, w.title, w.category, h.kind, h.item_id, h.activity_at
FROM v2_user_history h
JOIN v2_works w ON w.work_id = h.work_id AND w.kind = 'work'
WHERE h.user_id = ? AND `+historyVisibleSQL("w", "h")+historyTypeClause(historyType)+`
ORDER BY h.activity_at DESC, h.work_id ASC
LIMIT ? OFFSET ?`, userID, pageSize, offset)
	if err != nil {
		return nil, err
	}
	type historyRow struct {
		workID, title, category, kind, itemID, activityAt string
	}
	raw := []historyRow{}
	for rows.Next() {
		var row historyRow
		if err := rows.Scan(&row.workID, &row.title, &row.category, &row.kind, &row.itemID, &row.activityAt); err != nil {
			rows.Close()
			return nil, err
		}
		raw = append(raw, row)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, row := range raw {
		item := HistoryItemDTO{
			WorkID:       row.workID,
			WorkTitle:    row.title,
			WorkCategory: row.category,
			Kind:         row.kind,
			ActivityAt:   row.activityAt,
		}
		switch row.kind {
		case "image":
			fileName, _, err := requireVisibleImageItem(ctx, historyDB, row.workID, row.itemID)
			if err != nil {
				return nil, err
			}
			item.ItemID = row.itemID
			item.FileName = fileName
		case "video":
			item.ItemID = row.itemID
			if err := historyDB.QueryRowContext(ctx, `
SELECT wi.file_name FROM v2_work_items wi
WHERE wi.work_id = ? AND wi.item_id = ? AND wi.media_type = 'video'`,
				row.workID, row.itemID).Scan(&item.FileName); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
		comic, err := getVisibleComicProgressItem(ctx, historyDB, userID, row.workID)
		if err != nil {
			return nil, err
		}
		video, err := getVisibleVideoProgressItem(ctx, historyDB, userID, row.workID)
		if err != nil {
			return nil, err
		}
		item.Comic = comic
		item.Video = video
		result.Items = append(result.Items, item)
	}
	return result, nil
}

// ClearHistory deletes only the current user's history rows and advances the
// user's history epoch. Favorites and progress tables are never touched.
func (s *Store) ClearHistory(ctx context.Context, userID int64) (*HistoryClearResult, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	historyDB, err := s.requireHistoryDB()
	if err != nil {
		return nil, err
	}
	tx, err := beginUserWrite(ctx, historyDB, userID)
	if err != nil {
		return nil, fmt.Errorf("begin clear history transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	epoch, _, err := historyEpochFor(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM v2_user_history WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	cleared, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(progressTimeLayout)
	next := epoch + 1
	if _, err := tx.ExecContext(ctx, `
INSERT INTO v2_user_history_state (user_id, epoch, cleared_at)
VALUES (?, ?, ?)
ON CONFLICT(user_id) DO UPDATE SET
    epoch = excluded.epoch,
    cleared_at = excluded.cleared_at`, userID, next, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit clear history: %w", err)
	}
	committed = true
	return &HistoryClearResult{Cleared: int(cleared), HistoryEpoch: next, ClearedAt: now}, nil
}

func continueCounts(ctx context.Context, q comicQueryer, userID int64) (ContinueCounts, error) {
	var counts ContinueCounts
	if err := q.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM v2_comic_progress p
JOIN v2_works w ON w.work_id = p.work_id AND w.kind = 'work' AND w.category = 'comic'
JOIN v2_comic_chapters c ON c.chapter_id = p.chapter_id AND c.work_id = p.work_id
JOIN v2_comic_pages pg ON pg.page_id = p.page_id AND pg.work_id = p.work_id AND pg.chapter_id = p.chapter_id
JOIN v2_work_items wi ON wi.item_id = pg.page_id AND wi.work_id = pg.work_id AND wi.media_type = 'image'
WHERE p.user_id = ? AND `+workNotHiddenSQL("w")+` AND `+itemNotHiddenSQL("w", "wi"), userID).Scan(&counts.Comic); err != nil {
		return counts, err
	}
	if err := q.QueryRowContext(ctx, `
SELECT COUNT(DISTINCT p.work_id)
FROM v2_video_progress p
JOIN v2_works w ON w.work_id = p.work_id AND w.kind = 'work'
JOIN v2_work_items wi ON wi.item_id = p.item_id AND wi.work_id = p.work_id AND wi.media_type = 'video'
WHERE p.user_id = ? AND `+itemNotHiddenSQL("w", "wi")+` AND `+workNotHiddenSQL("w"), userID).Scan(&counts.Video); err != nil {
		return counts, err
	}
	counts.All = counts.Comic + counts.Video
	return counts, nil
}

// ListContinue returns the unified continue-reading/watching list derived
// solely from visible comic and video progress rows, newest first per work.
func (s *Store) ListContinue(ctx context.Context, userID int64, continueType string, page, pageSize int) (*ContinueListResult, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	continueType, err := normalizeContinueType(continueType)
	if err != nil {
		return nil, err
	}
	page, pageSize, err = normalizePage(page, pageSize)
	if err != nil {
		return nil, err
	}
	progressDB, err := s.requireProgressDB()
	if err != nil {
		return nil, err
	}
	counts, err := continueCounts(ctx, progressDB, userID)
	if err != nil {
		return nil, err
	}
	result := &ContinueListResult{
		Items:    []ContinueItemDTO{},
		Page:     page,
		PageSize: pageSize,
		Counts:   counts,
	}
	switch continueType {
	case "comic":
		result.Total = counts.Comic
	case "video":
		result.Total = counts.Video
	default:
		result.Total = counts.All
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	if result.Total == 0 {
		return result, nil
	}
	comicSelect := `SELECT 'comic' AS kind, p.work_id AS work_id, p.updated_at AS updated_at
FROM v2_comic_progress p
JOIN v2_works w ON w.work_id = p.work_id AND w.kind = 'work' AND w.category = 'comic'
JOIN v2_comic_chapters c ON c.chapter_id = p.chapter_id AND c.work_id = p.work_id
JOIN v2_comic_pages pg ON pg.page_id = p.page_id AND pg.work_id = p.work_id AND pg.chapter_id = p.chapter_id
JOIN v2_work_items wi ON wi.item_id = pg.page_id AND wi.work_id = pg.work_id AND wi.media_type = 'image'
WHERE p.user_id = ? AND ` + workNotHiddenSQL("w") + ` AND ` + itemNotHiddenSQL("w", "wi")
	videoSelect := `SELECT 'video' AS kind, p.work_id AS work_id, MAX(p.updated_at) AS updated_at
FROM v2_video_progress p
JOIN v2_works w ON w.work_id = p.work_id AND w.kind = 'work'
JOIN v2_work_items wi ON wi.item_id = p.item_id AND wi.work_id = p.work_id AND wi.media_type = 'video'
WHERE p.user_id = ? AND ` + itemNotHiddenSQL("w", "wi") + ` AND ` + workNotHiddenSQL("w") + `
GROUP BY p.work_id`
	offset := (page - 1) * pageSize
	var query string
	var args []any
	switch continueType {
	case "comic":
		query = comicSelect + ` ORDER BY updated_at DESC, work_id ASC LIMIT ? OFFSET ?`
		args = []any{userID, pageSize, offset}
	case "video":
		query = videoSelect + ` ORDER BY updated_at DESC, work_id ASC LIMIT ? OFFSET ?`
		args = []any{userID, pageSize, offset}
	default:
		query = comicSelect + ` UNION ALL ` + videoSelect + `
ORDER BY updated_at DESC, kind ASC, work_id ASC
LIMIT ? OFFSET ?`
		args = []any{userID, userID, pageSize, offset}
	}
	rows, err := progressDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	type continueRow struct {
		kind, workID, updatedAt string
	}
	raw := []continueRow{}
	for rows.Next() {
		var row continueRow
		if err := rows.Scan(&row.kind, &row.workID, &row.updatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		raw = append(raw, row)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, row := range raw {
		item := ContinueItemDTO{Kind: row.kind, WorkID: row.workID, UpdatedAt: row.updatedAt}
		if row.kind == "comic" {
			comic, err := getVisibleComicProgressItem(ctx, progressDB, userID, row.workID)
			if err != nil {
				return nil, err
			}
			if comic == nil {
				continue
			}
			item.WorkTitle = comic.WorkTitle
			item.Comic = comic
		} else {
			video, err := getVisibleVideoProgressItem(ctx, progressDB, userID, row.workID)
			if err != nil {
				return nil, err
			}
			if video == nil {
				continue
			}
			item.WorkTitle = video.WorkTitle
			item.Video = video
		}
		result.Items = append(result.Items, item)
	}
	return result, nil
}

// GetUserSummary returns visible-only navigation counts and the current
// history epoch for the authenticated user.
func (s *Store) GetUserSummary(ctx context.Context, userID int64) (*UserSummaryDTO, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	userDB, err := s.requireFavoritesDB()
	if err != nil {
		return nil, err
	}
	favorites, err := favoriteCounts(ctx, userDB, userID)
	if err != nil {
		return nil, err
	}
	history, err := historyCounts(ctx, userDB, userID)
	if err != nil {
		return nil, err
	}
	continues, err := continueCounts(ctx, userDB, userID)
	if err != nil {
		return nil, err
	}
	epoch, clearedAt, err := historyEpochFor(ctx, userDB, userID)
	if err != nil {
		return nil, err
	}
	return &UserSummaryDTO{
		Favorites: UserSummaryFavorites{
			Total:  favorites.All,
			Works:  favorites.Works,
			Images: favorites.Images,
		},
		History: UserSummaryHistory{
			Total:  history.All,
			Comic:  history.Comic,
			Video:  history.Video,
			Image:  history.Image,
			View:   history.View,
			Browse: history.Browse,
		},
		Continue: UserSummaryContinue{
			Total: continues.All,
			Comic: continues.Comic,
			Video: continues.Video,
		},
		HistoryEpoch: epoch,
		ClearedAt:    clearedAt,
	}, nil
}
