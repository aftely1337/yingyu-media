package v2

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
)

// WorkSearch keeps ranking independent from admission. Only server-side code
// supplies the catalog snapshot and cache reader, never URL parameters.
type WorkSearch struct {
	Duration, Quality, Watched, Favorite, Source string
	Seed, Tag                                    string
	Cards                                        *VideoCardService
	DownloadIDs                                  []string
	ExcludedIDs                                  []string
}

func (f WorkSearch) validate(userID int64) error {
	for _, field := range []struct{ name, value, choices string }{
		{"duration", f.Duration, "short medium long unknown"},
		{"quality", f.Quality, "sd hd fullhd uhd unknown"},
		{"watched", f.Watched, "yes no"}, {"favorite", f.Favorite, "yes no"},
		{"source", f.Source, "local download"},
	} {
		if field.value != "" && !slices.Contains(strings.Fields(field.choices), field.value) {
			return fmt.Errorf("%w: unsupported %s", ErrInvalidParam, field.name)
		}
	}
	if (f.Watched != "" || f.Favorite != "" || f.Duration != "") && userID <= 0 {
		return fmt.Errorf("%w: user id required", ErrInvalidParam)
	}
	if f.Seed != "" {
		if _, err := strconv.ParseUint(f.Seed, 10, 32); err != nil {
			return fmt.Errorf("%w: invalid seed", ErrInvalidParam)
		}
	}
	return nil
}

func jsonIDs(ids []string) string {
	if len(ids) == 0 {
		return "[]"
	}
	data, _ := json.Marshal(ids)
	return string(data)
}

// Only consult existing cache entries. Do not stat media, resolve paths or
// launch ffprobe during search. A changed signature is a cache miss.
func (s *VideoCardService) searchMeta(v VideoSource, duration int64, quality bool) (int64, int) {
	if s == nil || (duration > 0 && !quality) {
		return duration, 0
	}
	var entry videoMetaCacheEntry
	if raw, err := os.ReadFile(s.metaCachePath(videoSourceCacheKey(&v))); err == nil && json.Unmarshal(raw, &entry) == nil && entry.Status == "ready" {
		if duration <= 0 && entry.DurationMs > 0 {
			duration = entry.DurationMs
		}
		if entry.Width > 0 && entry.Height > 0 {
			return duration, min(entry.Width, entry.Height)
		}
	}
	if s.video != nil && s.video.stream != nil && (quality || duration <= 0) {
		size, mtime := strconv.FormatInt(v.SizeBytes, 10), strconv.FormatInt(v.MtimeNS, 10)
		sig := hashParts(v.Path, size, mtime, strconv.FormatInt(v.Inode, 10), size, mtime)
		if info, ok := s.video.stream.probes.Peek(sig); ok && info.HasVideo {
			if duration <= 0 && info.DurationMs > 0 {
				duration = info.DurationMs
			}
			return duration, min(info.Width, info.Height)
		}
	}
	return duration, 0
}

func videoQualityBucket(pixels int) string {
	switch {
	case pixels >= 2160:
		return "uhd"
	case pixels >= 1080:
		return "fullhd"
	case pixels >= 720:
		return "hd"
	case pixels > 0:
		return "sd"
	default:
		return "unknown"
	}
}

func videoBuckets(ms int64, pixels int) (string, string) {
	duration := "unknown"
	switch {
	case ms >= 1800000:
		duration = "long"
	case ms >= 300000:
		duration = "medium"
	case ms > 0:
		duration = "short"
	}
	return duration, videoQualityBucket(pixels)
}

