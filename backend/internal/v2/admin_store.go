package v2

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrAdminUnavailable = errors.New("v2: admin storage unavailable")
	ErrAdminConflict    = errors.New("v2: admin operation conflict")
)

// AdminStore is the writable media-library management layer. Display reads
// continue through Store; AdminStore materializes manual overrides into the
// same visible display tables so every front-end query, search, facet and
// counter reflects an edit immediately. Overrides themselves live in separate
// tables keyed by stable IDs and are reapplied after every reimport.
type AdminStore struct {
	duplicates duplicateIndex
	qualityMu  sync.Mutex
	coverMu    sync.RWMutex
	coverOpts  VideoCardOptions
	db         *sql.DB
	dbPath     string
	mediaRoot  string
	images     *ImageService
	ingestMu   sync.Mutex
	ingestScan sync.Mutex
	preview    ingestPreview
	scanMu     sync.Mutex
	scanWG     sync.WaitGroup
	closeOnce  sync.Once
}

const interruptedScanMessage = "上次扫描异常中断，请重新开始扫描"

// SetVideoCoverOptions configures the read-only cover sources consulted by the
// quality check (per-item cover cache, legacy previews and single-frame ffmpeg
// probing). The quality check never writes to these locations.
func (s *AdminStore) SetVideoCoverOptions(opts VideoCardOptions) {
	if s == nil {
		return
	}
	opts.CacheDir = strings.TrimSpace(opts.CacheDir)
	opts.LegacyPreviewDir = strings.TrimSpace(opts.LegacyPreviewDir)
	opts.FFmpegPath = strings.TrimSpace(opts.FFmpegPath)
	opts.FFprobePath = strings.TrimSpace(opts.FFprobePath)
	opts.MaxConcurrency = 0
	s.coverMu.Lock()
	s.coverOpts = opts
	s.coverMu.Unlock()
}

func (s *AdminStore) videoCoverOptions() VideoCardOptions {
	if s == nil {
		return VideoCardOptions{}
	}
	s.coverMu.RLock()
	defer s.coverMu.RUnlock()
	return s.coverOpts
}

// OpenAdmin opens a writable admin handle for an existing V2 database. The
// schema must already be current; admin startup never creates or migrates a
// database implicitly. Any scan run left as running by a previous process is
// marked failed without touching other jobs or records.
func OpenAdmin(dbPath, mediaRoot string) (*AdminStore, error) {
	return openAdmin(dbPath, mediaRoot, true)
}

// ValidateAdminDatabase opens and closes the admin schema like OpenAdmin but
// does not recover interrupted scans. Backup activation uses it to validate a
// restored database without modifying that database during validation.
func ValidateAdminDatabase(dbPath string) error {
	admin, err := openAdmin(dbPath, "", false)
	if err != nil {
		return err
	}
	return admin.Close()
}

func openAdmin(dbPath, mediaRoot string, recoverInterruptedScans bool) (*AdminStore, error) {
	dbPath = strings.TrimSpace(dbPath)
	if dbPath == "" {
		return nil, errors.New("v2 admin store: db path is required")
	}
	if _, err := os.Stat(dbPath); err != nil {
		return nil, fmt.Errorf("stat v2 database: %w", err)
	}
	u := url.URL{Scheme: "file", Path: dbPath}
	q := u.Query()
	q.Set("mode", "rw")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_txlock", "immediate")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open v2 admin sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping v2 admin sqlite: %w", err)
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
	admin := &AdminStore{db: db, dbPath: dbPath, mediaRoot: strings.TrimSpace(mediaRoot)}
	if admin.mediaRoot != "" {
		images, err := NewImageService(admin.mediaRoot, ImageOptions{})
		if err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("v2 admin media root: %w", err)
		}
		admin.images = images
	}
	if recoverInterruptedScans {
		if _, err := db.ExecContext(ctx, `
UPDATE v2_admin_scan_runs
SET status = 'failed', finished_at = ?, error_message = ?
WHERE status = 'running'`, nowRFC3339Nano(), interruptedScanMessage); err != nil {
			if admin.images != nil {
				_ = admin.images.Close()
				admin.images = nil
			}
			_ = db.Close()
			return nil, fmt.Errorf("recover interrupted admin scans: %w", err)
		}
	}
	return admin, nil
}

// Close waits for any running manual scan and releases the admin handles.
func (s *AdminStore) Close() error {
	if s == nil {
		return nil
	}
	var err error
	s.closeOnce.Do(func() {
		s.duplicates.close()
		s.ingestMu.Lock()
		defer s.ingestMu.Unlock()
		s.scanWG.Wait()
		if s.images != nil {
			_ = s.images.Close()
			s.images = nil
		}
		if s.db != nil {
			err = s.db.Close()
			s.db = nil
		}
	})
	return err
}

func (s *AdminStore) requireDB() (*sql.DB, error) {
	if s == nil || s.db == nil {
		return nil, ErrAdminUnavailable
	}
	return s.db, nil
}

