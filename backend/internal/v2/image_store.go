package v2

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ImageSource is the internal, non-serialized locator for one visible image
// item. Path is a canonical library-relative path and must never be placed in
// an API response, error message or log line.
type ImageSource struct {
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

func validateWorkID(workID string) (string, error) {
	workID = strings.TrimSpace(workID)
	if !resourceIDPattern.MatchString(workID) {
		return "", ErrNotFound
	}
	return workID, nil
}

func validateItemID(itemID string) (string, error) {
	itemID = strings.TrimSpace(itemID)
	if !itemIDPattern.MatchString(itemID) {
		return "", ErrNotFound
	}
	return itemID, nil
}

// GetVisibleImageSource resolves one visible image item by stable work and item
// ids. Display tables already contain only strict-eligible records; the joins
// additionally enforce kind='work', ownership and media_type='image' so a
// hidden work, a collection id, a non-image item or a cross-work item id is
// indistinguishable from an unknown id.
func (s *Store) GetVisibleImageSource(ctx context.Context, workID, itemID string) (*ImageSource, error) {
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
	var src ImageSource
	err = s.db.QueryRowContext(ctx, `
SELECT wi.work_id, wi.item_id, wi.path, wi.size_bytes, wi.mtime_ns, wi.inode, wi.phase, wi.dev,
       w.title, wi.file_name, wi.ordinal
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE w.work_id = ? AND wi.item_id = ? AND wi.work_id = w.work_id AND wi.media_type = 'image'
  AND `+itemNotHiddenSQL("w", "wi")+` AND `+workNotHiddenSQL("w"),
		workID, itemID).Scan(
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

// ListVisibleImageSources returns visible image items of a visible work in
// display order. It is used by the cover endpoint to fall through missing or
// unreadable leading images without exposing any filesystem detail.
func (s *Store) ListVisibleImageSources(ctx context.Context, workID string, limit int) ([]ImageSource, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	workID, err := validateWorkID(workID)
	if err != nil {
		return nil, err
	}
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT 1 FROM v2_works w WHERE w.work_id = ? AND w.kind = 'work' AND `+workNotHiddenSQL("w"), workID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if limit <= 0 || limit > 50 {
		limit = 8
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT wi.work_id, wi.item_id, wi.path, wi.size_bytes, wi.mtime_ns, wi.inode, wi.phase, wi.dev,
       w.title, wi.file_name, wi.ordinal
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
LEFT JOIN v2_admin_work_overrides o ON o.work_id = w.work_id
WHERE w.work_id = ? AND wi.media_type = 'image'
  AND `+itemNotHiddenSQL("w", "wi")+` AND `+workNotHiddenSQL("w")+`
ORDER BY CASE WHEN o.cover_item_id = wi.item_id THEN 0 ELSE 1 END,
         wi.ordinal ASC, wi.item_id ASC
LIMIT ?`, workID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ImageSource{}
	for rows.Next() {
		var src ImageSource
		if err := rows.Scan(
			&src.WorkID, &src.ItemID, &src.Path, &src.SizeBytes, &src.MtimeNS, &src.Inode, &src.phase, &src.dev,
			&src.WorkTitle, &src.FileName, &src.Order,
		); err != nil {
			return nil, err
		}
		if err := ValidateRelPath(src.Path); err != nil {
			continue
		}
		out = append(out, src)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) requireFavoritesDB() (*sql.DB, error) {
	if s == nil || s.favDB == nil {
		if s != nil && s.favErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrFavoritesUnavailable, s.favErr)
		}
		return nil, ErrFavoritesUnavailable
	}
	return s.favDB, nil
}

// ListImageFavorites returns the current user's favorites that still join to
// visible image items. Orphaned rows survive reimports in the database, but are
// never returned until the item becomes visible again.
func (s *Store) ListImageFavorites(ctx context.Context, userID int64, page, pageSize int) (*ImageFavoriteListResult, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	favDB, err := s.requireFavoritesDB()
	if err != nil {
		return nil, err
	}
	page, pageSize, err = normalizePage(page, pageSize)
	if err != nil {
		return nil, err
	}
	from := `FROM v2_image_favorites f
	JOIN v2_works w ON w.work_id = f.work_id AND w.kind = 'work'
	JOIN v2_work_items wi ON wi.item_id = f.item_id AND wi.work_id = f.work_id AND wi.media_type = 'image'
	WHERE f.user_id = ? AND ` + itemNotHiddenSQL("w", "wi") + ` AND ` + workNotHiddenSQL("w")
	result := &ImageFavoriteListResult{
		Items:    []ImageFavoriteDTO{},
		Page:     page,
		PageSize: pageSize,
	}
	if err := favDB.QueryRowContext(ctx, `SELECT COUNT(*) `+from, userID).Scan(&result.Total); err != nil {
		return nil, err
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	offset := (page - 1) * pageSize
	rows, err := favDB.QueryContext(ctx, `
SELECT f.item_id, f.work_id, w.title, wi.file_name, wi.ordinal, f.created_at
`+from+`
ORDER BY f.created_at DESC, f.item_id ASC
LIMIT ? OFFSET ?`, userID, pageSize, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item ImageFavoriteDTO
		if err := rows.Scan(&item.ItemID, &item.WorkID, &item.WorkTitle, &item.FileName, &item.Order, &item.CreatedAt); err != nil {
			return nil, err
		}
		result.Items = append(result.Items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// SetImageFavorite idempotently favorites one visible image item for userID.
func (s *Store) SetImageFavorite(ctx context.Context, userID int64, workID, itemID string) (*ImageFavoriteDTO, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	src, err := s.GetVisibleImageSource(ctx, workID, itemID)
	if err != nil {
		return nil, err
	}
	favDB, err := s.requireFavoritesDB()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := execUserWrite(ctx, favDB, userID, `
INSERT INTO v2_image_favorites (user_id, work_id, item_id, created_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(user_id, item_id) DO NOTHING`, userID, src.WorkID, src.ItemID, now); err != nil {
		return nil, err
	}
	var createdAt string
	if err := favDB.QueryRowContext(ctx,
		`SELECT created_at FROM v2_image_favorites WHERE user_id = ? AND item_id = ?`,
		userID, src.ItemID).Scan(&createdAt); err != nil {
		return nil, err
	}
	return &ImageFavoriteDTO{
		ItemID:    src.ItemID,
		WorkID:    src.WorkID,
		WorkTitle: src.WorkTitle,
		FileName:  src.FileName,
		Order:     src.Order,
		CreatedAt: createdAt,
	}, nil
}

// DeleteImageFavorite removes a favorite for a visible image item. Deleting a
// hidden or mismatched item returns ErrNotFound, matching every other direct
// lookup.
func (s *Store) DeleteImageFavorite(ctx context.Context, userID int64, workID, itemID string) (*ImageFavoriteState, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	src, err := s.GetVisibleImageSource(ctx, workID, itemID)
	if err != nil {
		return nil, err
	}
	favDB, err := s.requireFavoritesDB()
	if err != nil {
		return nil, err
	}
	if _, err := execUserWrite(ctx, favDB, userID,
		`DELETE FROM v2_image_favorites WHERE user_id = ? AND item_id = ?`,
		userID, src.ItemID); err != nil {
		return nil, err
	}
	return &ImageFavoriteState{ItemID: src.ItemID, WorkID: src.WorkID, Favorited: false}, nil
}
