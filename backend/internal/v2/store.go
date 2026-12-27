package v2

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

const (
	DefaultPageSize = 24
	MaxPageSize     = 100
)

var (
	ErrNotFound             = errors.New("v2: not found")
	ErrInvalidParam         = errors.New("v2: invalid parameter")
	ErrFavoritesUnavailable = errors.New("v2: favorites storage unavailable")
)

// Store provides read-only access to the isolated V2 SQLite database. Display
// tables only contain the strict eligible set; association queries join those
// same visible tables so excluded records cannot leak through counts, facets
// or relations.
type Store struct {
	VideoListTime Timing
	// db is the read-only handle used for every display query.
	db *sql.DB
	// favDB is a separate writable handle used only for per-user favorites.
	// Keeping it separate preserves query_only on all display reads.
	favDB  *sql.DB
	favErr error
}

// NewStore wraps an existing database handle. Callers are responsible for
// closing it when they own the handle. Favorites mutations are unavailable
// through a wrapped handle; use Open for the runtime store.
func NewStore(db *sql.DB) *Store {
	return &Store{db: db, favErr: ErrFavoritesUnavailable}
}

func openReadOnlyHandle(dbPath string) (*sql.DB, error) {
	if _, err := os.Stat(dbPath); err != nil {
		return nil, fmt.Errorf("stat v2 database: %w", err)
	}
	u := url.URL{Scheme: "file", Path: dbPath}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "query_only(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open v2 sqlite read-only: %w", err)
	}
	db.SetMaxOpenConns(1)
	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping v2 sqlite read-only: %w", err)
	}
	latest, err := LatestSchemaVersion()
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	version, err := CurrentSchemaVersion(ctx, db)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	if version != latest {
		_ = db.Close()
		return nil, schemaVersionError(version, latest)
	}
	return db, nil
}

// OpenReadOnly opens an existing V2 database without write access and verifies
// that its migration version is current. It never creates or migrates files.
func OpenReadOnly(dbPath string) (*Store, error) {
	dbPath = strings.TrimSpace(dbPath)
	if dbPath == "" {
		return nil, errors.New("v2 read-only store: db path is required")
	}
	db, err := openReadOnlyHandle(dbPath)
	if err != nil {
		return nil, err
	}
	return &Store{db: db, favErr: ErrFavoritesUnavailable}, nil
}

// Open opens the runtime V2 store: display reads use a query_only connection,
// while per-user favorites use a dedicated writable connection. If the
// favorites connection cannot be opened, display routes stay available and
// favorites return ErrFavoritesUnavailable.
func Open(dbPath string) (*Store, error) {
	dbPath = strings.TrimSpace(dbPath)
	if dbPath == "" {
		return nil, errors.New("v2 store: db path is required")
	}
	db, err := openReadOnlyHandle(dbPath)
	if err != nil {
		return nil, err
	}
	store := &Store{db: db}
	u := url.URL{Scheme: "file", Path: dbPath}
	q := u.Query()
	q.Set("mode", "rw")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_txlock", "immediate")
	u.RawQuery = q.Encode()
	favDB, err := sql.Open("sqlite", u.String())
	if err != nil {
		store.favErr = fmt.Errorf("open v2 favorites sqlite: %w", err)
		return store, nil
	}
	favDB.SetMaxOpenConns(1)
	if err := favDB.PingContext(context.Background()); err != nil {
		_ = favDB.Close()
		store.favErr = fmt.Errorf("ping v2 favorites sqlite: %w", err)
		return store, nil
	}
	store.favDB = favDB
	return store, nil
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	var errs []error
	if s.favDB != nil {
		if err := s.favDB.Close(); err != nil {
			errs = append(errs, err)
		}
		s.favDB = nil
	}
	if s.db != nil {
		if err := s.db.Close(); err != nil {
			errs = append(errs, err)
		}
		s.db = nil
	}
	return errors.Join(errs...)
}

func schemaVersionError(version, latest int) error {
	if version < latest {
		return fmt.Errorf("V2 数据库版本 %d，需升级到 %d。请停服并备份数据库后执行 v2import --mode migrate --db <V2数据库路径>，无需重新导入", version, latest)
	}
	return fmt.Errorf("V2 数据库版本 %d 高于本程序支持的 %d，请使用相应版本程序", version, latest)
}

// LatestSchemaVersion returns the highest embedded migration version.
func LatestSchemaVersion() (int, error) {
	migrations, err := loadEmbeddedMigrations()
	if err != nil {
		return 0, err
	}
	return migrations[len(migrations)-1].Version, nil
}

// WorkListParams are the supported read-only work filters.
type WorkListParams struct {
	Search       WorkSearch
	Query        string
	Category     string
	TreeCategory string
	MediaType    string
	SubjectID    string
	SeriesID     string
	CollectionID string
	Sort         string
	Scope        string
	UserID       int64
	Page         int
	PageSize     int
}

type WorkItemsParams struct {
	MediaType string
	Sort      string
	Page      int
	PageSize  int
}

type CollectionListParams struct {
	Query         string
	Kind          string
	Category      string
	TreeCategory  string
	SubjectID     string
	HasDirectOnly *bool
	Sort          string
	Page          int
	PageSize      int
}

type SubjectListParams struct {
	Query       string
	Type        string
	TopLevelTag string
	Sort        string
	Page        int
	PageSize    int
}

type SeriesListParams struct {
	Query        string
	TreeCategory string
	Sort         string
	Page         int
	PageSize     int
}

type rowScanner interface {
	Scan(dest ...any) error
}

var workSelectColumns = `w.work_id, w.kind, w.category, w.tree_category, w.title,
	` + visibleWorkItemCountSQL("w") + `, ` + visibleWorkItemBytesSQL("w") + `,
	COALESCE(s.subject_id, ''), COALESCE(s.subject_type, ''), COALESCE(s.display_name, ''),
	COALESCE(se.series_id, ''), COALESCE(se.title, '')`

const workFromJoin = `FROM v2_works w
	LEFT JOIN v2_subjects s ON s.subject_id = w.subject_id
	LEFT JOIN v2_series se ON se.series_id = w.series_id`

func scanWorkSummary(scanner rowScanner) (WorkSummary, error) {
	var item WorkSummary
	var subjectID, subjectType, subjectName, seriesID, seriesTitle string
	if err := scanner.Scan(
		&item.WorkID, &item.Kind, &item.Category, &item.TreeCategory, &item.Title,
		&item.ItemCount, &item.ItemBytes,
		&subjectID, &subjectType, &subjectName, &seriesID, &seriesTitle,
	); err != nil {
		return WorkSummary{}, err
	}
	item.MediaTypes = []MediaTypeCount{}
	item.Collections = []CollectionRef{}
	if subjectID != "" {
		item.Subject = &SubjectRef{SubjectID: subjectID, SubjectType: subjectType, DisplayName: subjectName}
	}
	if seriesID != "" {
		item.Series = &SeriesRef{SeriesID: seriesID, Title: seriesTitle}
	}
	return item, nil
}

