package v2

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	ModeDryRun = "dry-run"
	ModeImport = "import"
)

// ErrImportLocalRecords is returned when a full manifest import would replace
// display rows that include local directory-ingest records.
var ErrImportLocalRecords = errors.New("v2import: 检测到本地目录入库条目")

// Summary is the machine-readable reconciliation report for dry-run/import.
type Summary struct {
	Mode           string `json:"mode"`
	DryRun         bool   `json:"dry_run"`
	ManifestPath   string `json:"manifest_path"`
	ManifestSHA256 string `json:"manifest_sha256"`
	ManifestBytes  int64  `json:"manifest_bytes"`
	SchemaVersion  int    `json:"schema_version"`
	RunID          int64  `json:"run_id,omitempty"`
	ImportedAt     string `json:"imported_at,omitempty"`
	DurationMS     int64  `json:"duration_ms"`

	Totals ManifestTotals `json:"manifest_totals"`

	ResourcesTotal              int              `json:"resources_total"`
	Works                       int64            `json:"works"`
	WorksWithItems              int64            `json:"works_with_items"`
	Items                       int64            `json:"items"`
	Mappings                    int64            `json:"mappings"`
	RawNormalActiveResources    int              `json:"raw_normal_active_resources"`
	AssociationExcludedWorks    int              `json:"association_excluded_works"`
	AssociationExcludedByReason map[string]int   `json:"association_excluded_by_reason"`
	EligibilityRounds           []int            `json:"eligibility_rounds"`
	ResourcesByClass            map[string]int64 `json:"resources_by_class"`

	FilesTotal             int64            `json:"files_total"`
	FilesSource            int64            `json:"files_source"`
	FilesGenerated         int64            `json:"files_generated"`
	ExcludedSourceFiles    map[string]int64 `json:"excluded_source_files"`
	ExcludedGeneratedFiles map[string]int64 `json:"excluded_generated_files"`
	MediaTypes             map[string]int64 `json:"media_types"`
	Extensions             map[string]int64 `json:"extensions"`
	InvalidPaths           int64            `json:"invalid_paths"`
	DuplicatePaths         int64            `json:"duplicate_paths"`

	Subjects          int   `json:"subjects"`
	Series            int   `json:"series"`
	Collections       int   `json:"collections"`
	WorksWithoutItems int64 `json:"works_without_items"`

	Warnings []string `json:"warnings,omitempty"`
}

type pathMappingRow struct {
	LegacyRel       string
	LegacyFileID    string
	LegacyVideoID   string
	LegacyDriveID   string
	NewRel          string
	ResourceID      string
	Sensitivity     string
	Status          string
	Origin          string
	Phase           string
	PreviousPath    string
	DisplayEligible int
	Protected       int
}

type itemRow struct {
	ItemID    string
	WorkID    string
	ItemKey   string
	MediaType string
	FileName  string
	Path      string
	SizeBytes int64
	MtimeNS   int64
	Inode     int64
	Dev       int64
	Mode      int64
	UID       int64
	GID       int64
	Phase     string
	Ordinal   int
}

type fileSink interface {
	InsertMapping(context.Context, pathMappingRow) error
	InsertItem(context.Context, itemRow) error
}

type sqlSink struct {
	ctx       context.Context
	tx        *sql.Tx
	insertMap *sql.Stmt
	insertItm *sql.Stmt
}

func (s *sqlSink) InsertMapping(ctx context.Context, row pathMappingRow) error {
	_, err := s.insertMap.ExecContext(ctx,
		row.LegacyRel, row.LegacyFileID, row.LegacyVideoID, row.LegacyDriveID,
		row.NewRel, row.ResourceID, row.Sensitivity, row.Status, row.Origin,
		row.Phase, row.PreviousPath, row.DisplayEligible, row.Protected,
	)
	if err != nil {
		return fmt.Errorf("insert path mapping %q: %w", row.LegacyRel, err)
	}
	return nil
}

