package v2

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"math/rand/v2"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nianzhibai/91/backend/internal/monitor"
	"modernc.org/sqlite"
)

// VideoListParams selects one page of the flat visible video list. Every
// filter is applied to the same strict-eligible display tables used by video
// playback, so counts and items cannot diverge from what can actually play.
type VideoListParams struct {
	Query        string
	Tag          string
	Category     string
	TreeCategory string
	SubjectID    string
	SeriesID     string
	CollectionID string
	Scope        string
	Sort         string
	Search       WorkSearch
	Page         int
	PageSize     int
	UserID       int64
	// All returns every matching row (used only for duration sorting in the
	// card service). Callers outside this package should leave it false.
	All bool
}

const videoListFrom = `FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
LEFT JOIN v2_subjects s ON s.subject_id = w.subject_id
LEFT JOIN v2_series se ON se.series_id = w.series_id
LEFT JOIN v2_video_progress p ON p.user_id = ? AND p.work_id = wi.work_id AND p.item_id = wi.item_id`

// A single-file work has no public directory of its own. Never fall back
// to an ancestor of the work or search beyond the displayed label.
func publicVideoFolder(target, rel string) string {
	if target == "" || !strings.HasPrefix(rel, target+"/") || ValidateRelPath(rel) != nil || strings.HasPrefix(rel, ".") || strings.Contains(rel, "/.") {
		return ""
	}
	return videoFolderLabel(rel)
}

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("v2_public_folder", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		target, _ := args[0].(string)
		rel, _ := args[1].(string)
		return publicVideoFolder(target, rel), nil
	})
}

const manifestFolderSQL = `v2_public_folder(w.target_rel, wi.path)`

// Local ingestion uses one work per file. Its containing path is private
// until an administrator approves a separate public label.
const videoFolderSQL = `CASE WHEN wi.phase = '` + ingestPhase + `' THEN wi.public_folder
 ELSE ` + manifestFolderSQL + ` END`

var videoListSelect = `SELECT wi.item_id, wi.work_id, w.title, wi.file_name, wi.path, ` + videoFolderSQL + `,
       w.category, w.tree_category, wi.size_bytes, wi.ordinal, wi.mtime_ns, wi.inode,
       COALESCE(s.subject_id, ''), COALESCE(s.subject_type, ''), COALESCE(s.display_name, ''),
       COALESCE(se.series_id, ''), COALESCE(se.title, ''),
       (SELECT COUNT(*) FROM v2_work_items x
         WHERE x.work_id = wi.work_id AND x.media_type = 'video' AND ` + itemNotHiddenSQL("w", "x") + `
           AND (x.ordinal < wi.ordinal OR (x.ordinal = wi.ordinal AND x.item_id <= wi.item_id))),
       (SELECT COUNT(*) FROM v2_work_items x
         WHERE x.work_id = wi.work_id AND x.media_type = 'video' AND ` + itemNotHiddenSQL("w", "x") + `),
       COALESCE((SELECT last_revision FROM v2_video_progress_clock c
                  WHERE c.user_id = ? AND c.work_id = wi.work_id), 0),
       p.position_ms, p.duration_ms, p.finished, p.revision, p.updated_at
` + videoListFrom

func videoWhere(params VideoListParams) (string, []any) {
	clauses := []string{`wi.media_type = 'video'`, itemNotHiddenSQL("w", "wi")}
	args := []any{}
	if q := strings.TrimSpace(params.Query); q != "" {
		q = strings.ToLower(q)
		clauses = append(clauses, `(instr(lower(wi.file_name), ?) OR instr(lower(w.title), ?)
            OR instr(lower(w.category), ?) OR instr(lower(w.tree_category), ?)
            OR instr(lower(s.display_name), ?) OR instr(lower(se.title), ?)
            OR instr(lower(`+videoFolderSQL+`), ?))`)
		args = append(args, q, q, q, q, q, q, q)
	}
	tag := strings.TrimSpace(params.Tag)
	if tag == "" {
		tag = strings.TrimSpace(params.Search.Tag)
	}
	if v := tag; v != "" {
		clauses = append(clauses, `(w.tree_category = ? COLLATE NOCASE OR w.category = ? COLLATE NOCASE
			OR COALESCE(s.top_level_tag, '') = ? COLLATE NOCASE OR COALESCE(s.main_tag, '') = ? COLLATE NOCASE
			OR COALESCE(s.author, '') = ? COLLATE NOCASE OR COALESCE(s.display_name, '') = ? COLLATE NOCASE
			OR EXISTS (SELECT 1 FROM v2_series se2 WHERE se2.series_id = w.series_id AND se2.tree_category = ? COLLATE NOCASE))`)
		args = append(args, v, v, v, v, v, v, v)
	}
	if v := strings.TrimSpace(params.Category); v != "" {
		clauses = append(clauses, `w.category = ?`)
		args = append(args, v)
	}
	if v := strings.TrimSpace(params.TreeCategory); v != "" {
		clauses = append(clauses, `w.tree_category = ?`)
		args = append(args, v)
	}
	if v := strings.TrimSpace(params.SubjectID); v != "" {
		clauses = append(clauses, `w.subject_id = ?`)
		args = append(args, v)
	}
	if v := strings.TrimSpace(params.SeriesID); v != "" {
		clauses = append(clauses, `w.series_id = ?`)
		args = append(args, v)
	}
	return strings.Join(clauses, " AND "), args
}