// Match all file-level criteria on one visible file, even in mixed works.
// Materialize cache-dependent matches once before count, facets and paging.
func (s *Store) searchWhere(ctx context.Context, p WorkListParams) (string, []any, error) {
	where, args := workWhere(p)
	f := p.Search
	// Plain library listings keep the original work scope (including works
	// whose items are all hidden, with zero visible counts). Only item-level
	// search/filter criteria require a matching visible file.
	if strings.TrimSpace(p.MediaType) == "" && strings.TrimSpace(p.Query) == "" &&
		strings.TrimSpace(f.Tag) == "" && strings.TrimSpace(f.Source) == "" &&
		f.Duration == "" && f.Quality == "" && f.Watched == "" && f.Favorite == "" {
		return where, args, nil
	}
	if tag := strings.TrimSpace(f.Tag); tag != "" {
		where += ` AND (w.tree_category=? COLLATE NOCASE OR w.category=? COLLATE NOCASE OR s.top_level_tag=? COLLATE NOCASE OR s.main_tag=? COLLATE NOCASE OR s.author=? COLLATE NOCASE OR s.display_name=? COLLATE NOCASE OR se.tree_category=? COLLATE NOCASE)`
		args = append(args, tag, tag, tag, tag, tag, tag, tag)
	}
	if f.Watched != "" {
		predicate := `EXISTS (SELECT 1 FROM v2_user_history h WHERE h.user_id=? AND h.work_id=w.work_id AND ` + historyVisibleSQL("w", "h") + `)`
		if f.Watched == "no" {
			predicate = "NOT " + predicate
		}
		where += " AND " + predicate
		args = append(args, p.UserID)
	}
	if f.Favorite != "" {
		predicate := `EXISTS (SELECT 1 FROM v2_image_favorites f WHERE f.user_id=? AND f.work_id=w.work_id AND f.item_id='work:' || w.work_id)`
		if f.Favorite == "no" {
			predicate = "NOT " + predicate
		}
		where += " AND " + predicate
		args = append(args, p.UserID)
	}
	item := `wi.work_id=w.work_id AND ` + itemNotHiddenSQL("w", "wi")
	if media := strings.TrimSpace(p.MediaType); media != "" {
		if !validMediaType(media) {
			return "", nil, fmt.Errorf("%w: unsupported mediaType %q", ErrInvalidParam, media)
		}
		item += ` AND wi.media_type=?`
		args = append(args, media)
	}
	if q := strings.TrimSpace(p.Query); q != "" {
		like := "%" + escapeLike(q) + "%"
		item += ` AND (LOWER(w.title) LIKE ? ESCAPE '\' OR LOWER(wi.file_name) LIKE ? ESCAPE '\' OR LOWER(s.display_name) LIKE ? ESCAPE '\' OR LOWER(se.title) LIKE ? ESCAPE '\' OR LOWER(w.tree_category) LIKE ? ESCAPE '\' OR LOWER(w.category) LIKE ? ESCAPE '\')`
		args = append(args, like, like, like, like, like, like)
	}
	if f.Source == "download" {
		item += ` AND wi.media_type='video'`
	}
	if f.Source != "" {
		comparison := " IN "
		if f.Source == "local" {
			comparison = " NOT IN "
		}
		item += ` AND EXISTS (SELECT 1 FROM v2_path_mappings m WHERE m.new_rel=wi.path AND m.display_eligible=1 AND m.legacy_video_id<>'' AND m.legacy_video_id NOT IN (SELECT value FROM json_each(?)) AND m.legacy_video_id` + comparison + `(SELECT value FROM json_each(?)))`
		args = append(args, jsonIDs(f.ExcludedIDs), jsonIDs(f.DownloadIDs))
	}
	// Freeze membership once so counts and facets do not repeat a filename
	// scan or re-evaluate personal state while the page is being assembled.
	if f.Duration == "" && f.Quality == "" {
		rows, err := s.db.QueryContext(ctx, `SELECT w.work_id `+workFromJoin+` WHERE `+where+` AND EXISTS (SELECT 1 FROM v2_work_items wi WHERE `+item+`)`, args...)
		if err != nil {
			return "", nil, err
		}
		defer rows.Close()
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return "", nil, err
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			return "", nil, err
		}
		return matchedWorks(ids)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT wi.work_id, wi.item_id, wi.path, wi.size_bytes, wi.mtime_ns, wi.inode, COALESCE(p.duration_ms,0) `+workFromJoin+`
        JOIN v2_work_items wi ON wi.work_id=w.work_id
        LEFT JOIN v2_video_progress p ON p.user_id=? AND p.work_id=w.work_id AND p.item_id=wi.item_id
        WHERE wi.media_type='video' AND `+where+` AND `+item, append([]any{p.UserID}, args...)...)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	type candidate struct {
		video VideoSource
		ms    int64
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		v := &c.video
		if err := rows.Scan(&v.WorkID, &v.ItemID, &v.Path, &v.SizeBytes, &v.MtimeNS, &v.Inode, &c.ms); err != nil {
			return "", nil, err
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return "", nil, err
	}
	// Rows are exhausted: release the single read connection before cache I/O.
	matched := map[string]bool{}
	var ids []string
	for _, c := range candidates {
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
		v := c.video
		if matched[v.WorkID] {
			continue
		}
		ms, pixels := f.Cards.searchMeta(v, c.ms, f.Quality != "")
		duration, quality := videoBuckets(ms, pixels)
		if (f.Duration == "" || duration == f.Duration) && (f.Quality == "" || quality == f.Quality) {
			matched[v.WorkID] = true
			ids = append(ids, v.WorkID)
		}
	}
	return matchedWorks(ids)
}

func matchedWorks(ids []string) (string, []any, error) {
	return `w.kind='work' AND ` + workNotHiddenSQL("w") + ` AND w.work_id IN (SELECT value FROM json_each(?))`, []any{jsonIDs(ids)}, nil
}

func searchOrder(p WorkListParams) (string, []any, error) {
	latest := `(SELECT MAX(x.mtime_ns) FROM v2_work_items x WHERE x.work_id=w.work_id AND ` + itemNotHiddenSQL("w", "x") + `) DESC, w.work_id ASC`
	likes := `(SELECT COUNT(*) FROM v2_video_reactions r JOIN v2_work_items x ON x.item_id=r.item_id AND x.work_id=r.work_id WHERE r.work_id=w.work_id AND x.media_type='video' AND r.reaction='like' AND ` + itemNotHiddenSQL("w", "x") + `)`
	switch strings.TrimSpace(p.Sort) {
	case "latest":
		return latest, nil, nil
	case "hot":
		return likes + ` DESC, ` + latest, nil, nil
	case "recommend":
		// Bounded popularity tiers let fresh works surface alongside popular ones.
		return `MIN(3, ` + likes + `) DESC, ` + latest, nil, nil
	case "random":
		// Seeded permutation, independent of the page/offset; work ID breaks ties.
		seed, _ := strconv.ParseUint(p.Search.Seed, 10, 32)
		return `((w.rowid * 1103515245 + ?) % 2147483647 * ((w.rowid * 48271 + ?) % 2147483647)) % 2147483647, w.work_id`, []any{int64(seed), int64(seed)}, nil
	default:
		order, err := workOrderBy(p.Sort)
		return order, nil, err
	}
}