func nowRFC3339Nano() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func validWorkID(workID string) (string, bool) {
	workID = strings.TrimSpace(workID)
	return workID, resourceIDPattern.MatchString(workID)
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type AdminOverview struct {
	SchemaVersion             int           `json:"schemaVersion"`
	Works                     int           `json:"works"`
	Items                     int           `json:"items"`
	Collections               int           `json:"collections"`
	Subjects                  int           `json:"subjects"`
	Series                    int           `json:"series"`
	WorkOverrides             int           `json:"workOverrides"`
	CollectionOverrides       int           `json:"collectionOverrides"`
	SubjectOverrides          int           `json:"subjectOverrides"`
	CollectionMemberOverrides int           `json:"collectionMemberOverrides"`
	OpenAnomalies             int           `json:"openAnomalies"`
	ResolvedAnomalies         int           `json:"resolvedAnomalies"`
	IgnoredAnomalies          int           `json:"ignoredAnomalies"`
	MediaRootConfigured       bool          `json:"mediaRootConfigured"`
	LastScan                  *AdminScanRun `json:"lastScan,omitempty"`
	RunningScan               *AdminScanRun `json:"runningScan,omitempty"`
}

type AdminWorkSummary struct {
	WorkID       string           `json:"workId"`
	Kind         string           `json:"kind"`
	Title        string           `json:"title"`
	Category     string           `json:"category"`
	TreeCategory string           `json:"treeCategory"`
	ItemCount    int              `json:"itemCount"`
	ItemBytes    int64            `json:"itemBytes"`
	Subject      *SubjectRef      `json:"subject,omitempty"`
	Series       *SeriesRef       `json:"series,omitempty"`
	Collections  []CollectionRef  `json:"collections"`
	MediaTypes   []MediaTypeCount `json:"mediaTypes,omitempty"`
	HasOverride  bool             `json:"hasOverride"`
	ManualFields []string         `json:"manualFields"`
	UpdatedAt    string           `json:"updatedAt,omitempty"`
	UpdatedBy    string           `json:"updatedBy,omitempty"`
	Revision     int              `json:"revision"`
}

type AdminWorkListResult struct {
	Items      []AdminWorkSummary `json:"items"`
	Total      int                `json:"total"`
	Page       int                `json:"page"`
	PageSize   int                `json:"pageSize"`
	TotalPages int                `json:"totalPages"`
	Facets     AdminWorkFacets    `json:"facets"`
}

type AdminWorkFacets struct {
	Categories     []FacetValue `json:"categories"`
	TreeCategories []FacetValue `json:"treeCategories"`
	Subjects       []FacetValue `json:"subjects"`
}

type AdminWorkBase struct {
	Title        string `json:"title"`
	Category     string `json:"category"`
	TreeCategory string `json:"treeCategory"`
	SubjectID    string `json:"subjectId"`
	SeriesID     string `json:"seriesId"`
}

type AdminWorkOverrideInfo struct {
	ManualFields []string `json:"manualFields"`
	CoverItemID  string   `json:"coverItemId,omitempty"`
	UpdatedAt    string   `json:"updatedAt,omitempty"`
	UpdatedBy    string   `json:"updatedBy,omitempty"`
	Revision     int      `json:"revision"`
}

type AdminWorkDetail struct {
	Work             AdminWorkSummary      `json:"work"`
	Base             AdminWorkBase         `json:"base"`
	Override         AdminWorkOverrideInfo `json:"override"`
	DefaultCoverItem string                `json:"defaultCoverItemId,omitempty"`
	EffectiveCover   string                `json:"effectiveCoverItemId,omitempty"`
	MediaTypes       []MediaTypeCount      `json:"mediaTypes"`
	Collections      []CollectionRef       `json:"collections"`
	CoverCandidates  int                   `json:"coverCandidateCount"`
}

type AdminWorkItem struct {
	ItemID        string `json:"itemId"`
	WorkID        string `json:"workId"`
	MediaType     string `json:"mediaType"`
	FileName      string `json:"fileName"`
	SizeBytes     int64  `json:"sizeBytes"`
	Order         int    `json:"order"`
	CoverEligible bool   `json:"coverEligible"`
	ManualCover   bool   `json:"manualCover"`
}

type AdminWorkItemList struct {
	WorkID     string           `json:"workId"`
	Items      []AdminWorkItem  `json:"items"`
	Total      int              `json:"total"`
	Page       int              `json:"page"`
	PageSize   int              `json:"pageSize"`
	TotalPages int              `json:"totalPages"`
	MediaTypes []MediaTypeCount `json:"mediaTypes"`
}

type AdminCollectionSummary struct {
	CollectionID    string      `json:"collectionId"`
	Kind            string      `json:"kind"`
	Title           string      `json:"title"`
	Category        string      `json:"category"`
	TreeCategory    string      `json:"treeCategory"`
	DirectItemCount int         `json:"directItemCount"`
	DirectItemBytes int64       `json:"directItemBytes"`
	MemberCount     int         `json:"memberCount"`
	WorkCount       int         `json:"workCount"`
	CollectionCount int         `json:"collectionCount"`
	Subject         *SubjectRef `json:"subject,omitempty"`
	HasOverride     bool        `json:"hasOverride"`
	ManualFields    []string    `json:"manualFields"`
	MemberOverride  bool        `json:"memberOverride"`
	UpdatedAt       string      `json:"updatedAt,omitempty"`
	UpdatedBy       string      `json:"updatedBy,omitempty"`
	Revision        int         `json:"revision"`
}

type AdminCollectionListResult struct {
	Items      []AdminCollectionSummary `json:"items"`
	Total      int                      `json:"total"`
	Page       int                      `json:"page"`
	PageSize   int                      `json:"pageSize"`
	TotalPages int                      `json:"totalPages"`
	Facets     AdminCollectionFacets    `json:"facets"`
}

type AdminCollectionFacets struct {
	Kinds          []FacetValue `json:"kinds"`
	Categories     []FacetValue `json:"categories"`
	TreeCategories []FacetValue `json:"treeCategories"`
}

type AdminCollectionDetail struct {
	Collection  AdminCollectionSummary  `json:"collection"`
	Base        AdminCollectionBase     `json:"base"`
	Override    AdminCollectionOverride `json:"override"`
	Members     []WorkRef               `json:"members"`
	MemberCount int                     `json:"memberCount"`
}

type AdminCollectionBase struct {
	Title        string `json:"title"`
	Category     string `json:"category"`
	TreeCategory string `json:"treeCategory"`
}

type AdminCollectionOverride struct {
	ManualFields []string `json:"manualFields"`
	UpdatedAt    string   `json:"updatedAt,omitempty"`
	UpdatedBy    string   `json:"updatedBy,omitempty"`
	Revision     int      `json:"revision"`
	MemberEdited bool     `json:"memberEdited"`
}

type AdminSubjectSummary struct {
	SubjectID       string   `json:"subjectId"`
	SubjectType     string   `json:"subjectType"`
	DisplayName     string   `json:"displayName"`
	Author          string   `json:"author"`
	TopLevelTag     string   `json:"topLevelTag"`
	MainTag         string   `json:"mainTag"`
	WorkCount       int      `json:"workCount"`
	CollectionCount int      `json:"collectionCount"`
	ItemCount       int      `json:"itemCount"`
	ItemBytes       int64    `json:"itemBytes"`
	HasOverride     bool     `json:"hasOverride"`
	ManualCreated   bool     `json:"manualCreated"`
	ManualFields    []string `json:"manualFields"`
	UpdatedAt       string   `json:"updatedAt,omitempty"`
	UpdatedBy       string   `json:"updatedBy,omitempty"`
	Revision        int      `json:"revision"`
}

type AdminSubjectListResult struct {
	Items      []AdminSubjectSummary `json:"items"`
	Total      int                   `json:"total"`
	Page       int                   `json:"page"`
	PageSize   int                   `json:"pageSize"`
	TotalPages int                   `json:"totalPages"`
}

type AdminSubjectDetail struct {
	Subject AdminSubjectSummary `json:"subject"`
	Base    AdminSubjectBase    `json:"base"`
	Works   []WorkRef           `json:"works"`
}

type AdminSubjectBase struct {
	DisplayName string `json:"displayName"`
	Author      string `json:"author"`
	TopLevelTag string `json:"topLevelTag"`
	MainTag     string `json:"mainTag"`
}

type AdminSeriesOption struct {
	SeriesID  string `json:"seriesId"`
	Title     string `json:"title"`
	SubjectID string `json:"subjectId,omitempty"`
	WorkCount int    `json:"workCount"`
}

// ---------------------------------------------------------------------------
// Overview
// ---------------------------------------------------------------------------

func (s *AdminStore) Overview(ctx context.Context) (*AdminOverview, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	version, err := CurrentSchemaVersion(ctx, db)
	if err != nil {
		return nil, err
	}
	out := &AdminOverview{SchemaVersion: version, MediaRootConfigured: s.mediaRoot != ""}
	count := func(query string, dest *int) error {
		return db.QueryRowContext(ctx, query).Scan(dest)
	}
	if err := count(`SELECT COUNT(*) FROM v2_works WHERE kind = 'work'`, &out.Works); err != nil {
		return nil, err
	}
	if err := count(`SELECT COUNT(*) FROM v2_work_items`, &out.Items); err != nil {
		return nil, err
	}
	if err := count(`SELECT COUNT(*) FROM v2_collections`, &out.Collections); err != nil {
		return nil, err
	}
	if err := count(`SELECT COUNT(*) FROM v2_subjects`, &out.Subjects); err != nil {
		return nil, err
	}
	if err := count(`SELECT COUNT(*) FROM v2_series`, &out.Series); err != nil {
		return nil, err
	}
	if err := count(`SELECT COUNT(*) FROM v2_admin_work_overrides`, &out.WorkOverrides); err != nil {
		return nil, err
	}
	if err := count(`SELECT COUNT(*) FROM v2_admin_collection_overrides`, &out.CollectionOverrides); err != nil {
		return nil, err
	}
	if err := count(`SELECT COUNT(*) FROM v2_admin_subject_overrides`, &out.SubjectOverrides); err != nil {
		return nil, err
	}
	if err := count(`SELECT COUNT(DISTINCT collection_id) FROM v2_admin_collection_members`, &out.CollectionMemberOverrides); err != nil {
		return nil, err
	}
	if err := count(`SELECT COUNT(*) FROM v2_admin_anomalies WHERE status = 'open'`, &out.OpenAnomalies); err != nil {
		return nil, err
	}
	if err := count(`SELECT COUNT(*) FROM v2_admin_anomalies WHERE status = 'resolved'`, &out.ResolvedAnomalies); err != nil {
		return nil, err
	}
	if err := count(`SELECT COUNT(*) FROM v2_admin_anomalies WHERE status = 'ignored'`, &out.IgnoredAnomalies); err != nil {
		return nil, err
	}
	last, err := s.latestScan(ctx, db, "")
	if err != nil {
		return nil, err
	}
	out.LastScan = last
	running, err := s.latestScan(ctx, db, "running")
	if err != nil {
		return nil, err
	}
	out.RunningScan = running
	return out, nil
}

// ---------------------------------------------------------------------------
// Work list / detail
// ---------------------------------------------------------------------------

type AdminWorkListParams struct {
	Query           string
	Category        string
	TreeCategory    string
	SubjectID       string
	SeriesID        string
	CollectionID    string
	NotInCollection string
	Edited          string
	Sort            string
	Page            int
	PageSize        int
}

const adminWorkFromJoin = `FROM v2_works w
	LEFT JOIN v2_subjects s ON s.subject_id = w.subject_id
	LEFT JOIN v2_series se ON se.series_id = w.series_id
	LEFT JOIN v2_admin_work_overrides o ON o.work_id = w.work_id`

const adminWorkSelectColumns = `w.work_id, w.kind, w.title, w.category, w.tree_category, w.item_count, w.item_bytes,
	COALESCE(s.subject_id, ''), COALESCE(s.subject_type, ''), COALESCE(s.display_name, ''),
	COALESCE(se.series_id, ''), COALESCE(se.title, ''),
	o.title IS NOT NULL, o.category IS NOT NULL, o.tree_category IS NOT NULL,
	o.subject_id IS NOT NULL, o.series_id IS NOT NULL,
	COALESCE(o.cover_item_id, ''), COALESCE(o.updated_at, ''), COALESCE(o.updated_by, ''), COALESCE(o.revision, 0)`

func adminOverrideHasAnyField(flags ...bool) bool {
	for _, f := range flags {
		if f {
			return true
		}
	}
	return false
}

func manualWorkFields(flags [5]bool, coverItemID string) []string {
	fields := []string{}
	names := []string{"title", "category", "treeCategory", "subjectId", "seriesId"}
	for i, flag := range flags {
		if flag {
			fields = append(fields, names[i])
		}
	}
	if coverItemID != "" {
		fields = append(fields, "cover")
	}
	return fields
}

func (s *AdminStore) adminWorkWhere(params AdminWorkListParams) (string, []any) {
	clauses := []string{`w.kind = 'work'`}
	args := []any{}
	if q := strings.TrimSpace(params.Query); q != "" {
		clauses = append(clauses, `LOWER(w.title) LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLike(q)+"%")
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
	if v := strings.TrimSpace(params.CollectionID); v != "" {
		clauses = append(clauses, `EXISTS (SELECT 1 FROM v2_collection_works cw WHERE cw.work_id = w.work_id AND cw.collection_id = ?)`)
		args = append(args, v)
	}
	if v := strings.TrimSpace(params.NotInCollection); v != "" {
		clauses = append(clauses, `NOT EXISTS (SELECT 1 FROM v2_collection_works cw WHERE cw.work_id = w.work_id AND cw.collection_id = ?)`)
		args = append(args, v)
	}
	hasOverride := `(o.title IS NOT NULL OR o.category IS NOT NULL OR o.tree_category IS NOT NULL OR o.subject_id IS NOT NULL OR o.series_id IS NOT NULL OR (o.cover_item_id IS NOT NULL AND o.cover_item_id <> ''))`
	switch strings.ToLower(strings.TrimSpace(params.Edited)) {
	case "", "all":
	case "true", "1", "edited":
		clauses = append(clauses, `EXISTS (SELECT 1 FROM v2_admin_work_overrides o WHERE o.work_id = w.work_id AND `+hasOverride+`)`)
	case "false", "0", "unedited":
		clauses = append(clauses, `NOT EXISTS (SELECT 1 FROM v2_admin_work_overrides o WHERE o.work_id = w.work_id AND `+hasOverride+`)`)
	}
	return strings.Join(clauses, " AND "), args
}

func adminWorkOrderBy(sortKey string) (string, error) {
	switch strings.TrimSpace(sortKey) {
	case "", "title":
		return `w.title ASC, w.work_id ASC`, nil
	case "-title":
		return `w.title DESC, w.work_id ASC`, nil
	case "item_count":
		return `w.item_count DESC, w.work_id ASC`, nil
	case "-item_count":
		return `w.item_count ASC, w.work_id ASC`, nil
	case "category":
		return `w.category ASC, w.title ASC, w.work_id ASC`, nil
	case "-category":
		return `w.category DESC, w.title ASC, w.work_id ASC`, nil
	case "id":
		return `w.work_id ASC`, nil
	case "-id":
		return `w.work_id DESC`, nil
	case "updated":
		return `COALESCE(o.updated_at, '') DESC, w.work_id ASC`, nil
	default:
		return "", fmt.Errorf("%w: unsupported sort %q", ErrInvalidParam, sortKey)
	}
}

func scanAdminWorkSummary(scanner rowScanner) (AdminWorkSummary, error) {
	var item AdminWorkSummary
	var subjectID, subjectType, subjectName, seriesID, seriesTitle string
	var fTitle, fCategory, fTree, fSubject, fSeries int
	var coverItemID string
	if err := scanner.Scan(
		&item.WorkID, &item.Kind, &item.Title, &item.Category, &item.TreeCategory,
		&item.ItemCount, &item.ItemBytes,
		&subjectID, &subjectType, &subjectName, &seriesID, &seriesTitle,
		&fTitle, &fCategory, &fTree, &fSubject, &fSeries,
		&coverItemID, &item.UpdatedAt, &item.UpdatedBy, &item.Revision,
	); err != nil {
		return AdminWorkSummary{}, err
	}
	item.Collections = []CollectionRef{}
	item.ManualFields = manualWorkFields([5]bool{fTitle != 0, fCategory != 0, fTree != 0, fSubject != 0, fSeries != 0}, coverItemID)
	item.HasOverride = len(item.ManualFields) > 0
	if subjectID != "" {
		item.Subject = &SubjectRef{SubjectID: subjectID, SubjectType: subjectType, DisplayName: subjectName}
	}
	if seriesID != "" {
		item.Series = &SeriesRef{SeriesID: seriesID, Title: seriesTitle}
	}
	return item, nil
}

func (s *AdminStore) ListAdminWorks(ctx context.Context, params AdminWorkListParams) (*AdminWorkListResult, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	page, pageSize, err := normalizePage(params.Page, params.PageSize)
	if err != nil {
		return nil, err
	}
	orderBy, err := adminWorkOrderBy(params.Sort)
	if err != nil {
		return nil, err
	}
	where, args := s.adminWorkWhere(params)
	result := &AdminWorkListResult{
		Items: []AdminWorkSummary{}, Page: page, PageSize: pageSize,
		Facets: AdminWorkFacets{Categories: []FacetValue{}, TreeCategories: []FacetValue{}, Subjects: []FacetValue{}},
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) `+adminWorkFromJoin+` WHERE `+where, args...).Scan(&result.Total); err != nil {
		return nil, err
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	offset := (page - 1) * pageSize
	rows, err := db.QueryContext(ctx,
		`SELECT `+adminWorkSelectColumns+` `+adminWorkFromJoin+` WHERE `+where+` ORDER BY `+orderBy+` LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), pageSize, offset)...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		item, scanErr := scanAdminWorkSummary(rows)
		if scanErr != nil {
			rows.Close()
			return nil, scanErr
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
	if err := s.loadAdminWorkCollections(ctx, db, result.Items); err != nil {
		return nil, err
	}
	if result.Facets.Categories, err = queryFacetValues(ctx, db,
		`SELECT w.category, '', COUNT(*) `+adminWorkFromJoin+` WHERE `+where+` GROUP BY w.category ORDER BY COUNT(*) DESC, w.category ASC`, args...); err != nil {
		return nil, err
	}
	if result.Facets.TreeCategories, err = queryFacetValues(ctx, db,
		`SELECT w.tree_category, '', COUNT(*) `+adminWorkFromJoin+` WHERE `+where+` GROUP BY w.tree_category ORDER BY COUNT(*) DESC, w.tree_category ASC`, args...); err != nil {
		return nil, err
	}
	if result.Facets.Subjects, err = queryFacetValues(ctx, db,
		`SELECT s.subject_id, s.display_name, COUNT(*) `+adminWorkFromJoin+` WHERE `+where+` AND s.subject_id IS NOT NULL GROUP BY s.subject_id, s.display_name ORDER BY COUNT(*) DESC, s.display_name ASC, s.subject_id ASC`, args...); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *AdminStore) loadAdminWorkCollections(ctx context.Context, db *sql.DB, items []AdminWorkSummary) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, 0, len(items))
	index := make(map[string]*AdminWorkSummary, len(items))
	for i := range items {
		ids = append(ids, items[i].WorkID)
		index[items[i].WorkID] = &items[i]
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := db.QueryContext(ctx, `
SELECT cw.work_id, c.collection_id, c.kind, c.title
FROM v2_collection_works cw
JOIN v2_collections c ON c.collection_id = cw.collection_id
WHERE cw.work_id IN (`+placeholders(len(ids))+`)
ORDER BY c.title ASC, c.collection_id ASC`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var workID string
		var ref CollectionRef
		if err := rows.Scan(&workID, &ref.CollectionID, &ref.Kind, &ref.Title); err != nil {
			return err
		}
		if item := index[workID]; item != nil {
			item.Collections = append(item.Collections, ref)
		}
	}
	return rows.Err()
}

func (s *AdminStore) adminWorkSummaryByID(ctx context.Context, db *sql.DB, workID string) (*AdminWorkSummary, error) {
	row := db.QueryRowContext(ctx,
		`SELECT `+adminWorkSelectColumns+` `+adminWorkFromJoin+` WHERE w.work_id = ? AND w.kind = 'work'`, workID)
	item, err := scanAdminWorkSummary(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	items := []AdminWorkSummary{item}
	if err := s.loadAdminWorkCollections(ctx, db, items); err != nil {
		return nil, err
	}
	return &items[0], nil
}

func (s *AdminStore) workMediaTypes(ctx context.Context, db *sql.DB, workID string) ([]MediaTypeCount, error) {
	rows, err := db.QueryContext(ctx, `
SELECT media_type, COUNT(*), COALESCE(SUM(size_bytes), 0)
FROM v2_work_items WHERE work_id = ?
GROUP BY media_type ORDER BY media_type ASC`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MediaTypeCount{}
	for rows.Next() {
		var item MediaTypeCount
		if err := rows.Scan(&item.MediaType, &item.ItemCount, &item.ItemBytes); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *AdminStore) GetAdminWork(ctx context.Context, workID string) (*AdminWorkDetail, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	workID, ok := validWorkID(workID)
	if !ok {
		return nil, ErrNotFound
	}
	work, err := s.adminWorkSummaryByID(ctx, db, workID)
	if err != nil {
		return nil, err
	}
	detail := &AdminWorkDetail{
		Work:        *work,
		Collections: work.Collections,
		MediaTypes:  []MediaTypeCount{},
		Override:    AdminWorkOverrideInfo{ManualFields: work.ManualFields, Revision: work.Revision, UpdatedAt: work.UpdatedAt, UpdatedBy: work.UpdatedBy},
	}
	if detail.MediaTypes, err = s.workMediaTypes(ctx, db, workID); err != nil {
		return nil, err
	}
	var baseTitle, baseCategory, baseTree, baseSubject, baseSeries string
	var coverItemID sql.NullString
	err = db.QueryRowContext(ctx, `
SELECT base_title, base_category, base_tree_category, base_subject_id, base_series_id, cover_item_id
FROM v2_admin_work_overrides WHERE work_id = ?`, workID).Scan(
		&baseTitle, &baseCategory, &baseTree, &baseSubject, &baseSeries, &coverItemID,
	)
	if errors.Is(err, sql.ErrNoRows) {
		baseTitle, baseCategory, baseTree = work.Title, work.Category, work.TreeCategory
		if work.Subject != nil {
			baseSubject = work.Subject.SubjectID
		}
		if work.Series != nil {
			baseSeries = work.Series.SeriesID
		}
	} else if err != nil {
		return nil, err
	}
	detail.Base = AdminWorkBase{Title: baseTitle, Category: baseCategory, TreeCategory: baseTree, SubjectID: baseSubject, SeriesID: baseSeries}
	if coverItemID.Valid && coverItemID.String != "" {
		detail.Override.CoverItemID = coverItemID.String
	}
	// Default cover is the first visible image item in display order.
	err = db.QueryRowContext(ctx, `
SELECT item_id FROM v2_work_items
WHERE work_id = ? AND media_type = 'image'
ORDER BY ordinal ASC, item_id ASC LIMIT 1`, workID).Scan(&detail.DefaultCoverItem)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if detail.Override.CoverItemID != "" {
		detail.EffectiveCover = detail.Override.CoverItemID
	} else {
		detail.EffectiveCover = detail.DefaultCoverItem
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM v2_work_items WHERE work_id = ? AND media_type = 'image'`, workID).Scan(&detail.CoverCandidates); err != nil {
		return nil, err
	}
	return detail, nil
}

func (s *AdminStore) ListAdminWorkItems(ctx context.Context, workID, mediaType, query, sortKey string, page, pageSize int) (*AdminWorkItemList, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	workID, ok := validWorkID(workID)
	if !ok {
		return nil, ErrNotFound
	}
	var exists int
	if err := db.QueryRowContext(ctx, `SELECT 1 FROM v2_works WHERE work_id = ? AND kind = 'work'`, workID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	page, pageSize, err = normalizePage(page, pageSize)
	if err != nil {
		return nil, err
	}
	mediaType = strings.TrimSpace(mediaType)
	if mediaType != "" && !validMediaType(mediaType) {
		return nil, fmt.Errorf("%w: unsupported mediaType %q", ErrInvalidParam, mediaType)
	}
	orderBy := `ordinal ASC, item_id ASC`
	switch strings.TrimSpace(sortKey) {
	case "", "order":
	case "-order":
		orderBy = `ordinal DESC, item_id DESC`
	case "name":
		orderBy = `file_name ASC, item_id ASC`
	case "-name":
		orderBy = `file_name DESC, item_id ASC`
	case "size":
		orderBy = `size_bytes DESC, item_id ASC`
	case "-size":
		orderBy = `size_bytes ASC, item_id ASC`
	case "id":
		orderBy = `item_id ASC`
	case "-id":
		orderBy = `item_id DESC`
	default:
		return nil, fmt.Errorf("%w: unsupported sort %q", ErrInvalidParam, sortKey)
	}
	clauses := []string{`work_id = ?`}
	args := []any{workID}
	if mediaType != "" {
		clauses = append(clauses, `media_type = ?`)
		args = append(args, mediaType)
	}
	if q := strings.TrimSpace(query); q != "" {
		clauses = append(clauses, `LOWER(file_name) LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLike(q)+"%")
	}
	where := strings.Join(clauses, " AND ")
	result := &AdminWorkItemList{WorkID: workID, Items: []AdminWorkItem{}, Page: page, PageSize: pageSize, MediaTypes: []MediaTypeCount{}}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM v2_work_items WHERE `+where, args...).Scan(&result.Total); err != nil {
		return nil, err
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	manualCover := ""
	_ = db.QueryRowContext(ctx, `SELECT COALESCE(cover_item_id, '') FROM v2_admin_work_overrides WHERE work_id = ?`, workID).Scan(&manualCover)
	offset := (page - 1) * pageSize
	rows, err := db.QueryContext(ctx, `
SELECT item_id, work_id, media_type, file_name, size_bytes, ordinal
FROM v2_work_items WHERE `+where+` ORDER BY `+orderBy+` LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), pageSize, offset)...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var item AdminWorkItem
		if err := rows.Scan(&item.ItemID, &item.WorkID, &item.MediaType, &item.FileName, &item.SizeBytes, &item.Order); err != nil {
			rows.Close()
			return nil, err
		}
		item.CoverEligible = item.MediaType == "image"
		item.ManualCover = item.ItemID == manualCover
		result.Items = append(result.Items, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if result.MediaTypes, err = s.workMediaTypes(ctx, db, workID); err != nil {
		return nil, err
	}
	return result, nil
}

// ---------------------------------------------------------------------------
// Work override mutation helpers
// ---------------------------------------------------------------------------

type workOverrideRow struct {
	workID           string
	title            sql.NullString
	category         sql.NullString
	treeCategory     sql.NullString
	subjectID        sql.NullString
	seriesID         sql.NullString
	coverItemID      sql.NullString
	baseTitle        string
	baseCategory     string
	baseTreeCategory string
	baseSubjectID    string
	baseSubjectOrd   int
	baseSeriesID     string
	baseSeriesOrd    int
	revision         int
}

func loadWorkOverride(ctx context.Context, tx *sql.Tx, workID string) (*workOverrideRow, error) {
	row := &workOverrideRow{workID: workID}
	err := tx.QueryRowContext(ctx, `
SELECT title, category, tree_category, subject_id, series_id, cover_item_id,
       base_title, base_category, base_tree_category, base_subject_id, base_subject_ordinal,
       base_series_id, base_series_ordinal, revision
FROM v2_admin_work_overrides WHERE work_id = ?`, workID).Scan(
		&row.title, &row.category, &row.treeCategory, &row.subjectID, &row.seriesID, &row.coverItemID,
		&row.baseTitle, &row.baseCategory, &row.baseTreeCategory, &row.baseSubjectID, &row.baseSubjectOrd,
		&row.baseSeriesID, &row.baseSeriesOrd, &row.revision,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

func workExists(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, workID string) (title, category, tree, subjectID, seriesID string, err error) {
	err = q.QueryRowContext(ctx, `
SELECT title, category, tree_category, subject_id, series_id FROM v2_works WHERE work_id = ? AND kind = 'work'`, workID).Scan(
		&title, &category, &tree, &subjectID, &seriesID,
	)
	return
}

func workVisible(ctx context.Context, tx *sql.Tx, workID string) (bool, error) {
	var one int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM v2_works WHERE work_id = ? AND kind = 'work'`, workID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func captureWorkBase(ctx context.Context, tx *sql.Tx, workID string) (*workOverrideRow, error) {
	title, category, tree, subjectID, seriesID, err := workExists(ctx, tx, workID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	row := &workOverrideRow{
		workID: workID, baseTitle: title, baseCategory: category, baseTreeCategory: tree,
		baseSubjectID: subjectID, baseSubjectOrd: -1, baseSeriesID: seriesID, baseSeriesOrd: -1, revision: 0,
	}
	if subjectID != "" {
		var ordinal int
		if err := tx.QueryRowContext(ctx, `SELECT ordinal FROM v2_subject_works WHERE subject_id = ? AND work_id = ?`, subjectID, workID).Scan(&ordinal); err == nil {
			row.baseSubjectOrd = ordinal
		}
	}
	if seriesID != "" {
		var ordinal int
		if err := tx.QueryRowContext(ctx, `SELECT ordinal FROM v2_series_works WHERE series_id = ? AND work_id = ?`, seriesID, workID).Scan(&ordinal); err == nil {
			row.baseSeriesOrd = ordinal
		}
	}
	return row, nil
}

func saveWorkOverride(ctx context.Context, tx *sql.Tx, row *workOverrideRow, actor string) error {
	_, err := tx.ExecContext(ctx, `
INSERT INTO v2_admin_work_overrides (
    work_id, title, category, tree_category, subject_id, series_id, cover_item_id,
    base_title, base_category, base_tree_category, base_subject_id, base_subject_ordinal,
    base_series_id, base_series_ordinal, updated_at, updated_by, revision
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(work_id) DO UPDATE SET
    title = excluded.title, category = excluded.category, tree_category = excluded.tree_category,
    subject_id = excluded.subject_id, series_id = excluded.series_id, cover_item_id = excluded.cover_item_id,
    updated_at = excluded.updated_at, updated_by = excluded.updated_by, revision = excluded.revision`,
		row.workID, row.title, row.category, row.treeCategory, row.subjectID, row.seriesID, row.coverItemID,
		row.baseTitle, row.baseCategory, row.baseTreeCategory, row.baseSubjectID, row.baseSubjectOrd,
		row.baseSeriesID, row.baseSeriesOrd, nowRFC3339Nano(), actor, row.revision,
	)
	return err
}

func workOverrideHasContent(row *workOverrideRow) bool {
	if row == nil {
		return false
	}
	return row.title.Valid || row.category.Valid || row.treeCategory.Valid || row.subjectID.Valid || row.seriesID.Valid || (row.coverItemID.Valid && row.coverItemID.String != "")
}

// applyWorkAndSubjectOverrides materializes manual work/subject/collection
// field overrides into the display tables. When refreshBase is true (called
// inside the import transaction) the base_* snapshots are first refreshed from
// the freshly imported tables. Subject/series membership tables stay in sync
// and all derived counters are recomputed.
func applyWorkAndSubjectOverrides(ctx context.Context, tx *sql.Tx, refreshBase bool) error {
	type workRow struct {
		workID           string
		title            sql.NullString
		category         sql.NullString
		treeCategory     sql.NullString
		subjectID        sql.NullString
		seriesID         sql.NullString
		baseTitle        string
		baseCategory     string
		baseTreeCategory string
		baseSubjectID    string
		baseSubjectOrd   int
		baseSeriesID     string
		baseSeriesOrd    int
	}
	rows, err := tx.QueryContext(ctx, `
SELECT work_id, title, category, tree_category, subject_id, series_id,
       base_title, base_category, base_tree_category, base_subject_id, base_subject_ordinal,
       base_series_id, base_series_ordinal
FROM v2_admin_work_overrides ORDER BY work_id ASC`)
	if err != nil {
		return err
	}
	works := []workRow{}
	for rows.Next() {
		var row workRow
		if err := rows.Scan(&row.workID, &row.title, &row.category, &row.treeCategory, &row.subjectID, &row.seriesID,
			&row.baseTitle, &row.baseCategory, &row.baseTreeCategory, &row.baseSubjectID, &row.baseSubjectOrd,
			&row.baseSeriesID, &row.baseSeriesOrd); err != nil {
			rows.Close()
			return err
		}
		works = append(works, row)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}

	if refreshBase {
		for i := range works {
			row := &works[i]
			title, category, tree, subjectID, seriesID, err := workExists(ctx, tx, row.workID)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			row.baseTitle, row.baseCategory, row.baseTreeCategory = title, category, tree
			row.baseSubjectID, row.baseSeriesID = subjectID, seriesID
			row.baseSubjectOrd, row.baseSeriesOrd = -1, -1
			if subjectID != "" {
				var ordinal int
				if err := tx.QueryRowContext(ctx, `SELECT ordinal FROM v2_subject_works WHERE subject_id = ? AND work_id = ?`, subjectID, row.workID).Scan(&ordinal); err == nil {
					row.baseSubjectOrd = ordinal
				}
			}
			if seriesID != "" {
				var ordinal int
				if err := tx.QueryRowContext(ctx, `SELECT ordinal FROM v2_series_works WHERE series_id = ? AND work_id = ?`, seriesID, row.workID).Scan(&ordinal); err == nil {
					row.baseSeriesOrd = ordinal
				}
			}
			if _, err := tx.ExecContext(ctx, `
UPDATE v2_admin_work_overrides
SET base_title = ?, base_category = ?, base_tree_category = ?, base_subject_id = ?, base_subject_ordinal = ?,
    base_series_id = ?, base_series_ordinal = ?
WHERE work_id = ?`,
				row.baseTitle, row.baseCategory, row.baseTreeCategory, row.baseSubjectID, row.baseSubjectOrd,
				row.baseSeriesID, row.baseSeriesOrd, row.workID); err != nil {
				return err
			}
		}
	}

	// Subject overrides (including manually created authors).
	subRows, err := tx.QueryContext(ctx, `
SELECT subject_id, display_name, author, top_level_tag, main_tag, created,
       base_display_name, base_author, base_top_level_tag, base_main_tag
FROM v2_admin_subject_overrides ORDER BY subject_id ASC`)
	if err != nil {
		return err
	}
	type subjectRow struct {
		subjectID                                       string
		displayName, author, topLevel, mainTag          sql.NullString
		created                                         int
		baseDisplay, baseAuthor, baseTopLevel, baseMain string
	}
	subjects := []subjectRow{}
	for subRows.Next() {
		var row subjectRow
		if err := subRows.Scan(&row.subjectID, &row.displayName, &row.author, &row.topLevel, &row.mainTag, &row.created,
			&row.baseDisplay, &row.baseAuthor, &row.baseTopLevel, &row.baseMain); err != nil {
			subRows.Close()
			return err
		}
		subjects = append(subjects, row)
	}
	if err := subRows.Err(); err != nil {
		subRows.Close()
		return err
	}
	if err := subRows.Close(); err != nil {
		return err
	}
	for _, row := range subjects {
		if refreshBase && row.created == 0 {
			var displayName, author, topLevel, mainTag string
			err := tx.QueryRowContext(ctx, `SELECT display_name, author, top_level_tag, main_tag FROM v2_subjects WHERE subject_id = ?`, row.subjectID).Scan(&displayName, &author, &topLevel, &mainTag)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `
UPDATE v2_admin_subject_overrides
SET base_display_name = ?, base_author = ?, base_top_level_tag = ?, base_main_tag = ?
WHERE subject_id = ?`, displayName, author, topLevel, mainTag, row.subjectID); err != nil {
				return err
			}
			row.baseDisplay, row.baseAuthor, row.baseTopLevel, row.baseMain = displayName, author, topLevel, mainTag
		}
		effectiveDisplay := row.baseDisplay
		if row.displayName.Valid {
			effectiveDisplay = row.displayName.String
		}
		effectiveAuthor := row.baseAuthor
		if row.author.Valid {
			effectiveAuthor = row.author.String
		}
		effectiveTop := row.baseTopLevel
		if row.topLevel.Valid {
			effectiveTop = row.topLevel.String
		}
		effectiveMain := row.baseMain
		if row.mainTag.Valid {
			effectiveMain = row.mainTag.String
		}
		if row.created == 1 {
			if _, err := tx.ExecContext(ctx, `
INSERT INTO v2_subjects (subject_id, subject_type, display_name, top_level_tag, author, main_tag, work_count, collection_count, item_count, item_bytes)
VALUES (?, 'creator', ?, ?, ?, ?, 0, 0, 0, 0)
ON CONFLICT(subject_id) DO UPDATE SET
    display_name = excluded.display_name, top_level_tag = excluded.top_level_tag,
    author = excluded.author, main_tag = excluded.main_tag`,
				row.subjectID, effectiveDisplay, effectiveTop, effectiveAuthor, effectiveMain); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE v2_subjects SET display_name = ?, author = ?, top_level_tag = ?, main_tag = ?
WHERE subject_id = ?`, effectiveDisplay, effectiveAuthor, effectiveTop, effectiveMain, row.subjectID); err != nil {
			return err
		}
	}

	// Apply work field overrides and sync subject/series membership.
	for _, row := range works {
		var workVisible int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM v2_works WHERE work_id = ? AND kind = 'work'`, row.workID).Scan(&workVisible); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				// The work is no longer visible in this dataset; leave its
				// override row dormant rather than resurrecting hidden data.
				continue
			}
			return err
		}
		title := row.baseTitle
		if row.title.Valid {
			title = row.title.String
		}
		category := row.baseCategory
		if row.category.Valid {
			category = row.category.String
		}
		tree := row.baseTreeCategory
		if row.treeCategory.Valid {
			tree = row.treeCategory.String
		}
		subjectID := row.baseSubjectID
		if row.subjectID.Valid {
			subjectID = row.subjectID.String
		}
		seriesID := row.baseSeriesID
		if row.seriesID.Valid {
			seriesID = row.seriesID.String
		}
		if subjectID != "" {
			var exists int
			if err := tx.QueryRowContext(ctx, `SELECT 1 FROM v2_subjects WHERE subject_id = ?`, subjectID).Scan(&exists); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					// Never materialize an assignment to an invisible/unknown author.
					subjectID = row.baseSubjectID
				} else {
					return err
				}
			}
		}
		if seriesID != "" {
			var exists int
			if err := tx.QueryRowContext(ctx, `SELECT 1 FROM v2_series WHERE series_id = ?`, seriesID).Scan(&exists); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					seriesID = row.baseSeriesID
				} else {
					return err
				}
			}
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE v2_works SET title = ?, category = ?, tree_category = ?, subject_id = ?, series_id = ?
WHERE work_id = ? AND kind = 'work'`, title, category, tree, subjectID, seriesID, row.workID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM v2_subject_works WHERE work_id = ? AND subject_id <> ?`, row.workID, subjectID); err != nil {
			return err
		}
		if subjectID != "" {
			ordinal := -1
			if subjectID == row.baseSubjectID {
				ordinal = row.baseSubjectOrd
			}
			if ordinal < 0 {
				var existing int
				err := tx.QueryRowContext(ctx, `SELECT ordinal FROM v2_subject_works WHERE subject_id = ? AND work_id = ?`, subjectID, row.workID).Scan(&existing)
				if err == nil {
					ordinal = existing
				} else if !errors.Is(err, sql.ErrNoRows) {
					return err
				}
			}
			if ordinal < 0 {
				if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(ordinal) + 1, 0) FROM v2_subject_works WHERE subject_id = ?`, subjectID).Scan(&ordinal); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO v2_subject_works (subject_id, work_id, ordinal) VALUES (?, ?, ?)`, subjectID, row.workID, ordinal); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM v2_series_works WHERE work_id = ? AND series_id <> ?`, row.workID, seriesID); err != nil {
			return err
		}
		if seriesID != "" {
			ordinal := -1
			if seriesID == row.baseSeriesID {
				ordinal = row.baseSeriesOrd
			}
			if ordinal < 0 {
				var existing int
				err := tx.QueryRowContext(ctx, `SELECT ordinal FROM v2_series_works WHERE series_id = ? AND work_id = ?`, seriesID, row.workID).Scan(&existing)
				if err == nil {
					ordinal = existing
				} else if !errors.Is(err, sql.ErrNoRows) {
					return err
				}
			}
			if ordinal < 0 {
				if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(ordinal) + 1, 0) FROM v2_series_works WHERE series_id = ?`, seriesID).Scan(&ordinal); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO v2_series_works (series_id, work_id, ordinal) VALUES (?, ?, ?)`, seriesID, row.workID, ordinal); err != nil {
				return err
			}
		}
	}

	// Collection field overrides apply to both the collection table and its
	// corresponding v2_works row so list/detail queries agree.
	colRows, err := tx.QueryContext(ctx, `
SELECT collection_id, title, category, tree_category, base_title, base_category, base_tree_category
FROM v2_admin_collection_overrides ORDER BY collection_id ASC`)
	if err != nil {
		return err
	}
	type collectionRow struct {
		collectionID                              string
		title, category, treeCategory             sql.NullString
		baseTitle, baseCategory, baseTreeCategory string
	}
	collections := []collectionRow{}
	for colRows.Next() {
		var row collectionRow
		if err := colRows.Scan(&row.collectionID, &row.title, &row.category, &row.treeCategory,
			&row.baseTitle, &row.baseCategory, &row.baseTreeCategory); err != nil {
			colRows.Close()
			return err
		}
		collections = append(collections, row)
	}
	if err := colRows.Err(); err != nil {
		colRows.Close()
		return err
	}
	if err := colRows.Close(); err != nil {
		return err
	}
	for _, row := range collections {
		if refreshBase {
			var title, category, tree string
			err := tx.QueryRowContext(ctx, `SELECT title, category, tree_category FROM v2_collections WHERE collection_id = ?`, row.collectionID).Scan(&title, &category, &tree)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `
UPDATE v2_admin_collection_overrides SET base_title = ?, base_category = ?, base_tree_category = ?
WHERE collection_id = ?`, title, category, tree, row.collectionID); err != nil {
				return err
			}
			row.baseTitle, row.baseCategory, row.baseTreeCategory = title, category, tree
		}
		title := row.baseTitle
		if row.title.Valid {
			title = row.title.String
		}
		category := row.baseCategory
		if row.category.Valid {
			category = row.category.String
		}
		tree := row.baseTreeCategory
		if row.treeCategory.Valid {
			tree = row.treeCategory.String
		}
		if _, err := tx.ExecContext(ctx, `UPDATE v2_collections SET title = ?, category = ?, tree_category = ? WHERE collection_id = ?`, title, category, tree, row.collectionID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE v2_works SET title = ?, category = ?, tree_category = ? WHERE work_id = ?`, title, category, tree, row.collectionID); err != nil {
			return err
		}
	}
	return recomputeAdminCounts(ctx, tx)
}