func (s *sqlSink) InsertItem(ctx context.Context, row itemRow) error {
	_, err := s.insertItm.ExecContext(ctx,
		row.ItemID, row.WorkID, row.ItemKey, row.MediaType, row.FileName, row.Path,
		row.SizeBytes, row.MtimeNS, row.Inode, row.Dev, row.Mode, row.UID, row.GID, row.Phase, row.Ordinal,
	)
	if err != nil {
		return fmt.Errorf("insert work item %s (%q): %w", row.ItemID, row.Path, err)
	}
	return nil
}

type analysisResult struct {
	Summary        *Summary
	WorkItemCounts map[string]int64
	WorkItemBytes  map[string]int64
	WorkOrdinals   map[string]int
}

// countLocalIngestRecords inspects an existing database without creating or
// modifying it. A missing database or a schema without v2_work_items has no
// local records yet.
func countLocalIngestRecords(ctx context.Context, dbPath string) (int64, error) {
	dbPath = strings.TrimSpace(dbPath)
	if dbPath == "" {
		return 0, nil
	}
	if _, err := os.Stat(dbPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("stat existing database: %w", err)
	}
	u := url.URL{Scheme: "file", Path: dbPath}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "query_only(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return 0, fmt.Errorf("open existing database read-only: %w", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		return 0, fmt.Errorf("ping existing database read-only: %w", err)
	}
	var tableExists int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'v2_work_items'`).Scan(&tableExists); err != nil {
		return 0, fmt.Errorf("inspect existing database schema: %w", err)
	}
	if tableExists == 0 {
		return 0, nil
	}
	var count int64
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM v2_work_items WHERE phase = ?`, ingestPhase).Scan(&count); err != nil {
		return 0, fmt.Errorf("count local ingest records: %w", err)
	}
	return count, nil
}

// DryRun validates and reconciles the manifest without modifying any database.
// When an existing database path is provided, it also reports local
// directory-ingest records that would make a full import refuse to replace the
// dataset.
func DryRun(ctx context.Context, manifestPath, expectSHA256 string, dbPath ...string) (*Summary, error) {
	started := time.Now()
	meta, err := ReadManifestMeta(ctx, manifestPath)
	if err != nil {
		return nil, err
	}
	if err := verifyExpectedSHA(meta.SHA256, expectSHA256); err != nil {
		return nil, err
	}
	elig, err := ComputeEligibility(meta.Resources, meta.Subjects, meta.Series)
	if err != nil {
		return nil, err
	}
	analysis, err := analyzeFiles(ctx, meta, elig, manifestPath, nil)
	if err != nil {
		return nil, err
	}
	analysis.Summary.Mode = ModeDryRun
	analysis.Summary.DryRun = true
	if len(dbPath) == 0 || strings.TrimSpace(dbPath[0]) == "" {
		analysis.Summary.Warnings = append(analysis.Summary.Warnings, "未提供 --db，未检查现有数据库中的本地目录入库条目；正式导入仍会在替换事务内拒绝本地记录")
	} else {
		localItems, err := countLocalIngestRecords(ctx, dbPath[0])
		if err != nil {
			return nil, err
		}
		if localItems > 0 {
			analysis.Summary.Warnings = append(analysis.Summary.Warnings, fmt.Sprintf("检测到 %d 条本地目录入库条目；正式导入将拒绝替换，不会删除或修改本地记录", localItems))
		}
	}
	analysis.Summary.DurationMS = time.Since(started).Milliseconds()
	return analysis.Summary, nil
}

