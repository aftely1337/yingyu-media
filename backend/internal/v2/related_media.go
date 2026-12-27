package v2

import "context"

type RelatedMedia struct {
	WorkID string `json:"workId"`
	Title  string `json:"title"`
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

// Keep a separate quota for each format, including mixed works. Do not
// expose relation titles or paths from invisible collection members.
func (s *Store) RelatedMedia(ctx context.Context, id string) ([]RelatedMedia, error) {
	id, err := validateWorkID(id)
	if err != nil {
		return nil, err
	}
	if _, _, err = requireVisibleWork(ctx, s.db, id); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `WITH related AS (
 SELECT w.work_id,w.title,w.category,
 CASE WHEN w.series_id<>'' AND w.series_id=a.series_id THEN 1
 WHEN w.subject_id<>'' AND w.subject_id=a.subject_id THEN 2
 WHEN EXISTS (SELECT 1 FROM v2_collection_works x JOIN v2_collection_works y ON y.collection_id=x.collection_id
 JOIN v2_works g ON g.work_id=x.collection_id WHERE x.work_id=a.work_id AND y.work_id=w.work_id AND `+workNotHiddenSQL("g")+`) THEN 3
 WHEN EXISTS (SELECT 1 FROM v2_work_relations r WHERE r.work_id=a.work_id AND r.related_work_id=w.work_id) THEN 4
 WHEN a.tree_category<>'' AND a.tree_category=w.tree_category THEN 5
 WHEN a.category<>'' AND a.category=w.category THEN 6 END AS priority
 FROM v2_works a JOIN v2_works w ON w.work_id<>a.work_id AND w.kind='work'
 WHERE a.work_id=? AND `+workNotHiddenSQL("a")+` AND `+workNotHiddenSQL("w")+`
 ), formats AS (
 SELECT r.*,CASE WHEN f.kind='image' AND r.category='comic' THEN 'comic' ELSE f.kind END AS media
 FROM related r CROSS JOIN (SELECT 'image' kind UNION ALL SELECT 'video') f
 WHERE priority IS NOT NULL AND EXISTS (SELECT 1 FROM v2_work_items i WHERE i.work_id=r.work_id AND i.media_type=f.kind AND `+itemNotHiddenSQL("r", "i")+`)
 ), ranked AS (SELECT *,row_number() OVER(PARTITION BY media ORDER BY priority,work_id) AS n FROM formats)
 SELECT work_id,title,media,priority FROM ranked WHERE n<=4 ORDER BY n,priority,media`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []RelatedMedia{}
	reasons := []string{"", "同系列", "同作者", "同合集", "关联作品", "相似分类", "同类型"}
	for rows.Next() {
		var item RelatedMedia
		var rank int
		if err := rows.Scan(&item.WorkID, &item.Title, &item.Kind, &rank); err != nil {
			return nil, err
		}
		item.Reason = reasons[rank]
		result = append(result, item)
	}
	return result, rows.Err()
}