const recomputeAdminCountsSQL = `
UPDATE v2_subjects SET
    work_count = (SELECT COUNT(*) FROM v2_subject_works sw JOIN v2_works w ON w.work_id = sw.work_id WHERE sw.subject_id = v2_subjects.subject_id AND w.kind = 'work'),
    collection_count = (SELECT COUNT(*) FROM v2_subject_works sw JOIN v2_collections c ON c.collection_id = sw.work_id WHERE sw.subject_id = v2_subjects.subject_id),
    item_count = (SELECT COALESCE(SUM(w.item_count), 0) FROM v2_subject_works sw JOIN v2_works w ON w.work_id = sw.work_id WHERE sw.subject_id = v2_subjects.subject_id),
    item_bytes = (SELECT COALESCE(SUM(w.item_bytes), 0) FROM v2_subject_works sw JOIN v2_works w ON w.work_id = sw.work_id WHERE sw.subject_id = v2_subjects.subject_id);

UPDATE v2_series SET
    work_count = (SELECT COUNT(*) FROM v2_series_works sw JOIN v2_works w ON w.work_id = sw.work_id WHERE sw.series_id = v2_series.series_id AND w.kind = 'work'),
    item_count = (SELECT COALESCE(SUM(w.item_count), 0) FROM v2_series_works sw JOIN v2_works w ON w.work_id = sw.work_id WHERE sw.series_id = v2_series.series_id),
    item_bytes = (SELECT COALESCE(SUM(w.item_bytes), 0) FROM v2_series_works sw JOIN v2_works w ON w.work_id = sw.work_id WHERE sw.series_id = v2_series.series_id);

UPDATE v2_collections SET
    member_count = (SELECT COUNT(*) FROM v2_collection_works cw WHERE cw.collection_id = v2_collections.collection_id),
    work_count = (SELECT COUNT(*) FROM v2_collection_works cw JOIN v2_works w ON w.work_id = cw.work_id WHERE cw.collection_id = v2_collections.collection_id AND w.kind = 'work'),
    collection_count = (SELECT COUNT(*) FROM v2_collection_works cw JOIN v2_collections c ON c.collection_id = cw.work_id WHERE cw.collection_id = v2_collections.collection_id);
`

