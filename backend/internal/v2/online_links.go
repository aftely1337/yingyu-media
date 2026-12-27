package v2

import (
	"context"
	"errors"
	"strings"
)

// LegacyVideoMapping reports whether a legacy catalog video id belongs to the
// migrated library and whether its new item is visible through the strict
// display tables. Found is true even when the mapping was excluded, so callers
// can fail closed instead of falling back to the old video link.
type LegacyVideoMapping struct {
	Found   bool
	Visible bool
	WorkID  string
	ItemID  string
}

// ResolveLegacyVideoMapping looks up a legacy video id in the import mappings
// and requires both an eligible mapping and a visible work item.
func (s *Store) ResolveLegacyVideoMapping(ctx context.Context, legacyVideoID string) (LegacyVideoMapping, error) {
	if s == nil || s.db == nil {
		return LegacyVideoMapping{}, errors.New("v2 store is not open")
	}
	legacyVideoID = strings.TrimSpace(legacyVideoID)
	if legacyVideoID == "" {
		return LegacyVideoMapping{}, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT m.display_eligible,
       COALESCE(wi.work_id, ''), COALESCE(wi.item_id, ''),
       COALESCE(w.work_id, '')
FROM v2_path_mappings m
LEFT JOIN v2_work_items wi ON wi.path = m.new_rel AND wi.media_type = 'video'
LEFT JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE m.legacy_video_id = ?`, legacyVideoID)
	if err != nil {
		return LegacyVideoMapping{}, err
	}
	defer rows.Close()
	var result LegacyVideoMapping
	for rows.Next() {
		var eligible int
		var workID, itemID, visibleWorkID string
		if err := rows.Scan(&eligible, &workID, &itemID, &visibleWorkID); err != nil {
			return LegacyVideoMapping{}, err
		}
		result.Found = true
		if eligible == 1 && workID != "" && itemID != "" && visibleWorkID != "" {
			result.Visible = true
			result.WorkID = workID
			result.ItemID = itemID
		}
	}
	if err := rows.Err(); err != nil {
		return LegacyVideoMapping{}, err
	}
	if result.Visible {
		result.Found = true
	}
	return result, nil
}

// LegacyVideoIDsForWork returns only the eligible legacy video ids whose new
// item path is still present in this visible work. Excluded mappings and
// hidden items never appear.
func (s *Store) LegacyVideoIDsForWork(ctx context.Context, workID string) ([]string, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	workID = strings.TrimSpace(workID)
	if !resourceIDPattern.MatchString(workID) {
		return nil, ErrNotFound
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT DISTINCT m.legacy_video_id
FROM v2_path_mappings m
JOIN v2_work_items wi ON wi.path = m.new_rel AND wi.media_type = 'video'
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE wi.work_id = ? AND m.display_eligible = 1 AND m.legacy_video_id != ''
ORDER BY m.legacy_video_id`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}
