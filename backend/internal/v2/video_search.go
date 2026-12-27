package v2

import (
	"context"
	"fmt"
	"strings"
)

// videoSearchWhere combines the existing flat-video predicates with the same
// work-level scope and personal filters used by /api/works, then freezes
// cache-dependent per-item duration/quality matches before count, facets,
// ordering and pagination. Every predicate applies to the same visible video
// row and its owning work, so mixed works and multi-episode works are returned
// as independent visible items without ever paging works first.
func (s *Store) videoSearchWhere(ctx context.Context, params VideoListParams) (string, []any, error) {
	if err := params.Search.validate(params.UserID); err != nil {
		return "", nil, err
	}
	scope := strings.TrimSpace(params.Scope)
	switch scope {
	case "", "all", "local":
		// V2 display tables only contain strictly admitted local works, so the
		// local library scope is the same visible set as all.
		scope = ""
	case "favorites", "history":
		if params.UserID <= 0 {
			return "", nil, fmt.Errorf("%w: user id is required for scope %q", ErrInvalidParam, scope)
		}
	default:
		return "", nil, fmt.Errorf("%w: unsupported scope %q", ErrInvalidParam, params.Scope)
	}

	where, args := videoWhere(params)
	workClauses, workArgs := workWhere(WorkListParams{
		CollectionID: params.CollectionID,
		Scope:        scope,
		UserID:       params.UserID,
	})
	where += " AND " + workClauses
	args = append(args, workArgs...)

	f := params.Search
	if f.Watched != "" {
		predicate := `EXISTS (SELECT 1 FROM v2_user_history h WHERE h.user_id=? AND h.work_id=w.work_id AND ` + historyVisibleSQL("w", "h") + `)`
		if f.Watched == "no" {
			predicate = "NOT " + predicate
		}
		where += " AND " + predicate
		args = append(args, params.UserID)
	}
	if f.Favorite != "" {
		predicate := `EXISTS (SELECT 1 FROM v2_image_favorites f WHERE f.user_id=? AND f.work_id=w.work_id AND f.item_id='work:' || w.work_id)`
		if f.Favorite == "no" {
			predicate = "NOT " + predicate
		}
		where += " AND " + predicate
		args = append(args, params.UserID)
	}
	if f.Source != "" {
		comparison := " IN "
		if f.Source == "local" {
			comparison = " NOT IN "
		}
		mapped := `EXISTS (SELECT 1 FROM v2_path_mappings m WHERE m.new_rel=wi.path AND m.display_eligible=1 AND m.legacy_video_id<>'' AND m.legacy_video_id NOT IN (SELECT value FROM json_each(?)) AND m.legacy_video_id` + comparison + `(SELECT value FROM json_each(?)))`
		// Incremental local imports have no legacy mapping.
		if f.Source == "local" {
			where += ` AND (wi.phase=? OR ` + mapped + `)`
			args = append(args, ingestPhase)
		} else {
			where += " AND " + mapped
		}
		args = append(args, jsonIDs(f.ExcludedIDs), jsonIDs(f.DownloadIDs))
	}

	// Duration and quality are per-file metadata. Evaluate cached/progress
	// values once over the same visible candidates, then pin the matched item
	// ids so count, facets, sort and paging all describe that exact set.
	if f.Duration == "" && f.Quality == "" {
		return where, args, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT wi.item_id, wi.work_id, wi.path, wi.size_bytes, wi.mtime_ns, wi.inode, COALESCE(p.duration_ms,0) `+videoListFrom+` WHERE `+where,
		append([]any{params.UserID}, args...)...)
	if err != nil {
		return "", nil, err
	}
	type candidate struct {
		video VideoSource
		ms    int64
	}
	candidates := []candidate{}
	for rows.Next() {
		var c candidate
		v := &c.video
		if err := rows.Scan(&v.ItemID, &v.WorkID, &v.Path, &v.SizeBytes, &v.MtimeNS, &v.Inode, &c.ms); err != nil {
			rows.Close()
			return "", nil, err
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", nil, err
	}
	if err := rows.Close(); err != nil {
		return "", nil, err
	}
	ids := make([]string, 0)
	for _, c := range candidates {
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
		ms, pixels := f.Cards.searchMeta(c.video, c.ms, f.Quality != "")
		duration, quality := videoBuckets(ms, pixels)
		if (f.Duration == "" || duration == f.Duration) && (f.Quality == "" || quality == f.Quality) {
			ids = append(ids, c.video.ItemID)
		}
	}
	where += ` AND wi.item_id IN (SELECT value FROM json_each(?))`
	args = append(args, jsonIDs(ids))
	return where, args, nil
}