func recomputeAdminCounts(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, recomputeAdminCountsSQL); err != nil {
		return fmt.Errorf("recompute admin counts: %w", err)
	}
	return nil
}

// AdminWorkUpdate carries pointer fields so omitted fields keep their current
// manual state while explicitly supplied values are validated and stored.
type AdminWorkUpdate struct {
	Title        *string  `json:"title"`
	Category     *string  `json:"category"`
	TreeCategory *string  `json:"treeCategory"`
	SubjectID    *string  `json:"subjectId"`
	SeriesID     *string  `json:"seriesId"`
	ResetFields  []string `json:"resetFields"`
}

func normalizeManualText(value, field string, max int, allowEmpty bool) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" && !allowEmpty {
		return "", fmt.Errorf("%w: %s 不能为空", ErrInvalidParam, field)
	}
	if len([]rune(value)) > max {
		return "", fmt.Errorf("%w: %s 超过 %d 个字符", ErrInvalidParam, field, max)
	}
	return value, nil
}

func (s *AdminStore) UpdateAdminWork(ctx context.Context, workID string, input AdminWorkUpdate, actor string) (*AdminWorkDetail, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	workID, ok := validWorkID(workID)
	if !ok {
		return nil, ErrNotFound
	}
	resets := map[string]bool{}
	for _, field := range input.ResetFields {
		switch strings.TrimSpace(field) {
		case "title", "category", "treeCategory", "subjectId", "seriesId", "cover":
			resets[strings.TrimSpace(field)] = true
		default:
			return nil, fmt.Errorf("%w: 不支持重置字段 %q", ErrInvalidParam, field)
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	row, err := loadWorkOverride(ctx, tx, workID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		exists, existsErr := workVisible(ctx, tx, workID)
		if existsErr != nil {
			return nil, existsErr
		}
		if !exists {
			return nil, ErrNotFound
		}
		if row, err = captureWorkBase(ctx, tx, workID); err != nil {
			return nil, err
		}
	}
	set := func(dest *sql.NullString, value *string, field string, max int, allowEmpty bool) error {
		if value == nil {
			return nil
		}
		clean, err := normalizeManualText(*value, field, max, allowEmpty)
		if err != nil {
			return err
		}
		*dest = sql.NullString{String: clean, Valid: true}
		return nil
	}
	if err := set(&row.title, input.Title, "标题", 200, false); err != nil {
		return nil, err
	}
	if err := set(&row.category, input.Category, "分类", 64, false); err != nil {
		return nil, err
	}
	if err := set(&row.treeCategory, input.TreeCategory, "目录分类", 64, true); err != nil {
		return nil, err
	}
	if input.SubjectID != nil {
		clean := strings.TrimSpace(*input.SubjectID)
		if clean != "" {
			var exists int
			if err := tx.QueryRowContext(ctx, `SELECT 1 FROM v2_subjects WHERE subject_id = ?`, clean).Scan(&exists); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return nil, fmt.Errorf("%w: 所选作者不存在或不可见", ErrInvalidParam)
				}
				return nil, err
			}
		}
		row.subjectID = sql.NullString{String: clean, Valid: true}
	}
	if input.SeriesID != nil {
		clean := strings.TrimSpace(*input.SeriesID)
		if clean != "" {
			var exists int
			if err := tx.QueryRowContext(ctx, `SELECT 1 FROM v2_series WHERE series_id = ?`, clean).Scan(&exists); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return nil, fmt.Errorf("%w: 所选系列不存在或不可见", ErrInvalidParam)
				}
				return nil, err
			}
		}
		row.seriesID = sql.NullString{String: clean, Valid: true}
	}
	if resets["title"] {
		row.title = sql.NullString{}
	}
	if resets["category"] {
		row.category = sql.NullString{}
	}
	if resets["treeCategory"] {
		row.treeCategory = sql.NullString{}
	}
	if resets["subjectId"] {
		row.subjectID = sql.NullString{}
	}
	if resets["seriesId"] {
		row.seriesID = sql.NullString{}
	}
	if resets["cover"] {
		row.coverItemID = sql.NullString{}
	}
	row.revision++
	// Persist the row even when every field is being reset: the apply step
	// reads override rows from the database, so the cleared row must be visible
	// there to restore base values before it is removed.
	if err := saveWorkOverride(ctx, tx, row, actor); err != nil {
		return nil, err
	}
	if err := applyWorkAndSubjectOverrides(ctx, tx, false); err != nil {
		return nil, err
	}
	if !workOverrideHasContent(row) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM v2_admin_work_overrides WHERE work_id = ?`, workID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true
	return s.GetAdminWork(ctx, workID)
}

func (s *AdminStore) validateCoverItem(ctx context.Context, db *sql.DB, workID, itemID string) error {
	var src ImageSource
	err := db.QueryRowContext(ctx, `