func videoSearchOrder(params VideoListParams, fallback string) (string, []any, error) {
	key := strings.TrimSpace(params.Sort)
	q := strings.ToLower(strings.TrimSpace(params.Query))
	if key != "" && key != "relevance" {
		return videoOrderBy(key, params.Search.Seed)
	}
	if q == "" {
		return videoOrderBy(fallback, params.Search.Seed)
	}
	// Direct item hits outrank work-wide matches before pagination.
	return `CASE
        WHEN lower(wi.file_name) = ? THEN 0
        WHEN instr(lower(wi.file_name), ? || '.') = 1 THEN 1
        WHEN instr(lower(wi.file_name), ?) = 1 THEN 2
        WHEN instr(lower(wi.file_name), ?) THEN 3
        WHEN lower(w.title) = ? THEN 4
        WHEN instr(lower(w.title), ?) THEN 5
        WHEN instr(lower(` + videoFolderSQL + `), ?) THEN 6
        ELSE 7 END, lower(w.title), wi.work_id, wi.ordinal, wi.item_id`, []any{q, q, q, q, q, q, q}, nil
}

func videoOrderBy(sortKey, seed string) (string, []any, error) {
	switch strings.TrimSpace(sortKey) {
	case "", "title":
		return `LOWER(w.title) ASC, wi.path ASC, wi.item_id ASC`, nil, nil
	case "-title":
		return `LOWER(w.title) DESC, wi.path DESC, wi.item_id ASC`, nil, nil
	case "latest":
		return `wi.mtime_ns DESC, wi.work_id ASC, wi.ordinal ASC, wi.item_id ASC`, nil, nil
	case "hot":
		return `(SELECT COUNT(*) FROM v2_video_reactions r WHERE r.work_id = wi.work_id AND r.item_id = wi.item_id AND r.reaction = 'like') DESC, wi.mtime_ns DESC, wi.item_id ASC`, nil, nil
	case "recommend":
		// Bounded popularity tiers let newer files surface alongside popular ones,
		// matching the work-level recommendation rule while staying per item.
		return `MIN(3, (SELECT COUNT(*) FROM v2_video_reactions r WHERE r.work_id = wi.work_id AND r.item_id = wi.item_id AND r.reaction = 'like')) DESC, wi.mtime_ns DESC, wi.item_id ASC`, nil, nil
	case "recent":
		return `CASE WHEN p.updated_at IS NULL OR p.updated_at = '' THEN 1 ELSE 0 END ASC, p.updated_at DESC, wi.mtime_ns DESC, wi.item_id ASC`, nil, nil
	case "random":
		seedValue := uint64(0)
		if strings.TrimSpace(seed) != "" {
			parsed, err := strconv.ParseUint(strings.TrimSpace(seed), 10, 32)
			if err != nil {
				return "", nil, fmt.Errorf("%w: invalid seed", ErrInvalidParam)
			}
			seedValue = parsed
		}
		// Seeded permutation, independent of page/offset; item id breaks ties.
		return `((wi.rowid * 1103515245 + ?) % 2147483647 * ((wi.rowid * 48271 + ?) % 2147483647)) % 2147483647, wi.item_id ASC`, []any{int64(seedValue), int64(seedValue)}, nil
	case "id":
		return `wi.item_id ASC`, nil, nil
	case "-id":
		return `wi.item_id DESC`, nil, nil
	case "size":
		return `wi.size_bytes DESC, wi.item_id ASC`, nil, nil
	case "-size":
		return `wi.size_bytes ASC, wi.item_id ASC`, nil, nil
	// The card service re-sorts duration pages from cached metadata; the SQL
	// order stays deterministic so the full set can be paged in Go.
	case "duration", "-duration":
		return `wi.item_id ASC`, nil, nil
	default:
		return "", nil, fmt.Errorf("%w: unsupported sort %q", ErrInvalidParam, sortKey)
	}
}

