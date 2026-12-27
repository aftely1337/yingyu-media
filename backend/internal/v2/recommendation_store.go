package v2

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const (
	defaultVideoRecommendationLimit = 12
	maxVideoRecommendationLimit     = 24
)

// VideoRecommendationDTO is one related visible video item suggested beside a
// work. It carries only display metadata and stable ids; stored paths and
// upstream locations are never exposed.
type VideoRecommendationDTO struct {
	WorkID       string `json:"workId"`
	ItemID       string `json:"itemId"`
	WorkTitle    string `json:"workTitle"`
	FileName     string `json:"fileName"`
	Folder       string `json:"folder"`
	Category     string `json:"category"`
	TreeCategory string `json:"treeCategory"`
	SizeBytes    int64  `json:"sizeBytes"`
	EpisodeIndex int    `json:"episodeIndex"`
	EpisodeCount int    `json:"episodeCount"`
	Reason       string `json:"reason"`
}

// VideoRecommendationsResult is the ordered related-video rail for one work.
type VideoRecommendationsResult struct {
	WorkID string                   `json:"workId"`
	Items  []VideoRecommendationDTO `json:"items"`
	Total  int                      `json:"total"`
}

// GetVideoRecommendations returns visible video items related to workID by
// shared series, collection, subject/author, tree category or category. The
// current work, hidden works and hidden items are excluded; at most one item
// per related work is returned, ranked by relationship strength then newest
// file mtime with stable item-id tie-breaking.
func (s *Store) GetVideoRecommendations(ctx context.Context, userID int64, workID string, limit int) (*VideoRecommendationsResult, error) {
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
	if limit <= 0 {
		limit = defaultVideoRecommendationLimit
	}
	if limit > maxVideoRecommendationLimit {
		limit = maxVideoRecommendationLimit
	}
	if _, err := requireVisibleVideoWork(ctx, s.db, workID); err != nil {
		return nil, err
	}
	var subjectID, seriesID, category, treeCategory string
	err = s.db.QueryRowContext(ctx, `
SELECT COALESCE(w.subject_id, ''), COALESCE(w.series_id, ''), w.category, w.tree_category
FROM v2_works w
WHERE w.work_id = ? AND w.kind = 'work'`, workID).Scan(&subjectID, &seriesID, &category, &treeCategory)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	fetchLimit := limit * 6
	if fetchLimit < 24 {
		fetchLimit = 24
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT * FROM (
	SELECT wi.work_id, wi.item_id, w.title, wi.file_name, `+videoFolderSQL+`,
	       w.category, w.tree_category, wi.size_bytes, wi.mtime_ns,
	       (SELECT COUNT(*) FROM v2_work_items x
	         WHERE x.work_id = wi.work_id AND x.media_type = 'video' AND `+itemNotHiddenSQL("w", "x")+`
	           AND (x.ordinal < wi.ordinal OR (x.ordinal = wi.ordinal AND x.item_id <= wi.item_id))) AS episode_index,
	       (SELECT COUNT(*) FROM v2_work_items x
	         WHERE x.work_id = wi.work_id AND x.media_type = 'video' AND `+itemNotHiddenSQL("w", "x")+`) AS episode_count,
	       CASE WHEN w.subject_id = ? AND w.subject_id <> '' THEN 1 ELSE 0 END AS same_subject,
	       CASE WHEN w.series_id = ? AND w.series_id <> '' THEN 1 ELSE 0 END AS same_series,
	       CASE WHEN EXISTS (
	           SELECT 1 FROM v2_collection_works c1
	           JOIN v2_collection_works c2 ON c2.collection_id = c1.collection_id
	           WHERE c1.work_id = ? AND c2.work_id = w.work_id) THEN 1 ELSE 0 END AS same_collection,
	       CASE WHEN w.tree_category = ? AND w.tree_category <> '' THEN 1 ELSE 0 END AS same_tree,
	       CASE WHEN w.category = ? AND w.category <> '' THEN 1 ELSE 0 END AS same_category
	FROM v2_work_items wi
	JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
	WHERE wi.media_type = 'video'
	  AND w.work_id <> ?
	  AND `+itemNotHiddenSQL("w", "wi")+`
) WHERE (same_subject + same_series + same_collection + same_tree + same_category) > 0
ORDER BY (same_subject * 4 + same_series * 16 + same_collection * 8 + same_tree * 2 + same_category) DESC,
         mtime_ns DESC, item_id ASC
LIMIT ?`,
		subjectID, seriesID, workID, treeCategory, category, workID, fetchLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := &VideoRecommendationsResult{WorkID: workID, Items: []VideoRecommendationDTO{}}
	seenWorks := map[string]struct{}{workID: {}}
	for rows.Next() {
		var item VideoRecommendationDTO
		var mtimeNS int64
		var sameSubject, sameSeries, sameCollection, sameTree, sameCategory int
		if err := rows.Scan(
			&item.WorkID, &item.ItemID, &item.WorkTitle, &item.FileName, &item.Folder,
			&item.Category, &item.TreeCategory, &item.SizeBytes, &mtimeNS,
			&item.EpisodeIndex, &item.EpisodeCount,
			&sameSubject, &sameSeries, &sameCollection, &sameTree, &sameCategory,
		); err != nil {
			return nil, err
		}
		if _, ok := seenWorks[item.WorkID]; ok {
			continue
		}
		seenWorks[item.WorkID] = struct{}{}

		switch {
		case sameSeries == 1:
			item.Reason = "同系列"
		case sameCollection == 1:
			item.Reason = "同合集"
		case sameSubject == 1:
			item.Reason = "同作者"
		case sameTree == 1:
			item.Reason = "同分类"
		default:
			item.Reason = "同类型"
		}
		result.Items = append(result.Items, item)
		if len(result.Items) >= limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	result.Total = len(result.Items)
	return result, nil
}