SELECT wi.work_id, wi.item_id, wi.path, wi.size_bytes, wi.mtime_ns, wi.inode, wi.phase, wi.dev, w.title, wi.file_name, wi.ordinal
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE w.work_id = ? AND wi.work_id = w.work_id AND wi.item_id = ? AND wi.media_type = 'image'`, workID, itemID).Scan(
		&src.WorkID, &src.ItemID, &src.Path, &src.SizeBytes, &src.MtimeNS, &src.Inode, &src.phase, &src.dev, &src.WorkTitle, &src.FileName, &src.Order,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: 所选封面必须是当前作品的可见图片条目", ErrInvalidParam)
	}
	if err != nil {
		return err
	}
	if err := ValidateRelPath(src.Path); err != nil {
		return fmt.Errorf("%w: 所选封面条目不符合安全路径约束", ErrInvalidParam)
	}
	if s.images != nil {
		if _, _, err := s.images.Thumbnail(ctx, &src); err != nil {
			return fmt.Errorf("%w: 所选封面文件不可读取或不是合规图片", ErrInvalidParam)
		}
	}
	return nil
}

func (s *AdminStore) SetAdminWorkCover(ctx context.Context, workID, itemID, actor string) (*AdminWorkDetail, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	workID, ok := validWorkID(workID)
	if !ok {
		return nil, ErrNotFound
	}
	itemID = strings.TrimSpace(itemID)
	// Visibility first: hidden or unknown works are indistinguishable from
	// missing ids regardless of the requested item id.
	var visibleWork int
	if err := db.QueryRowContext(ctx, `SELECT 1 FROM v2_works WHERE work_id = ? AND kind = 'work'`, workID).Scan(&visibleWork); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if itemID != "" {
		if !itemIDPattern.MatchString(itemID) {
			return nil, fmt.Errorf("%w: 封面条目 ID 无效", ErrInvalidParam)
		}
		if err := s.validateCoverItem(ctx, db, workID, itemID); err != nil {
			return nil, err
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	row, err := loadWorkOverride(ctx, tx, workID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		if itemID == "" {
			// Clearing an unset cover is a no-op after visibility check.
			exists, existsErr := workVisible(ctx, tx, workID)
			if existsErr != nil {
				return nil, existsErr
			}
			if !exists {
				return nil, ErrNotFound
			}
			if err := tx.Commit(); err != nil {
				return nil, err
			}
			committed = true
			return s.GetAdminWork(ctx, workID)
		}
		if row, err = captureWorkBase(ctx, tx, workID); err != nil {
			return nil, err
		}
	}
	if itemID == "" {
		row.coverItemID = sql.NullString{}
	} else {
		row.coverItemID = sql.NullString{String: itemID, Valid: true}
	}
	row.revision++
	if workOverrideHasContent(row) {
		if err := saveWorkOverride(ctx, tx, row, actor); err != nil {
			return nil, err
		}
	} else if _, err := tx.ExecContext(ctx, `DELETE FROM v2_admin_work_overrides WHERE work_id = ?`, workID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true
	return s.GetAdminWork(ctx, workID)
}

func (s *AdminStore) ResetAdminWorkOverrides(ctx context.Context, workID, actor string) (*AdminWorkDetail, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	workID, ok := validWorkID(workID)
	if !ok {
		return nil, ErrNotFound
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	row, err := loadWorkOverride(ctx, tx, workID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		exists, existsErr := workVisible(ctx, tx, workID)
		if existsErr != nil {
			return nil, existsErr
		}
		if !exists {
			return nil, ErrNotFound
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		committed = true
		return s.GetAdminWork(ctx, workID)
	}
	row.title, row.category, row.treeCategory, row.subjectID, row.seriesID, row.coverItemID = sql.NullString{}, sql.NullString{}, sql.NullString{}, sql.NullString{}, sql.NullString{}, sql.NullString{}
	row.revision++
	if err := saveWorkOverride(ctx, tx, row, actor); err != nil {
		return nil, err
	}
	if err := applyWorkAndSubjectOverrides(ctx, tx, false); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM v2_admin_work_overrides WHERE work_id = ?`, workID); err != nil {
		return nil, err
	}
	_ = actor
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true
	return s.GetAdminWork(ctx, workID)
}

// ---------------------------------------------------------------------------
// Collections
// ---------------------------------------------------------------------------

type AdminCollectionListParams struct {
	Query        string
	Kind         string
	Category     string
	TreeCategory string
	Edited       string
	Sort         string
	Page         int
	PageSize     int
}

const adminCollectionFromJoin = `FROM v2_collections c
	JOIN v2_works w ON w.work_id = c.collection_id
	LEFT JOIN v2_subjects s ON s.subject_id = w.subject_id
	LEFT JOIN v2_admin_collection_overrides co ON co.collection_id = c.collection_id`

const adminCollectionSelectColumns = `c.collection_id, c.kind, c.category, c.tree_category, c.title,
	c.direct_item_count, c.direct_item_bytes, c.member_count, c.work_count, c.collection_count,
	COALESCE(s.subject_id, ''), COALESCE(s.subject_type, ''), COALESCE(s.display_name, ''),
	co.title IS NOT NULL, co.category IS NOT NULL, co.tree_category IS NOT NULL,
	COALESCE(co.updated_at, ''), COALESCE(co.updated_by, ''), COALESCE(co.revision, 0),
	EXISTS (SELECT 1 FROM v2_admin_collection_members m WHERE m.collection_id = c.collection_id)`

func scanAdminCollectionSummary(scanner rowScanner) (AdminCollectionSummary, error) {
	var item AdminCollectionSummary
	var subjectID, subjectType, subjectName string
	var fTitle, fCategory, fTree, memberOverride int
	if err := scanner.Scan(
		&item.CollectionID, &item.Kind, &item.Category, &item.TreeCategory, &item.Title,
		&item.DirectItemCount, &item.DirectItemBytes, &item.MemberCount, &item.WorkCount, &item.CollectionCount,
		&subjectID, &subjectType, &subjectName,
		&fTitle, &fCategory, &fTree,
		&item.UpdatedAt, &item.UpdatedBy, &item.Revision, &memberOverride,
	); err != nil {
		return AdminCollectionSummary{}, err
	}
	if subjectID != "" {
		item.Subject = &SubjectRef{SubjectID: subjectID, SubjectType: subjectType, DisplayName: subjectName}
	}
	item.MemberOverride = memberOverride != 0
	fields := []string{}
	if fTitle != 0 {
		fields = append(fields, "title")
	}
	if fCategory != 0 {
		fields = append(fields, "category")
	}
	if fTree != 0 {
		fields = append(fields, "treeCategory")
	}
	if item.MemberOverride {
		fields = append(fields, "members")
	}
	item.ManualFields = fields
	item.HasOverride = len(fields) > 0
	return item, nil
}