// Import validates the manifest and atomically replaces the V2 display data in
// one SQLite transaction. A failure or a killed process before commit leaves
// the previously committed dataset untouched.
func Import(ctx context.Context, dbPath, manifestPath, expectSHA256 string) (*Summary, error) {
	if strings.TrimSpace(dbPath) == "" {
		return nil, errors.New("v2 import: db path is required")
	}
	started := time.Now()
	meta, err := ReadManifestMeta(ctx, manifestPath)
	if err != nil {
		return nil, err
	}
	if err := verifyExpectedSHA(meta.SHA256, expectSHA256); err != nil {
		return nil, err
	}
	elig, err := ComputeEligibility(meta.Resources, meta.Subjects, meta.Series)
	if err != nil {
		return nil, err
	}

	db, err := OpenDB(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if err := ApplyMigrations(ctx, db); err != nil {
		return nil, err
	}
	schemaVersion, err := CurrentSchemaVersion(ctx, db)
	if err != nil {
		return nil, err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin import transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	// Check the reliable local-ingest marker inside the replacement
	// transaction, before deleting anything. Empty and manifest-only databases
	// have no local rows and continue to import normally.
	var localItems int64
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM v2_work_items WHERE phase = ?`, ingestPhase).Scan(&localItems); err != nil {
		return nil, fmt.Errorf("inspect local ingest records: %w", err)
	}
	if localItems > 0 {
		return nil, fmt.Errorf("%w: 检测到 %d 条本地目录入库条目，已拒绝全量替换且未修改现有数据；请使用媒体库管理→目录入库维护本地记录", ErrImportLocalRecords, localItems)
	}

	for _, table := range []string{
		"v2_comic_pages", "v2_comic_chapters",
		"v2_work_relations", "v2_collection_works", "v2_collections",
		"v2_series_works", "v2_series", "v2_subject_works", "v2_subjects",
		"v2_work_items", "v2_works", "v2_path_mappings",
	} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table); err != nil {
			return nil, fmt.Errorf("clear %s: %w", table, err)
		}
	}

	insertWork, err := tx.PrepareContext(ctx, `
INSERT INTO v2_works (
    work_id, resource_id, kind, category, tree_category, title, sensitivity, status,
    subject_id, series_id, parent_work_id, flags_json, target_rel, item_count, item_bytes
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0)`)
	if err != nil {
		return nil, fmt.Errorf("prepare work insert: %w", err)
	}
	defer insertWork.Close()
	insertMapping, err := tx.PrepareContext(ctx, `
INSERT INTO v2_path_mappings (
    legacy_rel, legacy_file_id, legacy_video_id, legacy_drive_id, new_rel,
    resource_id, sensitivity, status, origin, phase, previous_path, display_eligible, protected
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return nil, fmt.Errorf("prepare mapping insert: %w", err)
	}
	defer insertMapping.Close()
	insertItem, err := tx.PrepareContext(ctx, `
INSERT INTO v2_work_items (
    item_id, work_id, item_key, media_type, file_name, path,
    size_bytes, mtime_ns, inode, dev, mode, uid, gid, phase, ordinal
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return nil, fmt.Errorf("prepare item insert: %w", err)
	}
	defer insertItem.Close()

	byID := make(map[string]Resource, len(meta.Resources))
	for _, r := range meta.Resources {
		byID[strings.TrimSpace(r.ResourceID)] = r
	}
	for _, id := range elig.EligibleResourceIDs() {
		r := byID[id]
		targetRel := r.TargetRel
		if targetRel != "" {
			if err := ValidateRelPath(targetRel); err != nil {
				return nil, fmt.Errorf("resource %s invalid target_rel: %w", id, err)
			}
		}
		title := r.DisplayTitle
		if title == "" {
			title = r.Title
		}
		flagsJSON, err := json.Marshal(r.Flags)
		if err != nil {
			return nil, fmt.Errorf("marshal flags for %s: %w", id, err)
		}
		parentWorkID := ""
		if p := strings.TrimSpace(r.ParentResourceID); p != "" {
			if _, ok := elig.Eligible[p]; ok {
				parentWorkID = p
			}
		}
		if _, err := insertWork.ExecContext(ctx,
			id, id, r.Kind, r.Category, r.TreeCategory, title, r.Sensitivity, r.Status,
			elig.SubjectID[id], elig.SeriesID[id], parentWorkID, string(flagsJSON), targetRel,
		); err != nil {
			return nil, fmt.Errorf("insert work %s: %w", id, err)
		}
	}

	sink := &sqlSink{ctx: ctx, tx: tx, insertMap: insertMapping, insertItm: insertItem}
	analysis, err := analyzeFiles(ctx, meta, elig, manifestPath, sink)
	if err != nil {
		return nil, err
	}

	updateWork, err := tx.PrepareContext(ctx, `UPDATE v2_works SET item_count = ?, item_bytes = ? WHERE work_id = ?`)
	if err != nil {
		return nil, fmt.Errorf("prepare work count update: %w", err)
	}
	defer updateWork.Close()
	for _, id := range elig.EligibleResourceIDs() {
		if _, err := updateWork.ExecContext(ctx, analysis.WorkItemCounts[id], analysis.WorkItemBytes[id], id); err != nil {
			return nil, fmt.Errorf("update work counts %s: %w", id, err)
		}
	}
	if err := importAssociations(ctx, tx, meta, elig, byID, analysis); err != nil {
		return nil, err
	}
	if err := rebuildComicIndex(ctx, tx); err != nil {
		return nil, err
	}
	if err := ReapplyAdminOverrides(ctx, tx); err != nil {
		return nil, fmt.Errorf("reapply admin overrides: %w", err)
	}

	summary := analysis.Summary
	summary.Mode = ModeImport
	summary.DryRun = false
	summary.SchemaVersion = schemaVersion
	now := time.Now().UTC()
	summary.ImportedAt = now.Format(time.RFC3339Nano)
	summaryJSON, err := json.Marshal(summary)
	if err != nil {
		return nil, fmt.Errorf("marshal summary: %w", err)
	}
	finished := time.Now().UTC()
	result, err := tx.ExecContext(ctx, `
INSERT INTO v2_import_runs (
    mode, manifest_sha256, manifest_bytes, status, started_at, finished_at,
    works_count, items_count, mappings_count, summary_json
) VALUES (?, ?, ?, 'completed', ?, ?, ?, ?, ?, ?)`,
		ModeImport, summary.ManifestSHA256, summary.ManifestBytes,
		started.UTC().Format(time.RFC3339Nano), finished.Format(time.RFC3339Nano),
		summary.Works, summary.Items, summary.Mappings, string(summaryJSON),
	)
	if err != nil {
		return nil, fmt.Errorf("insert import run: %w", err)
	}
	runID, err := result.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("read import run id: %w", err)
	}
	summary.RunID = runID
	summaryJSON, err = json.Marshal(summary)
	if err != nil {
		return nil, fmt.Errorf("marshal final summary: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO v2_dataset_state (
    id, active_run_id, manifest_sha256, manifest_bytes, imported_at, schema_version,
    works_count, items_count, mappings_count, summary_json
) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
    active_run_id = excluded.active_run_id,
    manifest_sha256 = excluded.manifest_sha256,
    manifest_bytes = excluded.manifest_bytes,
    imported_at = excluded.imported_at,
    schema_version = excluded.schema_version,
    works_count = excluded.works_count,
    items_count = excluded.items_count,
    mappings_count = excluded.mappings_count,
    summary_json = excluded.summary_json`,
		runID, summary.ManifestSHA256, summary.ManifestBytes, summary.ImportedAt, schemaVersion,
		summary.Works, summary.Items, summary.Mappings, string(summaryJSON),
	); err != nil {
		return nil, fmt.Errorf("upsert dataset state: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit import transaction: %w", err)
	}
	committed = true
	summary.DurationMS = time.Since(started).Milliseconds()
	return summary, nil
}

func verifyExpectedSHA(actual, expected string) error {
	expected = strings.ToLower(strings.TrimSpace(expected))
	if expected == "" {
		return nil
	}
	if actual != expected {
		return fmt.Errorf("manifest sha256 mismatch: got %s want %s", actual, expected)
	}
	return nil
}

func analyzeFiles(ctx context.Context, meta *ManifestMeta, elig *Eligibility, manifestPath string, sink fileSink) (*analysisResult, error) {
	summary := newSummary(meta, elig)
	byID := make(map[string]Resource, len(meta.Resources))
	for _, r := range meta.Resources {
		byID[strings.TrimSpace(r.ResourceID)] = r
	}
	result := &analysisResult{
		Summary:        summary,
		WorkItemCounts: make(map[string]int64, len(elig.Eligible)),
		WorkItemBytes:  make(map[string]int64, len(elig.Eligible)),
		WorkOrdinals:   make(map[string]int, len(elig.Eligible)),
	}
	seenNew := make(map[string]struct{}, 200000)
	seenLegacy := make(map[string]struct{}, 190000)
	seenItem := make(map[string]struct{}, 100000)

	faultAfter, faultMarker := testFaultConfig()
	faultTriggered := false
	var itemsInserted int64

	err := StreamManifestFiles(ctx, manifestPath, func(file File) error {
		summary.FilesTotal++
		if err := ValidateRelPath(file.Path); err != nil {
			summary.InvalidPaths++
			return fmt.Errorf("invalid target path in manifest: %w", err)
		}
		if _, dup := seenNew[file.Path]; dup {
			summary.DuplicatePaths++
			return fmt.Errorf("%w: target path %q", ErrDuplicatePath, file.Path)
		}
		seenNew[file.Path] = struct{}{}

		if file.Origin != "source" {
			summary.FilesGenerated++
			category := generatedCategory(file.ResourceID, byID)
			summary.ExcludedGeneratedFiles[category]++
			return nil
		}

		summary.FilesSource++
		legacyRel, err := LegacyRelFromSourcePath(file.SourcePath)
		if err != nil {
			summary.InvalidPaths++
			return fmt.Errorf("invalid source path in manifest: %w", err)
		}
		if _, dup := seenLegacy[legacyRel]; dup {
			summary.DuplicatePaths++
			return fmt.Errorf("%w: legacy source path %q", ErrDuplicatePath, legacyRel)
		}
		seenLegacy[legacyRel] = struct{}{}

		resource, resourceFound := byID[strings.TrimSpace(file.ResourceID)]
		category, sensitivity, status, displayEligible := classifySourceFile(file, legacyRel, resource, resourceFound, elig)
		if category != "eligible" {
			summary.ExcludedSourceFiles[category]++
		}

		legacyFileID := LegacyFileID(legacyRel)
		legacyVideoID := LegacyVideoID(legacyFileID)
		mapping := pathMappingRow{
			LegacyRel:       legacyRel,
			LegacyFileID:    legacyFileID,
			LegacyVideoID:   legacyVideoID,
			LegacyDriveID:   LegacyNASDriveID,
			NewRel:          file.Path,
			ResourceID:      strings.TrimSpace(file.ResourceID),
			Sensitivity:     sensitivity,
			Status:          status,
			Origin:          file.Origin,
			Phase:           file.Phase,
			PreviousPath:    file.PreviousPath,
			DisplayEligible: boolInt(displayEligible),
			Protected:       1,
		}
		if sink != nil {
			if err := sink.InsertMapping(ctx, mapping); err != nil {
				return err
			}
		}
		summary.Mappings++

		if !displayEligible {
			return nil
		}

		workID, err := WorkID(resource.ResourceID)
		if err != nil {
			return fmt.Errorf("eligible resource has invalid id %q: %w", resource.ResourceID, err)
		}
		itemID, err := ItemID(workID, legacyRel)
		if err != nil {
			return fmt.Errorf("compute item id for %q: %w", file.Path, err)
		}
		if _, dup := seenItem[itemID]; dup {
			summary.DuplicatePaths++
			return fmt.Errorf("%w: item id %s for %q", ErrDuplicatePath, itemID, file.Path)
		}
		seenItem[itemID] = struct{}{}
		mediaType := ClassifyMediaType(file.Path)
		ordinal := result.WorkOrdinals[workID]
		result.WorkOrdinals[workID] = ordinal + 1
		item := itemRow{
			ItemID:    itemID,
			WorkID:    workID,
			ItemKey:   ItemKey(resource.TargetRel, file.Path),
			MediaType: mediaType,
			FileName:  path.Base(file.Path),
			Path:      file.Path,
			SizeBytes: file.Size,
			MtimeNS:   file.MtimeNS,
			Inode:     file.Inode,
			Dev:       file.Dev,
			Mode:      file.Mode,
			UID:       file.UID,
			GID:       file.GID,
			Phase:     file.Phase,
			Ordinal:   ordinal,
		}
		if sink != nil {
			if err := sink.InsertItem(ctx, item); err != nil {
				return err
			}
		}
		itemsInserted++
		summary.Items++
		summary.MediaTypes[mediaType]++
		ext := strings.ToLower(path.Ext(file.Path))
		if ext == "" {
			ext = "(none)"
		}
		summary.Extensions[ext]++
		result.WorkItemCounts[workID]++
		result.WorkItemBytes[workID] += file.Size
		if sink != nil && faultAfter > 0 && itemsInserted >= faultAfter && !faultTriggered {
			faultTriggered = true
			if err := triggerTestFault(faultMarker); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	summary.Works = int64(len(elig.Eligible))
	summary.WorksWithItems = 0
	for _, count := range result.WorkItemCounts {
		if count > 0 {
			summary.WorksWithItems++
		}
	}
	summary.WorksWithoutItems = summary.Works - summary.WorksWithItems
	if meta.Totals.FinalResources > 0 && int64(summary.ResourcesTotal) != meta.Totals.FinalResources {
		return nil, fmt.Errorf("manifest resources count mismatch: decoded %d, totals %d", summary.ResourcesTotal, meta.Totals.FinalResources)
	}
	if meta.Totals.FinalFilesExcludingManifest > 0 && summary.FilesTotal != meta.Totals.FinalFilesExcludingManifest {
		return nil, fmt.Errorf("manifest files count mismatch: decoded %d, totals %d", summary.FilesTotal, meta.Totals.FinalFilesExcludingManifest)
	}
	if summary.FilesSource+summary.FilesGenerated != summary.FilesTotal {
		return nil, fmt.Errorf("file reconciliation mismatch: source %d + generated %d != total %d", summary.FilesSource, summary.FilesGenerated, summary.FilesTotal)
	}
	if summary.Mappings != summary.FilesSource {
		return nil, fmt.Errorf("path mapping mismatch: mappings %d != source files %d", summary.Mappings, summary.FilesSource)
	}
	return result, nil
}

func testFaultConfig() (int64, string) {
	raw := strings.TrimSpace(os.Getenv("V2IMPORT_TEST_FAULT_AFTER_ITEMS"))
	if raw == "" {
		return 0, ""
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return 0, ""
	}
	return n, strings.TrimSpace(os.Getenv("V2IMPORT_TEST_FAULT_MARKER"))
}

func triggerTestFault(marker string) error {
	if marker != "" {
		if err := os.WriteFile(marker, []byte("ready\n"), 0o644); err != nil {
			return fmt.Errorf("write test fault marker: %w", err)
		}
	}
	// The test parent waits for the marker and then kills this dedicated
	// subprocess. The transaction is deliberately left uncommitted.
	time.Sleep(10 * time.Minute)
	return errors.New("test fault sleep ended without being killed")
}

func newSummary(meta *ManifestMeta, elig *Eligibility) *Summary {
	summary := &Summary{
		ManifestSHA256:              meta.SHA256,
		ManifestBytes:               meta.Bytes,
		Totals:                      meta.Totals,
		ResourcesTotal:              len(meta.Resources),
		RawNormalActiveResources:    len(elig.RawNormalActive),
		AssociationExcludedWorks:    len(elig.Removed),
		AssociationExcludedByReason: copyIntMap(elig.RemovedByReason),
		EligibilityRounds:           append([]int(nil), elig.RoundRemoved...),
		ResourcesByClass:            make(map[string]int64),
		ExcludedSourceFiles:         make(map[string]int64),
		ExcludedGeneratedFiles:      make(map[string]int64),
		MediaTypes:                  make(map[string]int64),
		Extensions:                  make(map[string]int64),
	}
	summary.Subjects = countVisibleSubjects(meta.Subjects, elig)
	summary.Series = countVisibleSeries(meta.Series, elig)
	summary.Collections = countVisibleCollections(meta.Resources, elig)
	for _, r := range meta.Resources {
		id := strings.TrimSpace(r.ResourceID)
		class := "other"
		switch {
		case !resourceIDPattern.MatchString(id):
			class = "invalid_id"
		case r.Sensitivity == "normal" && r.Status == "active":
			if _, ok := elig.Eligible[id]; ok {
				class = "eligible"
			} else if _, removed := elig.RawNormalActive[id]; removed {
				class = "association_excluded"
			} else {
				class = "normal_active_flagged_or_bt"
			}
		case r.Sensitivity == "restricted_pending_review" && r.Status == "active":
			class = "restricted_active"
		case r.Sensitivity == "restricted_pending_review" && r.Status == "pending_review":
			class = "restricted_pending_review"
		case r.Status == "pending_review":
			class = "pending_other"
		case r.Sensitivity == "normal":
			class = "normal_non_active"
		case r.Sensitivity == "restricted_pending_review":
			class = "restricted_other"
		}
		summary.ResourcesByClass[class]++
	}
	return summary
}

func classifySourceFile(file File, legacyRel string, resource Resource, resourceFound bool, elig *Eligibility) (category, sensitivity, status string, displayEligible bool) {
	if IsBTRel(legacyRel) || IsBTRel(file.Path) {
		return "source_bt", "bt", "excluded", false
	}
	rid := strings.TrimSpace(file.ResourceID)
	if rid == "" {
		return "source_no_resource", "no_resource", "none", false
	}
	if !resourceFound {
		return "source_unknown_resource", "unknown", "none", false
	}
	sensitivity = resource.Sensitivity
	status = resource.Status
	if _, ok := elig.Eligible[rid]; ok {
		return "eligible", sensitivity, status, true
	}
	if _, removed := elig.RawNormalActive[rid]; removed {
		return "source_association_excluded", sensitivity, status, false
	}
	switch {
	case sensitivity == "restricted_pending_review" && status == "active":
		return "source_restricted_active", sensitivity, status, false
	case sensitivity == "restricted_pending_review" && status == "pending_review":
		return "source_restricted_pending", sensitivity, status, false
	case status == "pending_review":
		return "source_pending_other", sensitivity, status, false
	case sensitivity == "normal" && status != "active":
		return "source_normal_non_active", sensitivity, status, false
	default:
		return "source_other_excluded", sensitivity, status, false
	}
}

func generatedCategory(resourceID string, byID map[string]Resource) string {
	rid := strings.TrimSpace(resourceID)
	if rid == "" {
		return "generated_no_resource"
	}
	r, ok := byID[rid]
	if !ok {
		return "generated_unknown_resource"
	}
	return "generated_" + r.Sensitivity + "_" + r.Status
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func copyIntMap(in map[string]int) map[string]int {
	out := make(map[string]int, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// SortedMapKeys returns sorted keys for deterministic report rendering.
func SortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
