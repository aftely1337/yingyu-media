package v2

import (
	"context"
	"database/sql"
	"errors"
)

// VisibleVideoPath is one visible video item path used only by the bounded
// idle prewarmer. It never leaves the server.
type VisibleVideoPath struct {
	WorkID   string
	ItemID   string
	Path     string
	FileName string
}

// ListVisibleVideoPaths returns visible local video items in a stable order so
// optional idle prewarming can bound its work with LIMIT/OFFSET.
func (s *Store) ListVisibleVideoPaths(ctx context.Context, limit, offset int) ([]VisibleVideoPath, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT wi.work_id, wi.item_id, wi.path, wi.file_name
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE wi.media_type = 'video'
  AND `+itemNotHiddenSQL("w", "wi")+`
  AND `+workNotHiddenSQL("w")+`
ORDER BY wi.work_id, wi.ordinal
LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]VisibleVideoPath, 0, limit)
	for rows.Next() {
		var item VisibleVideoPath
		if err := rows.Scan(&item.WorkID, &item.ItemID, &item.Path, &item.FileName); err != nil {
			return nil, err
		}
		if ValidateRelPath(item.Path) != nil {
			continue
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return items, nil
}