func (s *AdminStore) adminCollectionWhere(params AdminCollectionListParams) (string, []any) {
	clauses := []string{`1 = 1`}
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
	edited := `(EXISTS (SELECT 1 FROM v2_admin_collection_overrides co WHERE co.collection_id = c.collection_id AND (co.title IS NOT NULL OR co.category IS NOT NULL OR co.tree_category IS NOT NULL)) OR EXISTS (SELECT 1 FROM v2_admin_collection_members m WHERE m.collection_id = c.collection_id))`
	switch strings.ToLower(strings.TrimSpace(params.Edited)) {
	case "", "all":
	case "true", "1", "edited":
		clauses = append(clauses, edited)
	case "false", "0", "unedited":
		clauses = append(clauses, `NOT `+edited)
	}
	return strings.Join(clauses, " AND "), args
}

func adminCollectionOrderBy(sortKey string) (string, error) {
	switch strings.TrimSpace(sortKey) {
	case "", "title":
		return `c.title ASC, c.collection_id ASC`, nil
	case "-title":
		return `c.title DESC, c.collection_id ASC`, nil
	case "member_count":
		return `c.member_count DESC, c.title ASC, c.collection_id ASC`, nil
	case "-member_count":
		return `c.member_count ASC, c.title ASC, c.collection_id ASC`, nil
	case "direct_item_count":
		return `c.direct_item_count DESC, c.title ASC, c.collection_id ASC`, nil
	case "-direct_item_count":
		return `c.direct_item_count ASC, c.title ASC, c.collection_id ASC`, nil
	case "id":
		return `c.collection_id ASC`, nil
	case "-id":
		return `c.collection_id DESC`, nil
	case "updated":
		return `COALESCE(co.updated_at, '') DESC, c.title ASC, c.collection_id ASC`, nil
	default:
		return "", fmt.Errorf("%w: unsupported sort %q", ErrInvalidParam, sortKey)
	}
}

