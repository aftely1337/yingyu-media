package v2

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrProgressConflict    = errors.New("v2: comic progress conflict")
	ErrProgressUnavailable = errors.New("v2: comic progress storage unavailable")
)

const (
	ComicPageWindowDefault = 20
	ComicPageWindowMax     = 50
	progressTimeLayout     = "2006-01-02T15:04:05.000000000Z"
)

type comicQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *Store) requireProgressDB() (*sql.DB, error) {
	if s == nil || s.favDB == nil {
		if s != nil && s.favErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrProgressUnavailable, s.favErr)
		}
		return nil, ErrProgressUnavailable
	}
	return s.favDB, nil
}

func comicPercent(globalIndex, totalPages int) int {
	if totalPages <= 0 || globalIndex < 0 {
		return 0
	}
	if globalIndex >= totalPages-1 {
		return 100
	}
	return (globalIndex + 1) * 100 / totalPages
}

func comicFinished(globalIndex, totalPages int) bool {
	return totalPages > 0 && globalIndex >= totalPages-1
}

func comicPageCount(ctx context.Context, q comicQueryer, workID string) (int, error) {
	var total int
	err := q.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM v2_comic_pages pg
JOIN v2_comic_chapters c ON c.chapter_id = pg.chapter_id AND c.work_id = pg.work_id
JOIN v2_work_items wi ON wi.item_id = pg.page_id AND wi.work_id = pg.work_id AND wi.media_type = 'image'
WHERE pg.work_id = ?`, workID).Scan(&total)
	return total, err
}

func requireVisibleComic(ctx context.Context, q comicQueryer, workID string) (string, error) {
	var title string
	err := q.QueryRowContext(ctx,
		`SELECT w.title FROM v2_works w WHERE w.work_id = ? AND w.kind = 'work' AND w.category = 'comic' AND `+workNotHiddenSQL("w"),
		workID).Scan(&title)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return title, nil
}

// GetComic returns the verified chapter and page structure for one visible
// comic work. The response never contains filesystem paths or hidden ids.
func (s *Store) GetComic(ctx context.Context, workID string) (*ComicDTO, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	workID, err := validateWorkID(workID)
	if err != nil {
		return nil, err
	}
	title, err := requireVisibleComic(ctx, s.db, workID)
	if err != nil {
		return nil, err
	}
	total, err := comicPageCount(ctx, s.db, workID)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT c.chapter_id, c.chapter_index, c.title, c.page_count, c.start_page, c.evidence,
       COALESCE((
           SELECT pg.page_id
           FROM v2_comic_pages pg
           JOIN v2_work_items wi ON wi.item_id = pg.page_id AND wi.work_id = pg.work_id AND wi.media_type = 'image'
           WHERE pg.work_id = c.work_id AND pg.chapter_id = c.chapter_id
           ORDER BY pg.page_index ASC
           LIMIT 1
       ), '')
FROM v2_comic_chapters c
WHERE c.work_id = ?
ORDER BY c.chapter_index ASC`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := &ComicDTO{
		WorkID:     workID,
		Title:      title,
		TotalPages: total,
		Evidence:   ComicEvidenceSingleVolume,
		Chapters:   []ComicChapterDTO{},
	}
	for rows.Next() {
		var chapter ComicChapterDTO
		var evidence string
		if err := rows.Scan(
			&chapter.ChapterID, &chapter.Index, &chapter.Title,
			&chapter.PageCount, &chapter.StartPage, &evidence, &chapter.StartPageID,
		); err != nil {
			return nil, err
		}
		if len(result.Chapters) == 0 && evidence != "" {
			result.Evidence = evidence
		}
		result.Chapters = append(result.Chapters, chapter)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	result.EvidenceNote = comicEvidenceNote(result.Evidence, len(result.Chapters), total)
	return result, nil
}

// ListComicPages returns one bounded window of pages in reading order so very
// long works are never truncated at a fixed item cap.
func (s *Store) ListComicPages(ctx context.Context, workID string, offset, limit int) (*ComicPagesResult, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	workID, err := validateWorkID(workID)
	if err != nil {
		return nil, err
	}
	if _, err := requireVisibleComic(ctx, s.db, workID); err != nil {
		return nil, err
	}
	if offset < 0 {
		return nil, fmt.Errorf("%w: offset must be >= 0", ErrInvalidParam)
	}
	if limit <= 0 {
		limit = ComicPageWindowDefault
	}
	if limit > ComicPageWindowMax {
		return nil, fmt.Errorf("%w: limit must be between 1 and %d", ErrInvalidParam, ComicPageWindowMax)
	}
	total, err := comicPageCount(ctx, s.db, workID)
	if err != nil {
		return nil, err
	}
	result := &ComicPagesResult{
		WorkID: workID,
		Total:  total,
		Offset: offset,
		Limit:  limit,
		Pages:  []ComicPageDTO{},
	}
	if offset >= total {
		return result, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT pg.page_id, pg.work_id, pg.chapter_id, pg.page_index, pg.global_index, wi.file_name
FROM v2_comic_pages pg
JOIN v2_comic_chapters c ON c.chapter_id = pg.chapter_id AND c.work_id = pg.work_id
JOIN v2_work_items wi ON wi.item_id = pg.page_id AND wi.work_id = pg.work_id AND wi.media_type = 'image'
WHERE pg.work_id = ?
ORDER BY pg.global_index ASC
LIMIT ? OFFSET ?`, workID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var page ComicPageDTO
		if err := rows.Scan(
			&page.PageID, &page.WorkID, &page.ChapterID,
			&page.PageIndex, &page.GlobalIndex, &page.FileName,
		); err != nil {
			return nil, err
		}
		result.Pages = append(result.Pages, page)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// GetComicProgress returns the current user's saved position, or an unsaved
// DTO carrying the stored revision when no current page joins the visible
// reader index. Hidden or non-comic works are indistinguishable from unknown.
func (s *Store) GetComicProgress(ctx context.Context, userID int64, workID string) (*ComicProgressDTO, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	workID, err := validateWorkID(workID)
	if err != nil {
		return nil, err
	}
	progressDB, err := s.requireProgressDB()
	if err != nil {
		return nil, err
	}
	if _, err := requireVisibleComic(ctx, progressDB, workID); err != nil {
		return nil, err
	}
	total, err := comicPageCount(ctx, progressDB, workID)
	if err != nil {
		return nil, err
	}
	result := &ComicProgressDTO{
		WorkID:       workID,
		GlobalIndex:  -1,
		PageIndex:    -1,
		ChapterIndex: -1,
		TotalPages:   total,
	}
	var storedChapter, storedPage, updatedAt string
	var revision int64
	err = progressDB.QueryRowContext(ctx, `
SELECT chapter_id, page_id, revision, updated_at
FROM v2_comic_progress
WHERE user_id = ? AND work_id = ?`, userID, workID).Scan(&storedChapter, &storedPage, &revision, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	result.Revision = revision
	result.UpdatedAt = updatedAt
	var globalIndex, pageIndex, chapterIndex int
	err = progressDB.QueryRowContext(ctx, `
SELECT pg.global_index, pg.page_index, c.chapter_index
FROM v2_comic_pages pg
JOIN v2_comic_chapters c ON c.chapter_id = pg.chapter_id AND c.work_id = pg.work_id
JOIN v2_work_items wi ON wi.item_id = pg.page_id AND wi.work_id = pg.work_id AND wi.media_type = 'image'
WHERE pg.work_id = ? AND pg.chapter_id = ? AND pg.page_id = ?`,
		workID, storedChapter, storedPage).Scan(&globalIndex, &pageIndex, &chapterIndex)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	result.ChapterID = storedChapter
	result.PageID = storedPage
	result.GlobalIndex = globalIndex
	result.PageIndex = pageIndex
	result.ChapterIndex = chapterIndex
	result.Percent = comicPercent(globalIndex, total)
	result.Finished = comicFinished(globalIndex, total)
	result.Saved = true
	return result, nil
}

// SaveComicProgress atomically validates the page against the visible comic
// index and advances the stored revision. A delayed write with an older or
// equal revision is rejected with ErrProgressConflict and cannot overwrite a
// newer chapter/page.
func (s *Store) SaveComicProgress(ctx context.Context, userID int64, workID string, input ComicProgressInput) (*ComicProgressDTO, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	workID, err := validateWorkID(workID)
	if err != nil {
		return nil, err
	}
	chapterID := strings.TrimSpace(input.ChapterID)
	pageID := strings.TrimSpace(input.PageID)
	if !chapterIDPattern.MatchString(chapterID) || !itemIDPattern.MatchString(pageID) {
		return nil, ErrNotFound
	}
	if input.Revision <= 0 {
		return nil, fmt.Errorf("%w: revision must be >= 1", ErrInvalidParam)
	}
	if input.HistoryEpoch < 0 {
		return nil, fmt.Errorf("%w: historyEpoch must be >= 0", ErrInvalidParam)
	}
	progressDB, err := s.requireProgressDB()
	if err != nil {
		return nil, err
	}
	tx, err := beginUserWrite(ctx, progressDB, userID)
	if err != nil {
		return nil, fmt.Errorf("begin comic progress transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if _, err := requireVisibleComic(ctx, tx, workID); err != nil {
		return nil, err
	}
	var globalIndex, pageIndex, chapterIndex, total int
	err = tx.QueryRowContext(ctx, `
SELECT pg.global_index, pg.page_index, c.chapter_index,
       (SELECT COUNT(*)
        FROM v2_comic_pages p2
        JOIN v2_work_items wi2 ON wi2.item_id = p2.page_id AND wi2.work_id = p2.work_id AND wi2.media_type = 'image'
        WHERE p2.work_id = pg.work_id)
FROM v2_comic_pages pg
JOIN v2_comic_chapters c ON c.chapter_id = pg.chapter_id AND c.work_id = pg.work_id
JOIN v2_work_items wi ON wi.item_id = pg.page_id AND wi.work_id = pg.work_id AND wi.media_type = 'image'
WHERE pg.work_id = ? AND pg.chapter_id = ? AND pg.page_id = ?`,
		workID, chapterID, pageID).Scan(&globalIndex, &pageIndex, &chapterIndex, &total)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(progressTimeLayout)
	result, err := tx.ExecContext(ctx, `
INSERT INTO v2_comic_progress (user_id, work_id, chapter_id, page_id, revision, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(user_id, work_id) DO UPDATE SET
    chapter_id = excluded.chapter_id,
    page_id = excluded.page_id,
    revision = excluded.revision,
    updated_at = excluded.updated_at
WHERE excluded.revision > v2_comic_progress.revision`,
		userID, workID, chapterID, pageID, input.Revision, now)
	if err != nil {
		return nil, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, ErrProgressConflict
	}
	if err := refreshHistoryFromProgress(ctx, tx, userID, workID, "comic", pageID, now, input.HistoryEpoch); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit comic progress: %w", err)
	}
	committed = true
	return &ComicProgressDTO{
		WorkID:       workID,
		ChapterID:    chapterID,
		PageID:       pageID,
		GlobalIndex:  globalIndex,
		PageIndex:    pageIndex,
		ChapterIndex: chapterIndex,
		TotalPages:   total,
		Percent:      comicPercent(globalIndex, total),
		Finished:     comicFinished(globalIndex, total),
		Revision:     input.Revision,
		UpdatedAt:    now,
		Saved:        true,
	}, nil
}

// ListComicProgress returns the current user's reading history, newest first.
// Rows whose work, chapter, page or image item is no longer visible are
// filtered out by the joins without deleting the stored progress.
func (s *Store) ListComicProgress(ctx context.Context, userID int64, page, pageSize int) (*ComicProgressListResult, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	progressDB, err := s.requireProgressDB()
	if err != nil {
		return nil, err
	}
	page, pageSize, err = normalizePage(page, pageSize)
	if err != nil {
		return nil, err
	}
	from := `FROM v2_comic_progress p
	JOIN v2_works w ON w.work_id = p.work_id AND w.kind = 'work' AND w.category = 'comic'
	JOIN v2_comic_chapters c ON c.chapter_id = p.chapter_id AND c.work_id = p.work_id
	JOIN v2_comic_pages pg ON pg.page_id = p.page_id AND pg.work_id = p.work_id AND pg.chapter_id = p.chapter_id
	JOIN v2_work_items wi ON wi.item_id = pg.page_id AND wi.work_id = pg.work_id AND wi.media_type = 'image'
	WHERE p.user_id = ? AND ` + itemNotHiddenSQL("w", "wi") + ` AND ` + workNotHiddenSQL("w")
	result := &ComicProgressListResult{
		Items:    []ComicProgressItemDTO{},
		Page:     page,
		PageSize: pageSize,
	}
	if err := progressDB.QueryRowContext(ctx, `SELECT COUNT(*) `+from, userID).Scan(&result.Total); err != nil {
		return nil, err
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	if result.Total == 0 {
		return result, nil
	}
	offset := (page - 1) * pageSize
	rows, err := progressDB.QueryContext(ctx, `
SELECT p.work_id, w.title, p.chapter_id, c.title, c.chapter_index,
       (SELECT COUNT(*) FROM v2_comic_chapters c2 WHERE c2.work_id = p.work_id),
       p.page_id, pg.global_index, pg.page_index,
       (SELECT COUNT(*)
        FROM v2_comic_pages p2
        JOIN v2_work_items wi2 ON wi2.item_id = p2.page_id AND wi2.work_id = p2.work_id AND wi2.media_type = 'image'
        WHERE p2.work_id = p.work_id),
       p.revision, p.updated_at
`+from+`
ORDER BY p.updated_at DESC, p.work_id ASC
LIMIT ? OFFSET ?`, userID, pageSize, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item ComicProgressItemDTO
		if err := rows.Scan(
			&item.WorkID, &item.WorkTitle, &item.ChapterID, &item.ChapterTitle, &item.ChapterIndex,
			&item.ChapterCount, &item.PageID, &item.GlobalIndex, &item.PageIndex,
			&item.TotalPages, &item.Revision, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		item.Percent = comicPercent(item.GlobalIndex, item.TotalPages)
		item.Finished = comicFinished(item.GlobalIndex, item.TotalPages)
		result.Items = append(result.Items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