func normalizePage(page, pageSize int) (int, int, error) {
	if page <= 0 {
		return 0, 0, fmt.Errorf("%w: page must be >= 1", ErrInvalidParam)
	}
	if pageSize <= 0 || pageSize > MaxPageSize {
		return 0, 0, fmt.Errorf("%w: pageSize must be between 1 and %d", ErrInvalidParam, MaxPageSize)
	}
	return page, pageSize, nil
}

func totalPages(total, pageSize int) int {
	if total <= 0 {
		return 0
	}
	return (total + pageSize - 1) / pageSize
}

func escapeLike(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(strings.ToLower(strings.TrimSpace(value)))
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func queryFacetValues(ctx context.Context, db *sql.DB, query string, args ...any) ([]FacetValue, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FacetValue{}
	for rows.Next() {
		var item FacetValue
		if err := rows.Scan(&item.Value, &item.Label, &item.Count); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func workWhere(params WorkListParams) (string, []any) {
	clauses := []string{`w.kind = 'work'`, workNotHiddenSQL("w")}
	args := []any{}
	if v := strings.TrimSpace(params.Category); v != "" {
		clauses = append(clauses, `w.category = ?`)
		args = append(args, v)
	}
	if v := strings.TrimSpace(params.TreeCategory); v != "" {
		clauses = append(clauses, `w.tree_category = ?`)
		args = append(args, v)
	}
	if v := strings.TrimSpace(params.MediaType); v != "" {
		if !validMediaType(v) {
			clauses = append(clauses, `1 = 0`)
		} else {
			clauses = append(clauses, `EXISTS (SELECT 1 FROM v2_work_items wi WHERE wi.work_id = w.work_id AND wi.media_type = ? AND `+itemNotHiddenSQL("w", "wi")+`)`)
			args = append(args, v)
		}
	}
	if v := strings.TrimSpace(params.SubjectID); v != "" {
		clauses = append(clauses, `EXISTS (SELECT 1 FROM v2_subjects s WHERE s.subject_id = w.subject_id AND s.subject_id = ?)`)
		args = append(args, v)
	}
	if v := strings.TrimSpace(params.SeriesID); v != "" {
		clauses = append(clauses, `EXISTS (SELECT 1 FROM v2_series se WHERE se.series_id = w.series_id AND se.series_id = ?)`)
		args = append(args, v)
	}
	if v := strings.TrimSpace(params.CollectionID); v != "" {
		clauses = append(clauses, `EXISTS (SELECT 1 FROM v2_collection_works cw JOIN v2_collections c ON c.collection_id = cw.collection_id WHERE cw.work_id = w.work_id AND cw.collection_id = ?)`)
		args = append(args, v)
	}
	switch strings.TrimSpace(params.Scope) {
	case "favorites":
		clauses = append(clauses, `EXISTS (
			SELECT 1 FROM v2_image_favorites f
			WHERE f.user_id = ? AND f.work_id = w.work_id
			  AND (f.item_id = 'work:' || f.work_id OR EXISTS (
				SELECT 1 FROM v2_work_items fwi
				WHERE fwi.item_id = f.item_id AND fwi.work_id = f.work_id AND fwi.media_type = 'image'
				  AND `+itemNotHiddenSQL("w", "fwi")+`)))`)
		args = append(args, params.UserID)
	case "history":
		clauses = append(clauses, `EXISTS (
			SELECT 1 FROM v2_user_history h
			WHERE h.user_id = ? AND h.work_id = w.work_id AND `+historyVisibleSQL("w", "h")+`)`)
		args = append(args, params.UserID)
	}
	return strings.Join(clauses, " AND "), args
}

func validMediaType(v string) bool {
	switch v {
	case "image", "video", "audio", "document", "archive", "other":
		return true
	default:
		return false
	}
}

func workOrderBy(sortKey string) (string, error) {
	switch strings.TrimSpace(sortKey) {
	case "", "title":
		return `w.title ASC, w.work_id ASC`, nil
	case "-title":
		return `w.title DESC, w.work_id ASC`, nil
	case "item_count":
		return visibleWorkItemCountSQL("w") + ` DESC, w.work_id ASC`, nil
	case "-item_count":
		return visibleWorkItemCountSQL("w") + ` ASC, w.work_id ASC`, nil
	case "item_bytes":
		return visibleWorkItemBytesSQL("w") + ` DESC, w.work_id ASC`, nil
	case "-item_bytes":
		return visibleWorkItemBytesSQL("w") + ` ASC, w.work_id ASC`, nil
	case "category":
		return `w.category ASC, w.title ASC, w.work_id ASC`, nil
	case "-category":
		return `w.category DESC, w.title ASC, w.work_id ASC`, nil
	case "id":
		return `w.work_id ASC`, nil
	case "-id":
		return `w.work_id DESC`, nil
	default:
		return "", fmt.Errorf("%w: unsupported sort %q", ErrInvalidParam, sortKey)
	}
}

func (s *Store) ListWorks(ctx context.Context, params WorkListParams) (*WorkListResult, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	page, pageSize, err := normalizePage(params.Page, params.PageSize)
	if err != nil {
		return nil, err
	}
	if err := params.Search.validate(params.UserID); err != nil {
		return nil, err
	}
	if media := strings.TrimSpace(params.MediaType); media != "" && !validMediaType(media) {
		return nil, fmt.Errorf("%w: unsupported mediaType %q", ErrInvalidParam, media)
	}
	orderBy, orderArgs, err := searchOrder(params)
	if err != nil {
		return nil, err
	}
	scope := strings.TrimSpace(params.Scope)
	switch scope {
	case "", "all", "local":
		// V2 display tables only contain strictly admitted local works, so
		// the local library scope is the same visible set as all.
		params.Scope = ""
	case "favorites", "history":
		if params.UserID <= 0 {
			return nil, fmt.Errorf("%w: user id is required for scope %q", ErrInvalidParam, scope)
		}
		params.Scope = scope
	default:
		return nil, fmt.Errorf("%w: unsupported scope %q", ErrInvalidParam, params.Scope)
	}
	where, args, err := s.searchWhere(ctx, params)
	if err != nil {
		return nil, err
	}
	result := &WorkListResult{
		Items:    []WorkSummary{},
		Page:     page,
		PageSize: pageSize,
		Facets: WorkFacets{
			Categories:     []FacetValue{},
			TreeCategories: []FacetValue{},
			MediaTypes:     []FacetValue{},
			Subjects:       []FacetValue{},
			Series:         []FacetValue{},
			Collections:    []FacetValue{},
		},
	}
	if err := s.loadWorkFacets(ctx, result, where, args); err != nil {
		return nil, err
	}
	if result.Total == 0 {
		return result, nil
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	offset := (page - 1) * pageSize
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+workSelectColumns+` `+workFromJoin+` WHERE `+where+` ORDER BY `+orderBy+` LIMIT ? OFFSET ?`,
		append(append(args[:len(args):len(args)], orderArgs...), pageSize, offset)...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		item, err := scanWorkSummary(rows)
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
	if err := s.loadWorkExtras(ctx, result.Items); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) loadWorkFacets(ctx context.Context, result *WorkListResult, where string, args []any) error {
	// Membership already excludes whole-work holds. Check item holds before
	// deduplicating each work's media types.
	rows, err := s.db.QueryContext(ctx, `WITH matched AS MATERIALIZED (
        SELECT w.work_id, w.category, w.tree_category `+workFromJoin+` WHERE `+where+`
    ), media AS (
        SELECT DISTINCT w.work_id, wi.media_type FROM matched w
        JOIN v2_work_items wi ON wi.work_id=w.work_id
        WHERE NOT EXISTS (SELECT 1 FROM v2_admin_hidden h WHERE h.work_id=w.work_id AND h.item_id=wi.item_id)
    )
    SELECT 'category' AS kind, category AS value, '' AS label, COUNT(*) AS n FROM matched GROUP BY category
    UNION ALL SELECT 'tree', tree_category, '', COUNT(*) FROM matched GROUP BY tree_category
    UNION ALL SELECT 'media', media_type, '', COUNT(*) FROM media GROUP BY media_type
    UNION ALL SELECT 'subject', s.subject_id, s.display_name, COUNT(*) FROM matched w
        JOIN v2_subject_works sw ON sw.work_id=w.work_id JOIN v2_subjects s ON s.subject_id=sw.subject_id
        GROUP BY s.subject_id, s.display_name
    UNION ALL SELECT 'series', s.series_id, s.title, COUNT(*) FROM matched w
        JOIN v2_series_works sw ON sw.work_id=w.work_id JOIN v2_series s ON s.series_id=sw.series_id
        GROUP BY s.series_id, s.title
    UNION ALL SELECT 'collection', c.collection_id, c.title, COUNT(*) FROM matched w
        JOIN v2_collection_works cw ON cw.work_id=w.work_id JOIN v2_collections c ON c.collection_id=cw.collection_id
        GROUP BY c.collection_id, c.title
    ORDER BY kind, n DESC, label, value`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	f := &result.Facets
	for rows.Next() {
		var kind string
		var item FacetValue
		if err := rows.Scan(&kind, &item.Value, &item.Label, &item.Count); err != nil {
			return err
		}
		switch kind {
		case "category":
			f.Categories = append(f.Categories, item)
			result.Total += item.Count
		case "tree":
			f.TreeCategories = append(f.TreeCategories, item)
		case "media":
			f.MediaTypes = append(f.MediaTypes, item)
		case "subject":
			f.Subjects = append(f.Subjects, item)
		case "series":
			f.Series = append(f.Series, item)
		case "collection":
			f.Collections = append(f.Collections, item)
		}
	}
	return rows.Err()
}

// LibraryTotals returns the visible local-library totals from the strict
// display tables. It is read-only and never counts excluded or hidden rows.
func (s *Store) LibraryTotals(ctx context.Context) (works, items int, itemBytes int64, err error) {
	if s == nil || s.db == nil {
		return 0, 0, 0, errors.New("v2 store is not open")
	}
	err = s.db.QueryRowContext(ctx, `
SELECT COUNT(*), COALESCE(SUM(`+visibleWorkItemCountSQL("w")+`), 0), COALESCE(SUM(`+visibleWorkItemBytesSQL("w")+`), 0)
  FROM v2_works w
 WHERE w.kind = 'work' AND `+workNotHiddenSQL("w")).Scan(&works, &items, &itemBytes)
	return works, items, itemBytes, err
}

func (s *Store) loadWorkExtras(ctx context.Context, items []WorkSummary) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, 0, len(items))
	index := make(map[string]*WorkSummary, len(items))
	for i := range items {
		ids = append(ids, items[i].WorkID)
		index[items[i].WorkID] = &items[i]
		items[i].ItemCount, items[i].ItemBytes = 0, 0
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	mediaRows, err := s.db.QueryContext(ctx, `
SELECT wi.work_id, wi.media_type, COUNT(*), COALESCE(SUM(wi.size_bytes), 0)
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id
WHERE wi.work_id IN (`+placeholders(len(ids))+`) AND `+itemNotHiddenSQL("w", "wi")+`
GROUP BY wi.work_id, wi.media_type
ORDER BY wi.work_id ASC, wi.media_type ASC`, args...)
	if err != nil {
		return err
	}
	for mediaRows.Next() {
		var workID string
		var count MediaTypeCount
		if err := mediaRows.Scan(&workID, &count.MediaType, &count.ItemCount, &count.ItemBytes); err != nil {
			mediaRows.Close()
			return err
		}
		if item := index[workID]; item != nil {
			item.ItemCount += count.ItemCount
			item.ItemBytes += count.ItemBytes
			item.MediaTypes = append(item.MediaTypes, count)
		}
	}
	if err := mediaRows.Err(); err != nil {
		mediaRows.Close()
		return err
	}
	if err := mediaRows.Close(); err != nil {
		return err
	}
	collectionRows, err := s.db.QueryContext(ctx, `
SELECT cw.work_id, c.collection_id, c.kind, c.title
FROM v2_collection_works cw
JOIN v2_collections c ON c.collection_id = cw.collection_id
WHERE cw.work_id IN (`+placeholders(len(ids))+`)
ORDER BY c.title ASC, c.collection_id ASC`, args...)
	if err != nil {
		return err
	}
	for collectionRows.Next() {
		var workID string
		var ref CollectionRef
		if err := collectionRows.Scan(&workID, &ref.CollectionID, &ref.Kind, &ref.Title); err != nil {
			collectionRows.Close()
			return err
		}
		if item := index[workID]; item != nil {
			item.Collections = append(item.Collections, ref)
		}
	}
	if err := collectionRows.Err(); err != nil {
		collectionRows.Close()
		return err
	}
	return collectionRows.Close()
}

func (s *Store) GetWorkDetail(ctx context.Context, workID string) (*WorkDetail, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	workID = strings.TrimSpace(workID)
	if !resourceIDPattern.MatchString(workID) {
		return nil, ErrNotFound
	}
	row := s.db.QueryRowContext(ctx,
		`SELECT `+workSelectColumns+` `+workFromJoin+` WHERE w.work_id = ? AND w.kind = 'work' AND `+workNotHiddenSQL("w"), workID)
	summary, err := scanWorkSummary(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	items := []WorkSummary{summary}
	if err := s.loadWorkExtras(ctx, items); err != nil {
		return nil, err
	}
	detail := &WorkDetail{
		WorkSummary:    items[0],
		Children:       []WorkRef{},
		RelationGroups: []RelationGroup{},
	}
	var parentID string
	if err := s.db.QueryRowContext(ctx, `SELECT parent_work_id FROM v2_works WHERE work_id = ?`, workID).Scan(&parentID); err != nil {
		return nil, err
	}
	if parentID != "" {
		ref, err := s.workRefByID(ctx, parentID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			detail.Parent = &ref
		}
	}
	children, err := s.workRefsQuery(ctx, `WHERE w.parent_work_id = ? AND `+workNotHiddenSQL("w")+` ORDER BY w.title ASC, w.work_id ASC`, workID)
	if err != nil {
		return nil, err
	}
	detail.Children = children
	groups, err := s.workRelationGroups(ctx, workID)
	if err != nil {
		return nil, err
	}
	detail.RelationGroups = groups
	return detail, nil
}

func (s *Store) workRefByID(ctx context.Context, workID string) (WorkRef, error) {
	var ref WorkRef
	err := s.db.QueryRowContext(ctx, `
SELECT w.work_id, w.kind, w.category, w.title, `+visibleWorkItemCountSQL("w")+`, `+visibleWorkItemBytesSQL("w")+`
FROM v2_works w WHERE w.work_id = ? AND `+workNotHiddenSQL("w"), workID).Scan(
		&ref.WorkID, &ref.Kind, &ref.Category, &ref.Title, &ref.ItemCount, &ref.ItemBytes,
	)
	return ref, err
}

func (s *Store) workRefsQuery(ctx context.Context, whereOrder string, args ...any) ([]WorkRef, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT w.work_id, w.kind, w.category, w.title, `+visibleWorkItemCountSQL("w")+`, `+visibleWorkItemBytesSQL("w")+`
FROM v2_works w `+whereOrder, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkRef{}
	for rows.Next() {
		var ref WorkRef
		if err := rows.Scan(&ref.WorkID, &ref.Kind, &ref.Category, &ref.Title, &ref.ItemCount, &ref.ItemBytes); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) workRelationGroups(ctx context.Context, workID string) ([]RelationGroup, error) {
	type groupKey struct {
		kind  string
		id    string
		title string
		prim  string
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT DISTINCT r.relation_type, r.relation_id, r.relation_title,
       CASE WHEN EXISTS (
           SELECT 1 FROM v2_works pw
           WHERE pw.work_id = r.primary_work_id AND `+workNotHiddenSQL("pw")+`
       ) THEN r.primary_work_id ELSE '' END
FROM v2_work_relations r
WHERE r.work_id = ?
ORDER BY r.relation_type ASC, r.relation_id ASC`, workID)
	if err != nil {
		return nil, err
	}
	keys := []groupKey{}
	for rows.Next() {
		var key groupKey
		if err := rows.Scan(&key.kind, &key.id, &key.title, &key.prim); err != nil {
			rows.Close()
			return nil, err
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	out := []RelationGroup{}
	for _, key := range keys {
		memberRows, err := s.db.QueryContext(ctx, `
SELECT m.related_work_id, w.title, m.role
FROM v2_work_relations m
JOIN v2_works w ON w.work_id = m.related_work_id
WHERE m.work_id = ? AND m.relation_type = ? AND m.relation_id = ? AND `+workNotHiddenSQL("w")+`
ORDER BY m.ordinal ASC, m.related_work_id ASC`, workID, key.kind, key.id)
		if err != nil {
			return nil, err
		}
		group := RelationGroup{
			Type:          key.kind,
			GroupID:       key.id,
			Title:         key.title,
			PrimaryWorkID: key.prim,
			Members:       []RelationMember{},
		}
		for memberRows.Next() {
			var member RelationMember
			if err := memberRows.Scan(&member.WorkID, &member.Title, &member.Role); err != nil {
				memberRows.Close()
				return nil, err
			}
			if member.WorkID == workID {
				group.Role = member.Role
			}
			group.Members = append(group.Members, member)
		}
		if err := memberRows.Err(); err != nil {
			memberRows.Close()
			return nil, err
		}
		if err := memberRows.Close(); err != nil {
			return nil, err
		}
		if len(group.Members) > 0 {
			out = append(out, group)
		}
	}
	return out, nil
}

func (s *Store) ListWorkItems(ctx context.Context, workID string, params WorkItemsParams) (*WorkItemsResult, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	workID = strings.TrimSpace(workID)
	if !resourceIDPattern.MatchString(workID) {
		return nil, ErrNotFound
	}
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT 1 FROM v2_works w WHERE w.work_id = ? AND w.kind = 'work' AND `+workNotHiddenSQL("w"), workID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	page, pageSize, err := normalizePage(params.Page, params.PageSize)
	if err != nil {
		return nil, err
	}
	mediaType := strings.TrimSpace(params.MediaType)
	if mediaType != "" && !validMediaType(mediaType) {
		return nil, fmt.Errorf("%w: unsupported mediaType %q", ErrInvalidParam, mediaType)
	}
	orderBy, err := itemOrderBy(params.Sort)
	if err != nil {
		return nil, err
	}
	itemHidden := itemNotHiddenForSQL("v2_work_items.work_id", "v2_work_items.item_id")
	clauses := []string{`work_id = ?`, itemHidden}
	args := []any{workID}
	if mediaType != "" {
		clauses = append(clauses, `media_type = ?`)
		args = append(args, mediaType)
	}
	where := strings.Join(clauses, " AND ")
	result := &WorkItemsResult{
		WorkID:     workID,
		Items:      []WorkItemDTO{},
		Page:       page,
		PageSize:   pageSize,
		MediaTypes: []MediaTypeCount{},
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM v2_work_items WHERE `+where, args...).Scan(&result.Total); err != nil {
		return nil, err
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	offset := (page - 1) * pageSize
	rows, err := s.db.QueryContext(ctx, `
SELECT item_id, work_id, media_type, file_name, size_bytes, ordinal
FROM v2_work_items
WHERE `+where+` ORDER BY `+orderBy+` LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), pageSize, offset)...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var item WorkItemDTO
		if err := rows.Scan(&item.ItemID, &item.WorkID, &item.MediaType, &item.FileName, &item.SizeBytes, &item.Order); err != nil {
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
	mediaRows, err := s.db.QueryContext(ctx, `
SELECT media_type, COUNT(*), COALESCE(SUM(size_bytes), 0)
FROM v2_work_items
WHERE work_id = ? AND `+itemHidden+`
GROUP BY media_type
ORDER BY media_type ASC`, workID)
	if err != nil {
		return nil, err
	}
	defer mediaRows.Close()
	for mediaRows.Next() {
		var count MediaTypeCount
		if err := mediaRows.Scan(&count.MediaType, &count.ItemCount, &count.ItemBytes); err != nil {
			return nil, err
		}
		result.MediaTypes = append(result.MediaTypes, count)
	}
	if err := mediaRows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func itemOrderBy(sortKey string) (string, error) {
	switch strings.TrimSpace(sortKey) {
	case "", "order":
		return `ordinal ASC, item_id ASC`, nil
	case "-order":
		return `ordinal DESC, item_id DESC`, nil
	case "name":
		return `file_name ASC, item_id ASC`, nil
	case "-name":
		return `file_name DESC, item_id ASC`, nil
	case "size":
		return `size_bytes DESC, item_id ASC`, nil
	case "-size":
		return `size_bytes ASC, item_id ASC`, nil
	case "id":
		return `item_id ASC`, nil
	case "-id":
		return `item_id DESC`, nil
	default:
		return "", fmt.Errorf("%w: unsupported sort %q", ErrInvalidParam, sortKey)
	}
}

const collectionKindsSQL = `('collection', 'multi_work_collection', 'author_collection')`

func collectionMemberCountSQL(collectionAlias, extra string) string {
	return fmt.Sprintf(`(SELECT COUNT(*)
		FROM v2_collection_works cw
		JOIN v2_works w ON w.work_id = cw.work_id
		WHERE cw.collection_id = %s.collection_id AND %s%s)`,
		collectionAlias, workNotHiddenSQL("w"), extra)
}

func collectionWhere(params CollectionListParams) (string, []any) {
	clauses := []string{workNotHiddenSQL("w")}
	args := []any{}
	if q := strings.TrimSpace(params.Query); q != "" {
		clauses = append(clauses, `LOWER(c.title) LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLike(q)+"%")
	}
	if v := strings.TrimSpace(params.Kind); v != "" {
		clauses = append(clauses, `c.kind = ?`)
		args = append(args, v)
	}
	if v := strings.TrimSpace(params.Category); v != "" {
		clauses = append(clauses, `c.category = ?`)
		args = append(args, v)
	}
	if v := strings.TrimSpace(params.TreeCategory); v != "" {
		clauses = append(clauses, `c.tree_category = ?`)
		args = append(args, v)
	}
	if v := strings.TrimSpace(params.SubjectID); v != "" {
		clauses = append(clauses, `EXISTS (SELECT 1 FROM v2_subjects s WHERE s.subject_id = w.subject_id AND s.subject_id = ?)`)
		args = append(args, v)
	}
	if params.HasDirectOnly != nil {
		if *params.HasDirectOnly {
			clauses = append(clauses, visibleWorkItemCountSQL("w")+` > 0`)
		} else {
			clauses = append(clauses, visibleWorkItemCountSQL("w")+` = 0`)
		}
	}
	return strings.Join(clauses, " AND "), args
}

const collectionFromJoin = `FROM v2_collections c
	JOIN v2_works w ON w.work_id = c.collection_id
	LEFT JOIN v2_subjects s ON s.subject_id = w.subject_id`

var collectionSelectColumns = `c.collection_id, c.kind, c.category, c.tree_category, c.title,
	` + visibleWorkItemCountSQL("w") + `, ` + visibleWorkItemBytesSQL("w") + `,
	` + collectionMemberCountSQL("c", "") + `,
	` + collectionMemberCountSQL("c", " AND w.kind = 'work'") + `,
	` + collectionMemberCountSQL("c", " AND w.kind IN "+collectionKindsSQL) + `,
	COALESCE(s.subject_id, ''), COALESCE(s.subject_type, ''), COALESCE(s.display_name, '')`

func scanCollectionSummary(scanner rowScanner) (CollectionSummary, error) {
	var item CollectionSummary
	var subjectID, subjectType, subjectName string
	if err := scanner.Scan(
		&item.CollectionID, &item.Kind, &item.Category, &item.TreeCategory, &item.Title,
		&item.DirectItemCount, &item.DirectItemBytes, &item.MemberCount, &item.WorkCount, &item.CollectionCount,
		&subjectID, &subjectType, &subjectName,
	); err != nil {
		return CollectionSummary{}, err
	}
	if subjectID != "" {
		item.Subject = &SubjectRef{SubjectID: subjectID, SubjectType: subjectType, DisplayName: subjectName}
	}
	return item, nil
}

func collectionOrderBy(sortKey string) (string, error) {
	switch strings.TrimSpace(sortKey) {
	case "", "title":
		return `c.title ASC, c.collection_id ASC`, nil
	case "-title":
		return `c.title DESC, c.collection_id ASC`, nil
	case "direct_item_count":
		return visibleWorkItemCountSQL("w") + ` DESC, c.title ASC, c.collection_id ASC`, nil
	case "-direct_item_count":
		return visibleWorkItemCountSQL("w") + ` ASC, c.title ASC, c.collection_id ASC`, nil
	case "member_count":
		return collectionMemberCountSQL("c", "") + ` DESC, c.title ASC, c.collection_id ASC`, nil
	case "-member_count":
		return collectionMemberCountSQL("c", "") + ` ASC, c.title ASC, c.collection_id ASC`, nil
	case "id":
		return `c.collection_id ASC`, nil
	case "-id":
		return `c.collection_id DESC`, nil
	default:
		return "", fmt.Errorf("%w: unsupported sort %q", ErrInvalidParam, sortKey)
	}
}

func (s *Store) ListCollections(ctx context.Context, params CollectionListParams) (*CollectionListResult, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	page, pageSize, err := normalizePage(params.Page, params.PageSize)
	if err != nil {
		return nil, err
	}
	orderBy, err := collectionOrderBy(params.Sort)
	if err != nil {
		return nil, err
	}
	where, args := collectionWhere(params)
	result := &CollectionListResult{
		Items:    []CollectionSummary{},
		Page:     page,
		PageSize: pageSize,
		Facets: CollectionFacets{
			Kinds:          []FacetValue{},
			Categories:     []FacetValue{},
			TreeCategories: []FacetValue{},
			Subjects:       []FacetValue{},
		},
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) `+collectionFromJoin+` WHERE `+where, args...).Scan(&result.Total); err != nil {
		return nil, err
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	offset := (page - 1) * pageSize
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+collectionSelectColumns+` `+collectionFromJoin+` WHERE `+where+` ORDER BY `+orderBy+` LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), pageSize, offset)...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		item, err := scanCollectionSummary(rows)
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
	if result.Facets.Kinds, err = queryFacetValues(ctx, s.db,
		`SELECT c.kind, '', COUNT(*) `+collectionFromJoin+` WHERE `+where+` GROUP BY c.kind ORDER BY COUNT(*) DESC, c.kind ASC`, args...); err != nil {
		return nil, err
	}
	if result.Facets.Categories, err = queryFacetValues(ctx, s.db,
		`SELECT c.category, '', COUNT(*) `+collectionFromJoin+` WHERE `+where+` GROUP BY c.category ORDER BY COUNT(*) DESC, c.category ASC`, args...); err != nil {
		return nil, err
	}
	if result.Facets.TreeCategories, err = queryFacetValues(ctx, s.db,
		`SELECT c.tree_category, '', COUNT(*) `+collectionFromJoin+` WHERE `+where+` GROUP BY c.tree_category ORDER BY COUNT(*) DESC, c.tree_category ASC`, args...); err != nil {
		return nil, err
	}
	if result.Facets.Subjects, err = queryFacetValues(ctx, s.db,
		`SELECT s.subject_id, s.display_name, COUNT(*) `+collectionFromJoin+` WHERE `+where+` AND s.subject_id IS NOT NULL GROUP BY s.subject_id, s.display_name ORDER BY COUNT(*) DESC, s.display_name ASC, s.subject_id ASC`, args...); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) GetCollectionDetail(ctx context.Context, collectionID string) (*CollectionDetail, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	collectionID = strings.TrimSpace(collectionID)
	if !resourceIDPattern.MatchString(collectionID) {
		return nil, ErrNotFound
	}
	row := s.db.QueryRowContext(ctx,
		`SELECT `+collectionSelectColumns+` `+collectionFromJoin+` WHERE c.collection_id = ? AND `+workNotHiddenSQL("w"), collectionID)
	summary, err := scanCollectionSummary(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	detail := &CollectionDetail{
		CollectionSummary: summary,
		DirectItems:       []WorkItemDTO{},
		Members:           []WorkRef{},
	}
	itemRows, err := s.db.QueryContext(ctx, `
SELECT item_id, work_id, media_type, file_name, size_bytes, ordinal
FROM v2_work_items
WHERE work_id = ? AND `+itemNotHiddenForSQL("v2_work_items.work_id", "v2_work_items.item_id")+`
ORDER BY ordinal ASC, item_id ASC`, collectionID)
	if err != nil {
		return nil, err
	}
	for itemRows.Next() {
		var item WorkItemDTO
		if err := itemRows.Scan(&item.ItemID, &item.WorkID, &item.MediaType, &item.FileName, &item.SizeBytes, &item.Order); err != nil {
			itemRows.Close()
			return nil, err
		}
		detail.DirectItems = append(detail.DirectItems, item)
	}
	if err := itemRows.Err(); err != nil {
		itemRows.Close()
		return nil, err
	}
	if err := itemRows.Close(); err != nil {
		return nil, err
	}
	memberRows, err := s.db.QueryContext(ctx, `
SELECT w.work_id, w.kind, w.category, w.title, `+visibleWorkItemCountSQL("w")+`, `+visibleWorkItemBytesSQL("w")+`
FROM v2_collection_works cw
JOIN v2_works w ON w.work_id = cw.work_id
WHERE cw.collection_id = ? AND `+workNotHiddenSQL("w")+`
ORDER BY cw.ordinal ASC, w.title ASC, w.work_id ASC`, collectionID)
	if err != nil {
		return nil, err
	}
	for memberRows.Next() {
		var ref WorkRef
		if err := memberRows.Scan(&ref.WorkID, &ref.Kind, &ref.Category, &ref.Title, &ref.ItemCount, &ref.ItemBytes); err != nil {
			memberRows.Close()
			return nil, err
		}
		detail.Members = append(detail.Members, ref)
	}
	if err := memberRows.Err(); err != nil {
		memberRows.Close()
		return nil, err
	}
	if err := memberRows.Close(); err != nil {
		return nil, err
	}
	return detail, nil
}

func subjectWhere(params SubjectListParams) (string, []any) {
	clauses := []string{`1 = 1`}
	args := []any{}
	if q := strings.TrimSpace(params.Query); q != "" {
		clauses = append(clauses, `LOWER(display_name) LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLike(q)+"%")
	}
	if v := strings.TrimSpace(params.Type); v != "" {
		clauses = append(clauses, `subject_type = ?`)
		args = append(args, v)
	}
	if v := strings.TrimSpace(params.TopLevelTag); v != "" {
		clauses = append(clauses, `top_level_tag = ?`)
		args = append(args, v)
	}
	return strings.Join(clauses, " AND "), args
}

func subjectWorkCountSQL(subjectAlias string) string {
	return fmt.Sprintf(`(SELECT COUNT(*)
		FROM v2_subject_works sw
		JOIN v2_works w ON w.work_id = sw.work_id
		WHERE sw.subject_id = %s.subject_id AND w.kind = 'work' AND %s)`,
		subjectAlias, workNotHiddenSQL("w"))
}

func subjectCollectionCountSQL(subjectAlias string) string {
	return fmt.Sprintf(`(SELECT COUNT(*)
		FROM v2_subject_works sw
		JOIN v2_collections c ON c.collection_id = sw.work_id
		JOIN v2_works w ON w.work_id = c.collection_id
		WHERE sw.subject_id = %s.subject_id AND %s)`,
		subjectAlias, workNotHiddenSQL("w"))
}

func subjectItemCountSQL(subjectAlias string) string {
	return fmt.Sprintf(`(SELECT COUNT(*)
		FROM v2_subject_works sw
		JOIN v2_works w ON w.work_id = sw.work_id
		JOIN v2_work_items wi ON wi.work_id = w.work_id
		WHERE sw.subject_id = %s.subject_id AND %s AND %s)`,
		subjectAlias, workNotHiddenSQL("w"), itemNotHiddenSQL("w", "wi"))
}

func subjectItemBytesSQL(subjectAlias string) string {
	return fmt.Sprintf(`(SELECT COALESCE(SUM(wi.size_bytes), 0)
		FROM v2_subject_works sw
		JOIN v2_works w ON w.work_id = sw.work_id
		JOIN v2_work_items wi ON wi.work_id = w.work_id
		WHERE sw.subject_id = %s.subject_id AND %s AND %s)`,
		subjectAlias, workNotHiddenSQL("w"), itemNotHiddenSQL("w", "wi"))
}

func subjectOrderBy(sortKey string) (string, error) {
	switch strings.TrimSpace(sortKey) {
	case "", "title":
		return `display_name ASC, subject_id ASC`, nil
	case "-title":
		return `display_name DESC, subject_id ASC`, nil
	case "work_count":
		return `visible_work_count DESC, display_name ASC, subject_id ASC`, nil
	case "-work_count":
		return `visible_work_count ASC, display_name ASC, subject_id ASC`, nil
	case "id":
		return `subject_id ASC`, nil
	case "-id":
		return `subject_id DESC`, nil
	default:
		return "", fmt.Errorf("%w: unsupported sort %q", ErrInvalidParam, sortKey)
	}
}

func (s *Store) ListSubjects(ctx context.Context, params SubjectListParams) (*SubjectListResult, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	page, pageSize, err := normalizePage(params.Page, params.PageSize)
	if err != nil {
		return nil, err
	}
	orderBy, err := subjectOrderBy(params.Sort)
	if err != nil {
		return nil, err
	}
	where, args := subjectWhere(params)
	result := &SubjectListResult{
		Items:    []SubjectSummary{},
		Page:     page,
		PageSize: pageSize,
		Facets: SubjectFacets{
			Types:        []FacetValue{},
			TopLevelTags: []FacetValue{},
		},
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM v2_subjects WHERE `+where, args...).Scan(&result.Total); err != nil {
		return nil, err
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	offset := (page - 1) * pageSize
	rows, err := s.db.QueryContext(ctx, `
SELECT subject_id, subject_type, display_name, top_level_tag, author, main_tag,
       `+subjectWorkCountSQL("v2_subjects")+` AS visible_work_count,
       `+subjectCollectionCountSQL("v2_subjects")+` AS visible_collection_count,
       `+subjectItemCountSQL("v2_subjects")+` AS visible_item_count,
       `+subjectItemBytesSQL("v2_subjects")+` AS visible_item_bytes
FROM v2_subjects
WHERE `+where+` ORDER BY `+orderBy+` LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), pageSize, offset)...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var item SubjectSummary
		if err := rows.Scan(
			&item.SubjectID, &item.SubjectType, &item.DisplayName, &item.TopLevelTag, &item.Author, &item.MainTag,
			&item.WorkCount, &item.CollectionCount, &item.ItemCount, &item.ItemBytes,
		); err != nil {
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
	if result.Facets.Types, err = queryFacetValues(ctx, s.db,
		`SELECT subject_type, '', COUNT(*) FROM v2_subjects WHERE `+where+` GROUP BY subject_type ORDER BY COUNT(*) DESC, subject_type ASC`, args...); err != nil {
		return nil, err
	}
	if result.Facets.TopLevelTags, err = queryFacetValues(ctx, s.db,
		`SELECT top_level_tag, '', COUNT(*) FROM v2_subjects WHERE `+where+` GROUP BY top_level_tag ORDER BY COUNT(*) DESC, top_level_tag ASC`, args...); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) GetSubjectDetail(ctx context.Context, subjectID string) (*SubjectDetail, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	subjectID = strings.TrimSpace(subjectID)
	if subjectID == "" {
		return nil, ErrNotFound
	}
	var summary SubjectSummary
	err := s.db.QueryRowContext(ctx, `
SELECT subject_id, subject_type, display_name, top_level_tag, author, main_tag,
       `+subjectWorkCountSQL("v2_subjects")+`, `+subjectCollectionCountSQL("v2_subjects")+`,
       `+subjectItemCountSQL("v2_subjects")+`, `+subjectItemBytesSQL("v2_subjects")+`
FROM v2_subjects WHERE subject_id = ?`, subjectID).Scan(
		&summary.SubjectID, &summary.SubjectType, &summary.DisplayName, &summary.TopLevelTag,
		&summary.Author, &summary.MainTag, &summary.WorkCount, &summary.CollectionCount,
		&summary.ItemCount, &summary.ItemBytes,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	detail := &SubjectDetail{
		SubjectSummary: summary,
		Works:          []WorkRef{},
		Collections:    []CollectionRef{},
	}
	workRows, err := s.db.QueryContext(ctx, `
SELECT w.work_id, w.kind, w.category, w.title, `+visibleWorkItemCountSQL("w")+`, `+visibleWorkItemBytesSQL("w")+`
FROM v2_subject_works sw
JOIN v2_works w ON w.work_id = sw.work_id
WHERE sw.subject_id = ? AND w.kind = 'work' AND `+workNotHiddenSQL("w")+`
ORDER BY sw.ordinal ASC, w.title ASC, w.work_id ASC`, subjectID)
	if err != nil {
		return nil, err
	}
	for workRows.Next() {
		var ref WorkRef
		if err := workRows.Scan(&ref.WorkID, &ref.Kind, &ref.Category, &ref.Title, &ref.ItemCount, &ref.ItemBytes); err != nil {
			workRows.Close()
			return nil, err
		}
		detail.Works = append(detail.Works, ref)
	}
	if err := workRows.Err(); err != nil {
		workRows.Close()
		return nil, err
	}
	if err := workRows.Close(); err != nil {
		return nil, err
	}
	collectionRows, err := s.db.QueryContext(ctx, `
SELECT c.collection_id, c.kind, c.title
FROM v2_subject_works sw
JOIN v2_collections c ON c.collection_id = sw.work_id
JOIN v2_works w ON w.work_id = c.collection_id
WHERE sw.subject_id = ? AND `+workNotHiddenSQL("w")+`
ORDER BY sw.ordinal ASC, c.title ASC, c.collection_id ASC`, subjectID)
	if err != nil {
		return nil, err
	}
	for collectionRows.Next() {
		var ref CollectionRef
		if err := collectionRows.Scan(&ref.CollectionID, &ref.Kind, &ref.Title); err != nil {
			collectionRows.Close()
			return nil, err
		}
		detail.Collections = append(detail.Collections, ref)
	}
	if err := collectionRows.Err(); err != nil {
		collectionRows.Close()
		return nil, err
	}
	if err := collectionRows.Close(); err != nil {
		return nil, err
	}
	return detail, nil
}

func seriesWhere(params SeriesListParams) (string, []any) {
	clauses := []string{`1 = 1`}
	args := []any{}
	if q := strings.TrimSpace(params.Query); q != "" {
		clauses = append(clauses, `LOWER(se.title) LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLike(q)+"%")
	}
	if v := strings.TrimSpace(params.TreeCategory); v != "" {
		clauses = append(clauses, `se.tree_category = ?`)
		args = append(args, v)
	}
	return strings.Join(clauses, " AND "), args
}

func seriesWorkCountSQL(seriesAlias string) string {
	return fmt.Sprintf(`(SELECT COUNT(*)
		FROM v2_series_works sw
		JOIN v2_works w ON w.work_id = sw.work_id
		WHERE sw.series_id = %s.series_id AND w.kind = 'work' AND %s)`,
		seriesAlias, workNotHiddenSQL("w"))
}

func seriesItemCountSQL(seriesAlias string) string {
	return fmt.Sprintf(`(SELECT COUNT(*)
		FROM v2_series_works sw
		JOIN v2_works w ON w.work_id = sw.work_id
		JOIN v2_work_items wi ON wi.work_id = w.work_id
		WHERE sw.series_id = %s.series_id AND %s AND %s)`,
		seriesAlias, workNotHiddenSQL("w"), itemNotHiddenSQL("w", "wi"))
}

func seriesItemBytesSQL(seriesAlias string) string {
	return fmt.Sprintf(`(SELECT COALESCE(SUM(wi.size_bytes), 0)
		FROM v2_series_works sw
		JOIN v2_works w ON w.work_id = sw.work_id
		JOIN v2_work_items wi ON wi.work_id = w.work_id
		WHERE sw.series_id = %s.series_id AND %s AND %s)`,
		seriesAlias, workNotHiddenSQL("w"), itemNotHiddenSQL("w", "wi"))
}

func seriesOrderBy(sortKey string) (string, error) {
	switch strings.TrimSpace(sortKey) {
	case "", "title":
		return `se.title ASC, se.series_id ASC`, nil
	case "-title":
		return `se.title DESC, se.series_id ASC`, nil
	case "work_count":
		return `visible_work_count DESC, se.title ASC, se.series_id ASC`, nil
	case "-work_count":
		return `visible_work_count ASC, se.title ASC, se.series_id ASC`, nil
	case "id":
		return `se.series_id ASC`, nil
	case "-id":
		return `se.series_id DESC`, nil
	default:
		return "", fmt.Errorf("%w: unsupported sort %q", ErrInvalidParam, sortKey)
	}
}

func (s *Store) ListSeries(ctx context.Context, params SeriesListParams) (*SeriesListResult, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	page, pageSize, err := normalizePage(params.Page, params.PageSize)
	if err != nil {
		return nil, err
	}
	orderBy, err := seriesOrderBy(params.Sort)
	if err != nil {
		return nil, err
	}
	where, args := seriesWhere(params)
	result := &SeriesListResult{
		Items:    []SeriesSummary{},
		Page:     page,
		PageSize: pageSize,
		Facets: SeriesFacets{
			TreeCategories: []FacetValue{},
		},
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM v2_series se WHERE `+where, args...).Scan(&result.Total); err != nil {
		return nil, err
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	offset := (page - 1) * pageSize
	rows, err := s.db.QueryContext(ctx, `
SELECT se.series_id, se.title, se.base_title, se.tree_category,
       COALESCE(s.subject_id, ''), COALESCE(s.subject_type, ''), COALESCE(s.display_name, ''),
       `+seriesWorkCountSQL("se")+` AS visible_work_count,
       `+seriesItemCountSQL("se")+` AS visible_item_count,
       `+seriesItemBytesSQL("se")+` AS visible_item_bytes
FROM v2_series se
LEFT JOIN v2_subjects s ON s.subject_id = se.subject_id
WHERE `+where+` ORDER BY `+orderBy+` LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), pageSize, offset)...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var item SeriesSummary
		var subjectID, subjectType, subjectName string
		if err := rows.Scan(
			&item.SeriesID, &item.Title, &item.BaseTitle, &item.TreeCategory,
			&subjectID, &subjectType, &subjectName, &item.WorkCount, &item.ItemCount, &item.ItemBytes,
		); err != nil {
			rows.Close()
			return nil, err
		}
		if subjectID != "" {
			item.Subject = &SubjectRef{SubjectID: subjectID, SubjectType: subjectType, DisplayName: subjectName}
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
	if result.Facets.TreeCategories, err = queryFacetValues(ctx, s.db,
		`SELECT se.tree_category, '', COUNT(*) FROM v2_series se WHERE `+where+` GROUP BY se.tree_category ORDER BY COUNT(*) DESC, se.tree_category ASC`, args...); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) GetSeriesDetail(ctx context.Context, seriesID string) (*SeriesDetail, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	seriesID = strings.TrimSpace(seriesID)
	if seriesID == "" {
		return nil, ErrNotFound
	}
	var summary SeriesSummary
	var subjectID, subjectType, subjectName string
	err := s.db.QueryRowContext(ctx, `
SELECT se.series_id, se.title, se.base_title, se.tree_category,
       COALESCE(s.subject_id, ''), COALESCE(s.subject_type, ''), COALESCE(s.display_name, ''),
       `+seriesWorkCountSQL("se")+`, `+seriesItemCountSQL("se")+`, `+seriesItemBytesSQL("se")+`
FROM v2_series se
LEFT JOIN v2_subjects s ON s.subject_id = se.subject_id
WHERE se.series_id = ?`, seriesID).Scan(
		&summary.SeriesID, &summary.Title, &summary.BaseTitle, &summary.TreeCategory,
		&subjectID, &subjectType, &subjectName, &summary.WorkCount, &summary.ItemCount, &summary.ItemBytes,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if subjectID != "" {
		summary.Subject = &SubjectRef{SubjectID: subjectID, SubjectType: subjectType, DisplayName: subjectName}
	}
	detail := &SeriesDetail{SeriesSummary: summary, Works: []WorkRef{}}
	rows, err := s.db.QueryContext(ctx, `
SELECT w.work_id, w.kind, w.category, w.title, `+visibleWorkItemCountSQL("w")+`, `+visibleWorkItemBytesSQL("w")+`
FROM v2_series_works sw
JOIN v2_works w ON w.work_id = sw.work_id
WHERE sw.series_id = ? AND w.kind = 'work' AND `+workNotHiddenSQL("w")+`
ORDER BY sw.ordinal ASC, w.title ASC, w.work_id ASC`, seriesID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ref WorkRef
		if err := rows.Scan(&ref.WorkID, &ref.Kind, &ref.Category, &ref.Title, &ref.ItemCount, &ref.ItemBytes); err != nil {
			return nil, err
		}
		detail.Works = append(detail.Works, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return detail, nil
}