func (s *AdminStore) ListAdminCollections(ctx context.Context, params AdminCollectionListParams) (*AdminCollectionListResult, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	page, pageSize, err := normalizePage(params.Page, params.PageSize)
	if err != nil {
		return nil, err
	}
	orderBy, err := adminCollectionOrderBy(params.Sort)
	if err != nil {
		return nil, err
	}
	where, args := s.adminCollectionWhere(params)
	result := &AdminCollectionListResult{
		Items: []AdminCollectionSummary{}, Page: page, PageSize: pageSize,
		Facets: AdminCollectionFacets{Kinds: []FacetValue{}, Categories: []FacetValue{}, TreeCategories: []FacetValue{}},
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) `+adminCollectionFromJoin+` WHERE `+where, args...).Scan(&result.Total); err != nil {
		return nil, err
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	offset := (page - 1) * pageSize
	rows, err := db.QueryContext(ctx,
		`SELECT `+adminCollectionSelectColumns+` `+adminCollectionFromJoin+` WHERE `+where+` ORDER BY `+orderBy+` LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), pageSize, offset)...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		item, scanErr := scanAdminCollectionSummary(rows)
		if scanErr != nil {
			rows.Close()
			return nil, scanErr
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
	if result.Facets.Kinds, err = queryFacetValues(ctx, db,
		`SELECT c.kind, '', COUNT(*) `+adminCollectionFromJoin+` WHERE `+where+` GROUP BY c.kind ORDER BY COUNT(*) DESC, c.kind ASC`, args...); err != nil {
		return nil, err
	}
	if result.Facets.Categories, err = queryFacetValues(ctx, db,
		`SELECT c.category, '', COUNT(*) `+adminCollectionFromJoin+` WHERE `+where+` GROUP BY c.category ORDER BY COUNT(*) DESC, c.category ASC`, args...); err != nil {
		return nil, err
	}
	if result.Facets.TreeCategories, err = queryFacetValues(ctx, db,
		`SELECT c.tree_category, '', COUNT(*) `+adminCollectionFromJoin+` WHERE `+where+` GROUP BY c.tree_category ORDER BY COUNT(*) DESC, c.tree_category ASC`, args...); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *AdminStore) adminCollectionSummaryByID(ctx context.Context, db *sql.DB, collectionID string) (*AdminCollectionSummary, error) {
	row := db.QueryRowContext(ctx,
		`SELECT `+adminCollectionSelectColumns+` `+adminCollectionFromJoin+` WHERE c.collection_id = ?`, collectionID)
	item, err := scanAdminCollectionSummary(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *AdminStore) collectionMembers(ctx context.Context, db *sql.DB, collectionID string) ([]WorkRef, error) {
	rows, err := db.QueryContext(ctx, `
SELECT w.work_id, w.kind, w.category, w.title, w.item_count, w.item_bytes
FROM v2_collection_works cw
JOIN v2_works w ON w.work_id = cw.work_id
WHERE cw.collection_id = ?
ORDER BY cw.ordinal ASC, w.title ASC, w.work_id ASC`, collectionID)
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
	return out, rows.Err()
}

func (s *AdminStore) GetAdminCollection(ctx context.Context, collectionID string) (*AdminCollectionDetail, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	collectionID = strings.TrimSpace(collectionID)
	if !resourceIDPattern.MatchString(collectionID) {
		return nil, ErrNotFound
	}
	summary, err := s.adminCollectionSummaryByID(ctx, db, collectionID)
	if err != nil {
		return nil, err
	}
	members, err := s.collectionMembers(ctx, db, collectionID)
	if err != nil {
		return nil, err
	}
	detail := &AdminCollectionDetail{
		Collection:  *summary,
		Members:     members,
		MemberCount: len(members),
		Override: AdminCollectionOverride{
			ManualFields: summary.ManualFields,
			UpdatedAt:    summary.UpdatedAt,
			UpdatedBy:    summary.UpdatedBy,
			Revision:     summary.Revision,
			MemberEdited: summary.MemberOverride,
		},
	}
	var baseTitle, baseCategory, baseTree string
	err = db.QueryRowContext(ctx, `SELECT base_title, base_category, base_tree_category FROM v2_admin_collection_overrides WHERE collection_id = ?`, collectionID).Scan(&baseTitle, &baseCategory, &baseTree)
	if errors.Is(err, sql.ErrNoRows) {
		detail.Base = AdminCollectionBase{Title: summary.Title, Category: summary.Category, TreeCategory: summary.TreeCategory}
	} else if err != nil {
		return nil, err
	} else {
		detail.Base = AdminCollectionBase{Title: baseTitle, Category: baseCategory, TreeCategory: baseTree}
	}
	return detail, nil
}

type AdminCollectionUpdate struct {
	Title        *string  `json:"title"`
	Category     *string  `json:"category"`
	TreeCategory *string  `json:"treeCategory"`
	ResetFields  []string `json:"resetFields"`
}

func (s *AdminStore) UpdateAdminCollection(ctx context.Context, collectionID string, input AdminCollectionUpdate, actor string) (*AdminCollectionDetail, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	collectionID = strings.TrimSpace(collectionID)
	if !resourceIDPattern.MatchString(collectionID) {
		return nil, ErrNotFound
	}
	resets := map[string]bool{}
	for _, field := range input.ResetFields {
		switch strings.TrimSpace(field) {
		case "title", "category", "treeCategory":
			resets[strings.TrimSpace(field)] = true
		default:
			return nil, fmt.Errorf("%w: 不支持重置字段 %q", ErrInvalidParam, field)
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	var baseTitle, baseCategory, baseTree string
	var title, category, tree sql.NullString
	var revision int
	err = tx.QueryRowContext(ctx, `
SELECT title, category, tree_category, base_title, base_category, base_tree_category, revision
FROM v2_admin_collection_overrides WHERE collection_id = ?`, collectionID).Scan(
		&title, &category, &tree, &baseTitle, &baseCategory, &baseTree, &revision,
	)
	exists := true
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `SELECT title, category, tree_category FROM v2_collections WHERE collection_id = ?`, collectionID).Scan(&baseTitle, &baseCategory, &baseTree)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		exists = false
	} else if err != nil {
		return nil, err
	}
	set := func(dest *sql.NullString, value *string, field string, max int, allowEmpty bool) error {
		if value == nil {
			return nil
		}
		clean, err := normalizeManualText(*value, field, max, allowEmpty)
		if err != nil {
			return err
		}
		*dest = sql.NullString{String: clean, Valid: true}
		return nil
	}
	if err := set(&title, input.Title, "标题", 200, false); err != nil {
		return nil, err
	}
	if err := set(&category, input.Category, "分类", 64, false); err != nil {
		return nil, err
	}
	if err := set(&tree, input.TreeCategory, "目录分类", 64, true); err != nil {
		return nil, err
	}
	if resets["title"] {
		title = sql.NullString{}
	}
	if resets["category"] {
		category = sql.NullString{}
	}
	if resets["treeCategory"] {
		tree = sql.NullString{}
	}
	hasContent := title.Valid || category.Valid || tree.Valid
	revision++
	if hasContent || exists {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO v2_admin_collection_overrides (
    collection_id, title, category, tree_category, base_title, base_category, base_tree_category,
    updated_at, updated_by, revision
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(collection_id) DO UPDATE SET
    title = excluded.title, category = excluded.category, tree_category = excluded.tree_category,
    updated_at = excluded.updated_at, updated_by = excluded.updated_by, revision = excluded.revision`,
			collectionID, title, category, tree, baseTitle, baseCategory, baseTree, nowRFC3339Nano(), actor, revision); err != nil {
			return nil, err
		}
	}
	if err := applyWorkAndSubjectOverrides(ctx, tx, false); err != nil {
		return nil, err
	}
	if !hasContent && exists {
		if _, err := tx.ExecContext(ctx, `DELETE FROM v2_admin_collection_overrides WHERE collection_id = ?`, collectionID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true
	return s.GetAdminCollection(ctx, collectionID)
}

func collectionReaches(ctx context.Context, tx *sql.Tx, from, target string) (bool, error) {
	visited := map[string]bool{}
	stack := []string{from}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if id == target {
			return true, nil
		}
		if visited[id] {
			continue
		}
		visited[id] = true
		if len(visited) > 2000 {
			return true, fmt.Errorf("%w: 合集层级过深", ErrInvalidParam)
		}
		rows, err := tx.QueryContext(ctx, `SELECT work_id FROM v2_collection_works WHERE collection_id = ?`, id)
		if err != nil {
			return false, err
		}
		for rows.Next() {
			var child string
			if err := rows.Scan(&child); err != nil {
				rows.Close()
				return false, err
			}
			stack = append(stack, child)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return false, err
		}
		if err := rows.Close(); err != nil {
			return false, err
		}
	}
	return false, nil
}

type AdminCollectionMembersUpdate struct {
	WorkIDs []string `json:"workIds"`
}

func (s *AdminStore) SetAdminCollectionMembers(ctx context.Context, collectionID string, workIDs []string, actor string) (*AdminCollectionDetail, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	collectionID = strings.TrimSpace(collectionID)
	if !resourceIDPattern.MatchString(collectionID) {
		return nil, ErrNotFound
	}
	if len(workIDs) > 1000 {
		return nil, fmt.Errorf("%w: 合集成员最多 1000 项", ErrInvalidParam)
	}
	desired := make([]string, 0, len(workIDs))
	seen := make(map[string]bool, len(workIDs))
	for _, raw := range workIDs {
		id := strings.TrimSpace(raw)
		if !resourceIDPattern.MatchString(id) {
			return nil, fmt.Errorf("%w: 合集成员 ID 无效", ErrInvalidParam)
		}
		if id == collectionID {
			return nil, fmt.Errorf("%w: 合集不能包含自身", ErrInvalidParam)
		}
		if seen[id] {
			return nil, fmt.Errorf("%w: 合集成员不能重复", ErrInvalidParam)
		}
		seen[id] = true
		desired = append(desired, id)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	var collectionExists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM v2_collections WHERE collection_id = ?`, collectionID).Scan(&collectionExists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	for _, id := range desired {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM v2_works WHERE work_id = ?`, id).Scan(&exists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("%w: 合集成员不存在或不可见", ErrInvalidParam)
			}
			return nil, err
		}
		var isCollection int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM v2_collections WHERE collection_id = ?`, id).Scan(&isCollection)
		if err == nil {
			reaches, walkErr := collectionReaches(ctx, tx, id, collectionID)
			if walkErr != nil {
				return nil, walkErr
			}
			if reaches {
				return nil, fmt.Errorf("%w: 合集成员关系不能形成循环", ErrInvalidParam)
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	baseOrdinals := map[string]int{}
	rows, err := tx.QueryContext(ctx, `SELECT work_id, ordinal FROM v2_collection_works WHERE collection_id = ? ORDER BY ordinal ASC`, collectionID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var workID string
		var ordinal int
		if err := rows.Scan(&workID, &ordinal); err != nil {
			rows.Close()
			return nil, err
		}
		baseOrdinals[workID] = ordinal
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	type memberRow struct {
		included     int
		ordinal      int
		baseIncluded int
		baseOrdinal  int
	}
	existing := map[string]memberRow{}
	rows, err = tx.QueryContext(ctx, `SELECT work_id, included, ordinal, base_included, base_ordinal FROM v2_admin_collection_members WHERE collection_id = ?`, collectionID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var workID string
		var row memberRow
		if err := rows.Scan(&workID, &row.included, &row.ordinal, &row.baseIncluded, &row.baseOrdinal); err != nil {
			rows.Close()
			return nil, err
		}
		existing[workID] = row
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	desiredIndex := make(map[string]int, len(desired))
	for i, id := range desired {
		desiredIndex[id] = i
	}
	all := map[string]bool{}
	for id := range baseOrdinals {
		all[id] = true
	}
	for id := range existing {
		all[id] = true
	}
	for _, id := range desired {
		all[id] = true
	}
	now := nowRFC3339Nano()
	for id := range all {
		if id == collectionID {
			continue
		}
		row, hasExisting := existing[id]
		baseOrdinal, inBase := baseOrdinals[id]
		baseIncluded := 0
		if hasExisting && row.baseIncluded == 1 {
			baseIncluded = 1
			baseOrdinal = row.baseOrdinal
			if inBase {
				baseOrdinal = baseOrdinals[id]
			}
		} else if inBase {
			baseIncluded = 1
		} else {
			baseOrdinal = 0
		}
		included := 0
		ordinal := row.ordinal
		if idx, ok := desiredIndex[id]; ok {
			included = 1
			ordinal = idx
		} else if !hasExisting {
			ordinal = baseOrdinal
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO v2_admin_collection_members (
    collection_id, work_id, included, ordinal, base_included, base_ordinal, updated_at, updated_by
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(collection_id, work_id) DO UPDATE SET
    included = excluded.included, ordinal = excluded.ordinal,
    base_included = excluded.base_included, base_ordinal = excluded.base_ordinal,
    updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
			collectionID, id, included, ordinal, baseIncluded, baseOrdinal, now, actor); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM v2_collection_works WHERE collection_id = ?`, collectionID); err != nil {
		return nil, err
	}
	for idx, id := range desired {
		if _, err := tx.ExecContext(ctx, `INSERT INTO v2_collection_works (collection_id, work_id, ordinal) VALUES (?, ?, ?)`, collectionID, id, idx); err != nil {
			return nil, err
		}
	}
	if err := recomputeAdminCounts(ctx, tx); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true
	return s.GetAdminCollection(ctx, collectionID)
}

func (s *AdminStore) ResetAdminCollectionMembers(ctx context.Context, collectionID, actor string) (*AdminCollectionDetail, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	collectionID = strings.TrimSpace(collectionID)
	if !resourceIDPattern.MatchString(collectionID) {
		return nil, ErrNotFound
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM v2_collections WHERE collection_id = ?`, collectionID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	type baseMember struct {
		workID  string
		ordinal int
	}
	baseMembers := []baseMember{}
	rows, err := tx.QueryContext(ctx, `
SELECT m.work_id, m.base_ordinal
FROM v2_admin_collection_members m
JOIN v2_works w ON w.work_id = m.work_id
WHERE m.collection_id = ? AND m.base_included = 1 AND m.work_id <> ?
ORDER BY m.base_ordinal ASC, m.work_id ASC`, collectionID, collectionID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var member baseMember
		if err := rows.Scan(&member.workID, &member.ordinal); err != nil {
			rows.Close()
			return nil, err
		}
		baseMembers = append(baseMembers, member)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM v2_collection_works WHERE collection_id = ?`, collectionID); err != nil {
		return nil, err
	}
	for idx, member := range baseMembers {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO v2_collection_works (collection_id, work_id, ordinal) VALUES (?, ?, ?)`, collectionID, member.workID, idx); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM v2_admin_collection_members WHERE collection_id = ?`, collectionID); err != nil {
		return nil, err
	}
	if err := recomputeAdminCounts(ctx, tx); err != nil {
		return nil, err
	}
	_ = actor
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true
	return s.GetAdminCollection(ctx, collectionID)
}

// ---------------------------------------------------------------------------
// Subjects (authors / affiliations)
// ---------------------------------------------------------------------------

type AdminSubjectListParams struct {
	Query       string
	Type        string
	TopLevelTag string
	Edited      string
	Sort        string
	Page        int
	PageSize    int
}

const adminSubjectFromJoin = `FROM v2_subjects s
	LEFT JOIN v2_admin_subject_overrides so ON so.subject_id = s.subject_id`

const adminSubjectSelectColumns = `s.subject_id, s.subject_type, s.display_name, s.author, s.top_level_tag, s.main_tag,
	s.work_count, s.collection_count, s.item_count, s.item_bytes,
	so.display_name IS NOT NULL, so.author IS NOT NULL, so.top_level_tag IS NOT NULL, so.main_tag IS NOT NULL,
	COALESCE(so.created, 0), COALESCE(so.updated_at, ''), COALESCE(so.updated_by, ''), COALESCE(so.revision, 0)`

func scanAdminSubjectSummary(scanner rowScanner) (AdminSubjectSummary, error) {
	var item AdminSubjectSummary
	var fDisplay, fAuthor, fTop, fMain, created int
	if err := scanner.Scan(
		&item.SubjectID, &item.SubjectType, &item.DisplayName, &item.Author, &item.TopLevelTag, &item.MainTag,
		&item.WorkCount, &item.CollectionCount, &item.ItemCount, &item.ItemBytes,
		&fDisplay, &fAuthor, &fTop, &fMain, &created,
		&item.UpdatedAt, &item.UpdatedBy, &item.Revision,
	); err != nil {
		return AdminSubjectSummary{}, err
	}
	item.ManualCreated = created == 1
	fields := []string{}
	if fDisplay != 0 {
		fields = append(fields, "displayName")
	}
	if fAuthor != 0 {
		fields = append(fields, "author")
	}
	if fTop != 0 {
		fields = append(fields, "topLevelTag")
	}
	if fMain != 0 {
		fields = append(fields, "mainTag")
	}
	item.ManualFields = fields
	item.HasOverride = len(fields) > 0 || item.ManualCreated
	return item, nil
}

func (s *AdminStore) adminSubjectWhere(params AdminSubjectListParams) (string, []any) {
	clauses := []string{`1 = 1`}
	args := []any{}
	if q := strings.TrimSpace(params.Query); q != "" {
		clauses = append(clauses, `(LOWER(s.display_name) LIKE ? ESCAPE '\' OR LOWER(s.author) LIKE ? ESCAPE '\')`)
		pattern := "%" + escapeLike(q) + "%"
		args = append(args, pattern, pattern)
	}
	if v := strings.TrimSpace(params.Type); v != "" {
		clauses = append(clauses, `s.subject_type = ?`)
		args = append(args, v)
	}
	if v := strings.TrimSpace(params.TopLevelTag); v != "" {
		clauses = append(clauses, `s.top_level_tag = ?`)
		args = append(args, v)
	}
	edited := `EXISTS (SELECT 1 FROM v2_admin_subject_overrides so WHERE so.subject_id = s.subject_id AND (so.created = 1 OR so.display_name IS NOT NULL OR so.author IS NOT NULL OR so.top_level_tag IS NOT NULL OR so.main_tag IS NOT NULL))`
	switch strings.ToLower(strings.TrimSpace(params.Edited)) {
	case "", "all":
	case "true", "1", "edited":
		clauses = append(clauses, edited)
	case "false", "0", "unedited":
		clauses = append(clauses, `NOT `+edited)
	}
	return strings.Join(clauses, " AND "), args
}

func adminSubjectOrderBy(sortKey string) (string, error) {
	switch strings.TrimSpace(sortKey) {
	case "", "title":
		return `s.display_name ASC, s.subject_id ASC`, nil
	case "-title":
		return `s.display_name DESC, s.subject_id ASC`, nil
	case "work_count":
		return `s.work_count DESC, s.display_name ASC, s.subject_id ASC`, nil
	case "-work_count":
		return `s.work_count ASC, s.display_name ASC, s.subject_id ASC`, nil
	case "id":
		return `s.subject_id ASC`, nil
	case "-id":
		return `s.subject_id DESC`, nil
	case "updated":
		return `COALESCE(so.updated_at, '') DESC, s.display_name ASC, s.subject_id ASC`, nil
	default:
		return "", fmt.Errorf("%w: unsupported sort %q", ErrInvalidParam, sortKey)
	}
}

func (s *AdminStore) ListAdminSubjects(ctx context.Context, params AdminSubjectListParams) (*AdminSubjectListResult, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	page, pageSize, err := normalizePage(params.Page, params.PageSize)
	if err != nil {
		return nil, err
	}
	orderBy, err := adminSubjectOrderBy(params.Sort)
	if err != nil {
		return nil, err
	}
	where, args := s.adminSubjectWhere(params)
	result := &AdminSubjectListResult{Items: []AdminSubjectSummary{}, Page: page, PageSize: pageSize}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) `+adminSubjectFromJoin+` WHERE `+where, args...).Scan(&result.Total); err != nil {
		return nil, err
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	offset := (page - 1) * pageSize
	rows, err := db.QueryContext(ctx,
		`SELECT `+adminSubjectSelectColumns+` `+adminSubjectFromJoin+` WHERE `+where+` ORDER BY `+orderBy+` LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), pageSize, offset)...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		item, scanErr := scanAdminSubjectSummary(rows)
		if scanErr != nil {
			rows.Close()
			return nil, scanErr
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
	return result, nil
}

func (s *AdminStore) adminSubjectSummaryByID(ctx context.Context, db *sql.DB, subjectID string) (*AdminSubjectSummary, error) {
	row := db.QueryRowContext(ctx,
		`SELECT `+adminSubjectSelectColumns+` `+adminSubjectFromJoin+` WHERE s.subject_id = ?`, subjectID)
	item, err := scanAdminSubjectSummary(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *AdminStore) GetAdminSubject(ctx context.Context, subjectID string) (*AdminSubjectDetail, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	subjectID = strings.TrimSpace(subjectID)
	if subjectID == "" {
		return nil, ErrNotFound
	}
	summary, err := s.adminSubjectSummaryByID(ctx, db, subjectID)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT w.work_id, w.kind, w.category, w.title, w.item_count, w.item_bytes
FROM v2_subject_works sw
JOIN v2_works w ON w.work_id = sw.work_id
WHERE sw.subject_id = ? AND w.kind = 'work'
ORDER BY sw.ordinal ASC, w.title ASC, w.work_id ASC`, subjectID)
	if err != nil {
		return nil, err
	}
	works := []WorkRef{}
	for rows.Next() {
		var ref WorkRef
		if err := rows.Scan(&ref.WorkID, &ref.Kind, &ref.Category, &ref.Title, &ref.ItemCount, &ref.ItemBytes); err != nil {
			rows.Close()
			return nil, err
		}
		works = append(works, ref)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	detail := &AdminSubjectDetail{Subject: *summary, Works: works}
	var baseDisplay, baseAuthor, baseTop, baseMain string
	err = db.QueryRowContext(ctx, `
SELECT base_display_name, base_author, base_top_level_tag, base_main_tag
FROM v2_admin_subject_overrides WHERE subject_id = ?`, subjectID).Scan(&baseDisplay, &baseAuthor, &baseTop, &baseMain)
	if errors.Is(err, sql.ErrNoRows) {
		detail.Base = AdminSubjectBase{DisplayName: summary.DisplayName, Author: summary.Author, TopLevelTag: summary.TopLevelTag, MainTag: summary.MainTag}
	} else if err != nil {
		return nil, err
	} else {
		detail.Base = AdminSubjectBase{DisplayName: baseDisplay, Author: baseAuthor, TopLevelTag: baseTop, MainTag: baseMain}
	}
	return detail, nil
}

type AdminSubjectInput struct {
	DisplayName string `json:"displayName"`
	Author      string `json:"author"`
	TopLevelTag string `json:"topLevelTag"`
	MainTag     string `json:"mainTag"`
}

func newAdminSubjectID(ctx context.Context, tx *sql.Tx) (string, error) {
	for attempt := 0; attempt < 16; attempt++ {
		var raw [5]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return "", err
		}
		id := "rc-" + hex.EncodeToString(raw[:])
		var exists int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM v2_subjects WHERE subject_id = ?`, id).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return id, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", errors.New("v2 admin: could not allocate subject id")
}

func (s *AdminStore) CreateAdminSubject(ctx context.Context, input AdminSubjectInput, actor string) (*AdminSubjectDetail, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	displayName, err := normalizeManualText(input.DisplayName, "显示名称", 120, false)
	if err != nil {
		return nil, err
	}
	author, err := normalizeManualText(input.Author, "作者", 120, true)
	if err != nil {
		return nil, err
	}
	topLevel, err := normalizeManualText(input.TopLevelTag, "顶级标签", 64, true)
	if err != nil {
		return nil, err
	}
	mainTag, err := normalizeManualText(input.MainTag, "主标签", 64, true)
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	subjectID, err := newAdminSubjectID(ctx, tx)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO v2_admin_subject_overrides (
    subject_id, display_name, author, top_level_tag, main_tag, created,
    base_display_name, base_author, base_top_level_tag, base_main_tag,
    updated_at, updated_by, revision
) VALUES (?, ?, ?, ?, ?, 1, '', '', '', '', ?, ?, 1)`,
		subjectID, displayName, author, topLevel, mainTag, nowRFC3339Nano(), actor); err != nil {
		return nil, err
	}
	if err := applyWorkAndSubjectOverrides(ctx, tx, false); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true
	return s.GetAdminSubject(ctx, subjectID)
}

type AdminSubjectUpdate struct {
	DisplayName *string  `json:"displayName"`
	Author      *string  `json:"author"`
	TopLevelTag *string  `json:"topLevelTag"`
	MainTag     *string  `json:"mainTag"`
	ResetFields []string `json:"resetFields"`
}

func (s *AdminStore) UpdateAdminSubject(ctx context.Context, subjectID string, input AdminSubjectUpdate, actor string) (*AdminSubjectDetail, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	subjectID = strings.TrimSpace(subjectID)
	if subjectID == "" {
		return nil, ErrNotFound
	}
	resets := map[string]bool{}
	for _, field := range input.ResetFields {
		switch strings.TrimSpace(field) {
		case "displayName", "author", "topLevelTag", "mainTag":
			resets[strings.TrimSpace(field)] = true
		default:
			return nil, fmt.Errorf("%w: 不支持重置字段 %q", ErrInvalidParam, field)
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	var display, author, topLevel, mainTag sql.NullString
	var baseDisplay, baseAuthor, baseTop, baseMain string
	var created, revision int
	err = tx.QueryRowContext(ctx, `
SELECT display_name, author, top_level_tag, main_tag,
       base_display_name, base_author, base_top_level_tag, base_main_tag, created, revision
FROM v2_admin_subject_overrides WHERE subject_id = ?`, subjectID).Scan(
		&display, &author, &topLevel, &mainTag,
		&baseDisplay, &baseAuthor, &baseTop, &baseMain, &created, &revision,
	)
	exists := true
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `SELECT display_name, author, top_level_tag, main_tag FROM v2_subjects WHERE subject_id = ?`, subjectID).Scan(&baseDisplay, &baseAuthor, &baseTop, &baseMain)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		exists = false
	} else if err != nil {
		return nil, err
	}
	set := func(dest *sql.NullString, value *string, field string, max int, allowEmpty bool) error {
		if value == nil {
			return nil
		}
		clean, err := normalizeManualText(*value, field, max, allowEmpty)
		if err != nil {
			return err
		}
		*dest = sql.NullString{String: clean, Valid: true}
		return nil
	}
	if err := set(&display, input.DisplayName, "显示名称", 120, false); err != nil {
		return nil, err
	}
	if err := set(&author, input.Author, "作者", 120, true); err != nil {
		return nil, err
	}
	if err := set(&topLevel, input.TopLevelTag, "顶级标签", 64, true); err != nil {
		return nil, err
	}
	if err := set(&mainTag, input.MainTag, "主标签", 64, true); err != nil {
		return nil, err
	}
	if resets["displayName"] {
		if created == 1 {
			return nil, fmt.Errorf("%w: 手动创建的作者不能重置显示名称", ErrInvalidParam)
		}
		display = sql.NullString{}
	}
	if resets["author"] {
		author = sql.NullString{}
	}
	if resets["topLevelTag"] {
		topLevel = sql.NullString{}
	}
	if resets["mainTag"] {
		mainTag = sql.NullString{}
	}
	hasContent := display.Valid || author.Valid || topLevel.Valid || mainTag.Valid
	revision++
	if created == 1 {
		// A manually created author always keeps an override row so reimports
		// can recreate it.
		if _, err := tx.ExecContext(ctx, `
INSERT INTO v2_admin_subject_overrides (
    subject_id, display_name, author, top_level_tag, main_tag, created,
    base_display_name, base_author, base_top_level_tag, base_main_tag,
    updated_at, updated_by, revision
) VALUES (?, ?, ?, ?, ?, 1, '', '', '', '', ?, ?, ?)
ON CONFLICT(subject_id) DO UPDATE SET
    display_name = excluded.display_name, author = excluded.author,
    top_level_tag = excluded.top_level_tag, main_tag = excluded.main_tag,
    updated_at = excluded.updated_at, updated_by = excluded.updated_by, revision = excluded.revision`,
			subjectID, display, author, topLevel, mainTag, nowRFC3339Nano(), actor, revision); err != nil {
			return nil, err
		}
	} else if hasContent || exists {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO v2_admin_subject_overrides (
    subject_id, display_name, author, top_level_tag, main_tag, created,
    base_display_name, base_author, base_top_level_tag, base_main_tag,
    updated_at, updated_by, revision
) VALUES (?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(subject_id) DO UPDATE SET
    display_name = excluded.display_name, author = excluded.author,
    top_level_tag = excluded.top_level_tag, main_tag = excluded.main_tag,
    updated_at = excluded.updated_at, updated_by = excluded.updated_by, revision = excluded.revision`,
			subjectID, display, author, topLevel, mainTag, baseDisplay, baseAuthor, baseTop, baseMain, nowRFC3339Nano(), actor, revision); err != nil {
			return nil, err
		}
	}
	if err := applyWorkAndSubjectOverrides(ctx, tx, false); err != nil {
		return nil, err
	}
	if created == 0 && !hasContent && exists {
		if _, err := tx.ExecContext(ctx, `DELETE FROM v2_admin_subject_overrides WHERE subject_id = ?`, subjectID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true
	return s.GetAdminSubject(ctx, subjectID)
}

// ListAdminSeries returns every visible series as a compact option list for
// work assignment selects.
func (s *AdminStore) ListAdminSeries(ctx context.Context, query string) ([]AdminSeriesOption, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	clauses := []string{`1 = 1`}
	args := []any{}
	if q := strings.TrimSpace(query); q != "" {
		clauses = append(clauses, `LOWER(se.title) LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLike(q)+"%")
	}
	rows, err := db.QueryContext(ctx, `
SELECT se.series_id, se.title, COALESCE(se.subject_id, ''), se.work_count
FROM v2_series se
WHERE `+strings.Join(clauses, " AND ")+`
ORDER BY se.title ASC, se.series_id ASC LIMIT 500`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminSeriesOption{}
	for rows.Next() {
		var item AdminSeriesOption
		if err := rows.Scan(&item.SeriesID, &item.Title, &item.SubjectID, &item.WorkCount); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// Reapply after import
// ---------------------------------------------------------------------------

// ReapplyAdminOverrides refreshes base snapshots from the freshly imported
// display tables and re-materializes every manual override inside the import
// transaction. Hidden or vanished stable IDs are skipped so visibility rules
// can never be bypassed by an override.
func ReapplyAdminOverrides(ctx context.Context, tx *sql.Tx) error {
	if err := applyWorkAndSubjectOverrides(ctx, tx, true); err != nil {
		return err
	}
	if err := applyCollectionMemberOverrides(ctx, tx, true); err != nil {
		return err
	}
	return recomputeAdminCounts(ctx, tx)
}

func applyCollectionMemberOverrides(ctx context.Context, tx *sql.Tx, refreshBase bool) error {
	type overrideMember struct {
		workID       string
		included     int
		ordinal      int
		baseIncluded int
		baseOrdinal  int
	}
	colRows, err := tx.QueryContext(ctx, `SELECT DISTINCT collection_id FROM v2_admin_collection_members ORDER BY collection_id ASC`)
	if err != nil {
		return err
	}
	collectionIDs := []string{}
	for colRows.Next() {
		var id string
		if err := colRows.Scan(&id); err != nil {
			colRows.Close()
			return err
		}
		collectionIDs = append(collectionIDs, id)
	}
	if err := colRows.Err(); err != nil {
		colRows.Close()
		return err
	}
	if err := colRows.Close(); err != nil {
		return err
	}
	for _, collectionID := range collectionIDs {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM v2_collections WHERE collection_id = ?`, collectionID).Scan(&exists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				// The collection is no longer visible; keep its overrides for a
				// future import but never touch display tables.
				continue
			}
			return err
		}
		baseMap := map[string]int{}
		baseRows, err := tx.QueryContext(ctx, `SELECT work_id, ordinal FROM v2_collection_works WHERE collection_id = ? ORDER BY ordinal ASC`, collectionID)
		if err != nil {
			return err
		}
		for baseRows.Next() {
			var workID string
			var ordinal int
			if err := baseRows.Scan(&workID, &ordinal); err != nil {
				baseRows.Close()
				return err
			}
			baseMap[workID] = ordinal
		}
		if err := baseRows.Err(); err != nil {
			baseRows.Close()
			return err
		}
		if err := baseRows.Close(); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `
SELECT work_id, included, ordinal, base_included, base_ordinal
FROM v2_admin_collection_members WHERE collection_id = ? ORDER BY ordinal ASC, work_id ASC`, collectionID)
		if err != nil {
			return err
		}
		members := []overrideMember{}
		for rows.Next() {
			var m overrideMember
			if err := rows.Scan(&m.workID, &m.included, &m.ordinal, &m.baseIncluded, &m.baseOrdinal); err != nil {
				rows.Close()
				return err
			}
			members = append(members, m)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if refreshBase {
			for i := range members {
				m := &members[i]
				if ordinal, ok := baseMap[m.workID]; ok {
					m.baseIncluded = 1
					m.baseOrdinal = ordinal
				} else {
					// A base member removed by the source import becomes a
					// manual addition (or disappears if it was already removed).
					m.baseIncluded = 0
					m.baseOrdinal = 0
				}
				if m.baseIncluded == 0 && m.included == 0 {
					if _, err := tx.ExecContext(ctx, `DELETE FROM v2_admin_collection_members WHERE collection_id = ? AND work_id = ?`, collectionID, m.workID); err != nil {
						return err
					}
					continue
				}
				if _, err := tx.ExecContext(ctx, `
UPDATE v2_admin_collection_members SET base_included = ?, base_ordinal = ?
WHERE collection_id = ? AND work_id = ?`, m.baseIncluded, m.baseOrdinal, collectionID, m.workID); err != nil {
					return err
				}
			}
		}
		overrideSeen := map[string]bool{}
		desired := []string{}
		// Included override rows first, in their manual order.
		for _, m := range members {
			overrideSeen[m.workID] = true
			if m.included != 1 || m.workID == collectionID {
				continue
			}
			var workExists int
			if err := tx.QueryRowContext(ctx, `SELECT 1 FROM v2_works WHERE work_id = ?`, m.workID).Scan(&workExists); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					continue
				}
				return err
			}
			desired = append(desired, m.workID)
		}
		// Newly imported base members that have no override row are appended
		// in their imported order.
		baseIDs := make([]string, 0, len(baseMap))
		for id := range baseMap {
			baseIDs = append(baseIDs, id)
		}
		sort.Slice(baseIDs, func(i, j int) bool {
			if baseMap[baseIDs[i]] == baseMap[baseIDs[j]] {
				return baseIDs[i] < baseIDs[j]
			}
			return baseMap[baseIDs[i]] < baseMap[baseIDs[j]]
		})
		for _, id := range baseIDs {
			if overrideSeen[id] || id == collectionID {
				continue
			}
			desired = append(desired, id)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM v2_collection_works WHERE collection_id = ?`, collectionID); err != nil {
			return err
		}
		for idx, id := range desired {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO v2_collection_works (collection_id, work_id, ordinal) VALUES (?, ?, ?)`, collectionID, id, idx); err != nil {
				return err
			}
		}
	}
	return nil
}