// videoFolderLabel returns only the leaf folder name so same-named files can be
// told apart without exposing library-relative or absolute paths.
func videoFolderLabel(relPath string) string {
	dir := path.Dir(relPath)
	if dir == "." || dir == "/" || dir == "" {
		return ""
	}
	label := path.Base(dir)
	if label == "." || label == "/" || label == ".." {
		return ""
	}
	const maxLabelRunes = 80
	if utf8.RuneCountInString(label) > maxLabelRunes {
		runes := []rune(label)
		label = string(runes[:maxLabelRunes]) + "…"
	}
	return label
}

// ListVisibleVideos returns visible local video files from every visible work,
// one row per file, ordered deterministically and paged by stable item id.
func (s *Store) ListVisibleVideos(ctx context.Context, params VideoListParams) (*VideoListResult, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	defer s.VideoListTime.Start(monitor.Query)()
	if params.UserID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	page, pageSize, err := normalizePage(params.Page, params.PageSize)
	if err != nil {
		return nil, err
	}
	orderBy, orderArgs, err := videoSearchOrder(params, "title")
	if err != nil {
		return nil, err
	}
	where, whereArgs, err := s.videoSearchWhere(ctx, params)
	if err != nil {
		return nil, err
	}
	result := &VideoListResult{
		Items:    []VideoListItemDTO{},
		Page:     page,
		PageSize: pageSize,
		UserID:   params.UserID,
	}
	countArgs := append([]any{params.UserID}, whereArgs...)
	result.Facets, result.Total, result.TotalBytes, err = s.videoListFacets(ctx, where, countArgs)
	if err != nil {
		return nil, err
	}
	if result.Total == 0 {
		return result, nil
	}
	result.TotalPages = totalPages(result.Total, pageSize)

	// Sort only rowids before computing public folders and episode counts.
	// Keep both steps in one statement so the page shares a visibility snapshot.
	query := videoListSelect
	args := []any{params.UserID, params.UserID}
	if params.All {
		query += ` WHERE ` + where
		args = append(args, whereArgs...)
	} else {
		query += ` WHERE wi.media_type = 'video' AND wi.rowid IN (SELECT wi.rowid ` + videoListFrom + ` WHERE ` + where + ` ORDER BY ` + orderBy + ` LIMIT ? OFFSET ?)`
		args = append(args, countArgs...)
		args = append(args, orderArgs...)
		args = append(args, pageSize, (page-1)*pageSize)
	}
	query += ` ORDER BY ` + orderBy
	args = append(args, orderArgs...)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		item, err := scanVideoListItem(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		result.Items = append(result.Items, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := s.fillVideoItemReactions(ctx, params.UserID, result.Items); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) videoListFacets(ctx context.Context, where string, args []any) (VideoListFacets, int, int64, error) {
	facets := VideoListFacets{Categories: []FacetValue{}, TreeCategories: []FacetValue{}, Tags: []FacetValue{}}
	// Evaluate search and visibility once for all aggregates. A tag may appear
	// in more than one field of the same video.
	rows, err := s.db.QueryContext(ctx, `WITH matched AS MATERIALIZED (
        SELECT wi.item_id, wi.size_bytes, w.category, w.tree_category, s.top_level_tag, s.main_tag, s.author
        `+videoListFrom+` WHERE `+where+`
    )
    SELECT 'total' AS kind, '' AS value, COUNT(*) AS n, COALESCE(SUM(size_bytes),0) FROM matched
    UNION ALL SELECT 'category', category, COUNT(*), 0 FROM matched GROUP BY category
    UNION ALL SELECT 'tree', tree_category, COUNT(*), 0 FROM matched WHERE tree_category <> '' GROUP BY tree_category
    UNION ALL SELECT 'tag', t.value, COUNT(DISTINCT item_id), 0 FROM matched
        CROSS JOIN json_each(json_array(tree_category, category, top_level_tag, main_tag, author)) t
        WHERE t.value <> '' GROUP BY t.value
    ORDER BY kind, n DESC, value`, args...)
	if err != nil {
		return facets, 0, 0, err
	}
	defer rows.Close()
	var total int
	var bytes int64
	for rows.Next() {
		var kind string
		var item FacetValue
		var size int64
		if err := rows.Scan(&kind, &item.Value, &item.Count, &size); err != nil {
			return facets, 0, 0, err
		}
		switch kind {
		case "total":
			total, bytes = item.Count, size
		case "category":
			facets.Categories = append(facets.Categories, item)
		case "tree":
			facets.TreeCategories = append(facets.TreeCategories, item)
		case "tag":
			facets.Tags = append(facets.Tags, item)
		}
	}
	return facets, total, bytes, rows.Err()
}

// VisibleVideoFeed is the immutable ordered id snapshot behind one home feed
// round or search result. Only stable visible video item ids are carried; the
// HTTP layer pages it through ListVisibleVideosByIDs.
type VisibleVideoFeed struct {
	Reasons    map[string]string
	IDs        []string
	Total      int
	TotalBytes int64
	Facets     VideoListFacets
}

// BuildVisibleVideoFeed snapshots the ordered visible video item ids for a home
// feed kind: recommend ranks a fresh local round (filtered rounds shuffle), latest
// orders by file mtime descending, and list applies the requested sort (hot by
// default). All kinds share the strict visibility and filter clauses of the
// flat list.
func (s *Store) BuildVisibleVideoFeed(ctx context.Context, params VideoListParams, kind string) (*VisibleVideoFeed, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	if params.UserID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	kind = strings.TrimSpace(kind)
	if kind == "" {
		kind = "recommend"
	}
	var orderBy string
	var orderArgs []any
	var err error
	switch kind {
	case "recommend":
		orderBy, orderArgs, err = videoOrderBy("id", "")
	case "latest":
		orderBy, orderArgs, err = videoOrderBy("latest", "")
	case "list":
		orderBy, orderArgs, err = videoSearchOrder(params, "hot")
	default:
		return nil, fmt.Errorf("%w: unsupported feed kind %q", ErrInvalidParam, kind)
	}
	if err != nil {
		return nil, err
	}
	where, whereArgs, err := s.videoSearchWhere(ctx, params)
	if err != nil {
		return nil, err
	}
	countArgs := append([]any{params.UserID}, whereArgs...)
	feed := &VisibleVideoFeed{IDs: []string{}}
	feed.Facets, feed.Total, feed.TotalBytes, err = s.videoListFacets(ctx, where, countArgs)
	if err != nil {
		return nil, err
	}
	if kind == "recommend" && len(whereArgs) == 0 && params.Sort == "" {
		return feed, s.personalRound(ctx, params.UserID, where, feed)
	}
	queryArgs := append(append([]any{}, countArgs...), orderArgs...)
	rows, err := s.db.QueryContext(ctx,
		`SELECT wi.item_id `+videoListFrom+` WHERE `+where+` ORDER BY `+orderBy,
		queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var itemID string
		if err := rows.Scan(&itemID); err != nil {
			return nil, err
		}
		feed.IDs = append(feed.IDs, itemID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if kind == "recommend" {
		rand.Shuffle(len(feed.IDs), func(i, j int) { feed.IDs[i], feed.IDs[j] = feed.IDs[j], feed.IDs[i] })
	}
	return feed, nil
}

// ListVisibleVideosByIDs returns the visible video items for the given stable
// item ids in the caller's order. Ids that are hidden, non-video or unknown are
// omitted rather than reported.
func (s *Store) ListVisibleVideosByIDs(ctx context.Context, userID int64, itemIDs []string) ([]VideoListItemDTO, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	out := make([]VideoListItemDTO, 0, len(itemIDs))
	if len(itemIDs) == 0 {
		return out, nil
	}
	unique := make([]string, 0, len(itemIDs))
	seen := make(map[string]struct{}, len(itemIDs))
	for _, id := range itemIDs {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	found := make(map[string]VideoListItemDTO, len(unique))
	const chunkSize = 400
	for start := 0; start < len(unique); start += chunkSize {
		end := start + chunkSize
		if end > len(unique) {
			end = len(unique)
		}
		chunk := unique[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		query := videoListSelect + ` WHERE wi.media_type = 'video' AND wi.item_id IN (` + placeholders + `) AND ` + itemNotHiddenSQL("w", "wi")
		args := make([]any, 0, len(chunk)+2)
		args = append(args, userID, userID)
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := s.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			item, err := scanVideoListItem(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			found[item.ItemID] = item
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	for _, id := range itemIDs {
		if item, ok := found[id]; ok {
			out = append(out, item)
		}
	}
	if err := s.fillVideoItemReactions(ctx, userID, out); err != nil {
		return nil, err
	}
	return out, nil
}

func scanVideoListItem(scanner rowScanner) (VideoListItemDTO, error) {
	var item VideoListItemDTO
	var relPath string
	var subjectID, subjectType, subjectName, seriesID, seriesTitle string
	var positionMs, progressDurationMs, progressRevision sql.NullInt64
	var finished sql.NullBool
	var updatedAt sql.NullString
	if err := scanner.Scan(
		&item.ItemID, &item.WorkID, &item.WorkTitle, &item.FileName, &relPath, &item.Folder,
		&item.Category, &item.TreeCategory, &item.SizeBytes, &item.Order, &item.mtimeNS, &item.inode,
		&subjectID, &subjectType, &subjectName, &seriesID, &seriesTitle,
		&item.EpisodeIndex, &item.EpisodeCount,
		&item.Progress.Revision,
		&positionMs, &progressDurationMs, &finished, &progressRevision, &updatedAt,
	); err != nil {
		return VideoListItemDTO{}, err
	}

	item.relPath = relPath
	item.Quality = "unknown"
	if subjectID != "" {
		item.Subject = &SubjectRef{SubjectID: subjectID, SubjectType: subjectType, DisplayName: subjectName}
	}
	if seriesID != "" {
		item.Series = &SeriesRef{SeriesID: seriesID, Title: seriesTitle}
	}
	item.Progress.WorkID = item.WorkID
	item.Progress.ItemID = item.ItemID
	if positionMs.Valid {
		item.Progress.PositionMs = positionMs.Int64
		item.Progress.DurationMs = progressDurationMs.Int64
		item.Progress.Finished = finished.Bool
		item.Progress.Percent = videoPercent(item.Progress.PositionMs, item.Progress.DurationMs)
		item.Progress.UpdatedAt = updatedAt.String
		item.Progress.Saved = true
		if progressRevision.Int64 > item.Progress.Revision {
			item.Progress.Revision = progressRevision.Int64
		}
	}
	if item.Progress.DurationMs > 0 {
		item.DurationMs = item.Progress.DurationMs
		item.DurationState = "ready"
	} else {
		item.DurationMs = 0
		item.DurationState = "pending"
	}
	return item, nil
}

// ListVisibleVideoSourcesForWork returns up to limit visible video items of a
// work in display order. It backs the work-cover fallback for video-only works
// and mixed works whose image items are unreadable.
func (s *Store) ListVisibleVideoSourcesForWork(ctx context.Context, workID string, limit int) ([]VideoSource, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	workID, err := validateWorkID(workID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 8 {
		limit = 3
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT wi.work_id, wi.item_id, wi.path, wi.size_bytes, wi.mtime_ns, wi.inode, wi.phase, wi.dev,
       w.title, wi.file_name, wi.ordinal
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE wi.work_id = ? AND wi.media_type = 'video'
  AND `+itemNotHiddenSQL("w", "wi")+`
ORDER BY wi.ordinal ASC, wi.item_id ASC
LIMIT ?`, workID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VideoSource{}
	for rows.Next() {
		var src VideoSource
		if err := rows.Scan(
			&src.WorkID, &src.ItemID, &src.Path, &src.SizeBytes, &src.MtimeNS, &src.Inode, &src.phase, &src.dev,
			&src.WorkTitle, &src.FileName, &src.Order,
		); err != nil {
			return nil, err
		}
		if ValidateRelPath(src.Path) != nil {
			continue
		}
		out = append(out, src)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// LegacyVideoIDForPath maps a visible item path back to the legacy video id so
// an already generated local thumbnail can be reused. Empty means no eligible
// mapping exists.
func (s *Store) LegacyVideoIDForPath(ctx context.Context, relPath string) (string, error) {
	if s == nil || s.db == nil {
		return "", errors.New("v2 store is not open")
	}
	if ValidateRelPath(relPath) != nil {
		return "", nil
	}
	var legacyID string
	err := s.db.QueryRowContext(ctx, `
SELECT legacy_video_id FROM v2_path_mappings
WHERE new_rel = ? AND display_eligible = 1`, relPath).Scan(&legacyID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(legacyID), nil
}
