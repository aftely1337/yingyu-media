package v2

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nianzhibai/91/backend/internal/monitor"
)

// Anomaly kinds are a closed allowlist. Every detail payload is built from
// allowlisted metadata only: stable ids, titles, file names, media types and
// counts. Stored filesystem paths never leave the scan evaluator.
const (
	AnomalyEmptyWork             = "empty_work"
	AnomalyMissingMediaFile      = "missing_media_file"
	AnomalyEmptyCollection       = "empty_collection"
	AnomalyOrphanWorkOverride    = "orphan_work_override"
	AnomalyOrphanSubjectOverride = "orphan_subject_override"
	AnomalyOrphanCollectionField = "orphan_collection_override"
	AnomalyOrphanCollectionItem  = "orphan_collection_member"
	AnomalyInvalidCoverItem      = "invalid_cover_item"
	AnomalyInvalidWorkSubject    = "invalid_work_subject"
	AnomalyInvalidWorkSeries     = "invalid_work_series"
	AnomalyWorkWithoutAuthor     = "work_without_author"
	AnomalyCollectionSelfMember  = "collection_self_member"
	AnomalyCollectionCycle       = "collection_cycle"
	AnomalyDanglingCollection    = "dangling_collection_member"
)

const (
	AnomalyStatusOpen     = "open"
	AnomalyStatusResolved = "resolved"
	AnomalyStatusIgnored  = "ignored"
)

type AdminScanRun struct {
	RunID              int64  `json:"runId"`
	Mode               string `json:"mode"`
	Status             string `json:"status"`
	StartedAt          string `json:"startedAt"`
	FinishedAt         string `json:"finishedAt,omitempty"`
	CheckedWorks       int    `json:"checkedWorks"`
	CheckedItems       int    `json:"checkedItems"`
	CheckedCollections int    `json:"checkedCollections"`
	CheckedOverrides   int    `json:"checkedOverrides"`
	FindingsTotal      int    `json:"findingsTotal"`
	FindingsNew        int    `json:"findingsNew"`
	FindingsResolved   int    `json:"findingsResolved"`
	MediaChecked       int    `json:"mediaChecked"`
	ErrorMessage       string `json:"errorMessage,omitempty"`
	Actor              string `json:"actor,omitempty"`
}

type AdminScanListResult struct {
	Items      []AdminScanRun `json:"items"`
	Total      int            `json:"total"`
	Page       int            `json:"page"`
	PageSize   int            `json:"pageSize"`
	TotalPages int            `json:"totalPages"`
}

type AdminAnomaly struct {
	AnomalyID    string         `json:"anomalyId"`
	Kind         string         `json:"kind"`
	EntityType   string         `json:"entityType"`
	EntityID     string         `json:"entityId"`
	WorkID       string         `json:"workId,omitempty"`
	ItemID       string         `json:"itemId,omitempty"`
	CollectionID string         `json:"collectionId,omitempty"`
	Severity     string         `json:"severity"`
	Summary      string         `json:"summary"`
	Detail       map[string]any `json:"detail"`
	Status       string         `json:"status"`
	FirstSeenAt  string         `json:"firstSeenAt"`
	LastSeenAt   string         `json:"lastSeenAt"`
	LastRunID    int64          `json:"lastRunId"`
	ResolvedAt   string         `json:"resolvedAt,omitempty"`
	Resolution   string         `json:"resolution,omitempty"`
	Note         string         `json:"note,omitempty"`
	UpdatedAt    string         `json:"updatedAt"`
	UpdatedBy    string         `json:"updatedBy,omitempty"`
}

type AdminAnomalyFacets struct {
	Kinds    []FacetValue `json:"kinds"`
	Statuses []FacetValue `json:"statuses"`
}

type AdminAnomalyListResult struct {
	Items      []AdminAnomaly     `json:"items"`
	Total      int                `json:"total"`
	Page       int                `json:"page"`
	PageSize   int                `json:"pageSize"`
	TotalPages int                `json:"totalPages"`
	Facets     AdminAnomalyFacets `json:"facets"`
}

type AdminAnomalyRecheckResult struct {
	Anomaly      AdminAnomaly `json:"anomaly"`
	StillPresent bool         `json:"stillPresent"`
	CheckedAt    string       `json:"checkedAt"`
}

type anomalyFinding struct {
	Kind         string
	EntityType   string
	EntityID     string
	WorkID       string
	ItemID       string
	CollectionID string
	Severity     string
	Summary      string
	Detail       map[string]any
}

func (f anomalyFinding) anomalyID() string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		f.Kind, f.EntityType, f.EntityID, f.WorkID, f.ItemID, f.CollectionID,
	}, "\x00")))
	return "an-" + hex.EncodeToString(sum[:16])
}

func manualWorkFieldNames(row *workOverrideRow) []string {
	fields := []string{}
	if row.title.Valid {
		fields = append(fields, "title")
	}
	if row.category.Valid {
		fields = append(fields, "category")
	}
	if row.treeCategory.Valid {
		fields = append(fields, "treeCategory")
	}
	if row.subjectID.Valid {
		fields = append(fields, "subjectId")
	}
	if row.seriesID.Valid {
		fields = append(fields, "seriesId")
	}
	if row.coverItemID.Valid && row.coverItemID.String != "" {
		fields = append(fields, "cover")
	}
	return fields
}

type scanStats struct {
	CheckedWorks       int
	CheckedItems       int
	CheckedCollections int
	CheckedOverrides   int
	MediaChecked       int
	CheckedKinds       map[string]bool
}

func validScanMode(mode string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "full":
		return "full", true
	case "quick":
		return "quick", true
	default:
		return "", false
	}
}

// computeAnomalies evaluates every read-only safety check against the display
// tables and, when a media root is configured, the library files through an
// os.Root handle. It never writes to the database or the filesystem.
func computeAnomalies(ctx context.Context, db *sql.DB, mediaRoot, mode string) ([]anomalyFinding, scanStats, error) {
	stats := scanStats{CheckedKinds: map[string]bool{}}
	for _, kind := range []string{
		AnomalyEmptyWork, AnomalyEmptyCollection, AnomalyOrphanWorkOverride,
		AnomalyOrphanSubjectOverride, AnomalyOrphanCollectionField, AnomalyOrphanCollectionItem,
		AnomalyInvalidCoverItem, AnomalyInvalidWorkSubject, AnomalyInvalidWorkSeries,
		AnomalyWorkWithoutAuthor, AnomalyCollectionSelfMember, AnomalyCollectionCycle,
		AnomalyDanglingCollection,
	} {
		stats.CheckedKinds[kind] = true
	}
	if mediaRoot != "" && mode != "quick" {
		stats.CheckedKinds[AnomalyMissingMediaFile] = true
	}
	findings := []anomalyFinding{}
	add := func(f anomalyFinding) {
		if f.Detail == nil {
			f.Detail = map[string]any{}
		}
		if f.Severity == "" {
			f.Severity = "warning"
		}
		stats.CheckedKinds[f.Kind] = true
		findings = append(findings, f)
	}

	// Works: empty works, missing authors, dangling subject/series links.
	type workRow struct {
		workID    string
		title     string
		category  string
		subjectID string
		seriesID  string
		itemCount int
	}
	works := map[string]workRow{}
	workRows, err := db.QueryContext(ctx, `
SELECT work_id, title, category, subject_id, series_id, item_count
FROM v2_works WHERE kind = 'work' ORDER BY work_id ASC`)
	if err != nil {
		return nil, stats, err
	}
	for workRows.Next() {
		var row workRow
		if err := workRows.Scan(&row.workID, &row.title, &row.category, &row.subjectID, &row.seriesID, &row.itemCount); err != nil {
			workRows.Close()
			return nil, stats, err
		}
		works[row.workID] = row
		stats.CheckedWorks++
	}
	if err := workRows.Err(); err != nil {
		workRows.Close()
		return nil, stats, err
	}
	if err := workRows.Close(); err != nil {
		return nil, stats, err
	}
	subjectIDs := map[string]bool{}
	subRows, err := db.QueryContext(ctx, `SELECT subject_id FROM v2_subjects`)
	if err != nil {
		return nil, stats, err
	}
	for subRows.Next() {
		var id string
		if err := subRows.Scan(&id); err != nil {
			subRows.Close()
			return nil, stats, err
		}
		subjectIDs[id] = true
	}
	if err := subRows.Err(); err != nil {
		subRows.Close()
		return nil, stats, err
	}
	if err := subRows.Close(); err != nil {
		return nil, stats, err
	}
	seriesIDs := map[string]bool{}
	serRows, err := db.QueryContext(ctx, `SELECT series_id FROM v2_series`)
	if err != nil {
		return nil, stats, err
	}
	for serRows.Next() {
		var id string
		if err := serRows.Scan(&id); err != nil {
			serRows.Close()
			return nil, stats, err
		}
		seriesIDs[id] = true
	}
	if err := serRows.Err(); err != nil {
		serRows.Close()
		return nil, stats, err
	}
	if err := serRows.Close(); err != nil {
		return nil, stats, err
	}

	workIDsSorted := make([]string, 0, len(works))
	for id := range works {
		workIDsSorted = append(workIDsSorted, id)
	}
	sort.Strings(workIDsSorted)
	for _, id := range workIDsSorted {
		row := works[id]
		if row.itemCount == 0 {
			add(anomalyFinding{
				Kind: AnomalyEmptyWork, EntityType: "work", EntityID: row.workID, WorkID: row.workID,
				Summary: "作品没有可展示的媒体条目",
				Detail:  map[string]any{"title": row.title, "category": row.category},
			})
		}
		if row.subjectID == "" {
			add(anomalyFinding{
				Kind: AnomalyWorkWithoutAuthor, EntityType: "work", EntityID: row.workID, WorkID: row.workID,
				Severity: "info", Summary: "作品未关联作者",
				Detail: map[string]any{"title": row.title, "category": row.category},
			})
		} else if !subjectIDs[row.subjectID] {
			add(anomalyFinding{
				Kind: AnomalyInvalidWorkSubject, EntityType: "work", EntityID: row.workID, WorkID: row.workID,
				Summary: "作品关联的作者不存在或不可见",
				Detail:  map[string]any{"title": row.title, "subjectId": row.subjectID},
			})
		}
		if row.seriesID != "" && !seriesIDs[row.seriesID] {
			add(anomalyFinding{
				Kind: AnomalyInvalidWorkSeries, EntityType: "work", EntityID: row.workID, WorkID: row.workID,
				Summary: "作品关联的系列不存在或不可见",
				Detail:  map[string]any{"title": row.title, "seriesId": row.seriesID},
			})
		}
	}

	// Collections: empty collections.
	collectionIDs := map[string]bool{}
	type collectionRow struct {
		title       string
		kind        string
		memberCount int
		directCount int
	}
	collections := map[string]collectionRow{}
	colRows, err := db.QueryContext(ctx, `
SELECT collection_id, title, kind, member_count, direct_item_count
FROM v2_collections ORDER BY collection_id ASC`)
	if err != nil {
		return nil, stats, err
	}
	for colRows.Next() {
		var id string
		var row collectionRow
		if err := colRows.Scan(&id, &row.title, &row.kind, &row.memberCount, &row.directCount); err != nil {
			colRows.Close()
			return nil, stats, err
		}
		collectionIDs[id] = true
		collections[id] = row
		stats.CheckedCollections++
	}
	if err := colRows.Err(); err != nil {
		colRows.Close()
		return nil, stats, err
	}
	if err := colRows.Close(); err != nil {
		return nil, stats, err
	}
	colIDsSorted := make([]string, 0, len(collections))
	for id := range collections {
		colIDsSorted = append(colIDsSorted, id)
	}
	sort.Strings(colIDsSorted)
	for _, id := range colIDsSorted {
		row := collections[id]
		if row.memberCount == 0 && row.directCount == 0 {
			add(anomalyFinding{
				Kind: AnomalyEmptyCollection, EntityType: "collection", EntityID: id, CollectionID: id,
				Summary: "合集没有任何成员或直属条目",
				Detail:  map[string]any{"title": row.title, "kind": row.kind},
			})
		}
	}

	// Override tables: orphans and invalid cover selections.
	type workOverrideAnomalyRow struct {
		row    workOverrideRow
		fields []string
	}
	woRows, err := db.QueryContext(ctx, `
SELECT work_id, title, category, tree_category, subject_id, series_id, cover_item_id
FROM v2_admin_work_overrides ORDER BY work_id ASC`)
	if err != nil {
		return nil, stats, err
	}
	workOverrides := []workOverrideAnomalyRow{}
	for woRows.Next() {
		var row workOverrideRow
		if err := woRows.Scan(&row.workID, &row.title, &row.category, &row.treeCategory, &row.subjectID, &row.seriesID, &row.coverItemID); err != nil {
			woRows.Close()
			return nil, stats, err
		}
		workOverrides = append(workOverrides, workOverrideAnomalyRow{row: row, fields: manualWorkFieldNames(&row)})
		stats.CheckedOverrides++
	}
	if err := woRows.Err(); err != nil {
		woRows.Close()
		return nil, stats, err
	}
	if err := woRows.Close(); err != nil {
		return nil, stats, err
	}
	for _, item := range workOverrides {
		row := item.row
		_, visible := works[row.workID]
		if !visible {
			add(anomalyFinding{
				Kind: AnomalyOrphanWorkOverride, EntityType: "work", EntityID: row.workID, WorkID: row.workID,
				Summary: "作品的人工修改指向已不可见的稳定 ID",
				Detail:  map[string]any{"fields": item.fields},
			})
			continue
		}
		if row.coverItemID.Valid && row.coverItemID.String != "" {
			var coverExists int
			err := db.QueryRowContext(ctx, `
SELECT 1 FROM v2_work_items WHERE work_id = ? AND item_id = ? AND media_type = 'image'`,
				row.workID, row.coverItemID.String).Scan(&coverExists)
			if errors.Is(err, sql.ErrNoRows) {
				add(anomalyFinding{
					Kind: AnomalyInvalidCoverItem, EntityType: "work", EntityID: row.workID, WorkID: row.workID,
					ItemID: row.coverItemID.String, Summary: "人工指定的封面条目已不存在或不是图片",
					Detail: map[string]any{"coverItemId": row.coverItemID.String, "title": works[row.workID].title},
				})
			} else if err != nil {
				return nil, stats, err
			}
		}
	}

	subOverrideRows, err := db.QueryContext(ctx, `
SELECT subject_id, display_name, author, top_level_tag, main_tag, created
FROM v2_admin_subject_overrides ORDER BY subject_id ASC`)
	if err != nil {
		return nil, stats, err
	}
	type subjectOverrideAnomaly struct {
		subjectID string
		created   int
		fields    []string
	}
	subjectOverrides := []subjectOverrideAnomaly{}
	for subOverrideRows.Next() {
		var item subjectOverrideAnomaly
		var display, author, topLevel, mainTag sql.NullString
		if err := subOverrideRows.Scan(&item.subjectID, &display, &author, &topLevel, &mainTag, &item.created); err != nil {
			subOverrideRows.Close()
			return nil, stats, err
		}
		if display.Valid {
			item.fields = append(item.fields, "displayName")
		}
		if author.Valid {
			item.fields = append(item.fields, "author")
		}
		if topLevel.Valid {
			item.fields = append(item.fields, "topLevelTag")
		}
		if mainTag.Valid {
			item.fields = append(item.fields, "mainTag")
		}
		subjectOverrides = append(subjectOverrides, item)
		stats.CheckedOverrides++
	}
	if err := subOverrideRows.Err(); err != nil {
		subOverrideRows.Close()
		return nil, stats, err
	}
	if err := subOverrideRows.Close(); err != nil {
		return nil, stats, err
	}
	for _, item := range subjectOverrides {
		if !subjectIDs[item.subjectID] {
			add(anomalyFinding{
				Kind: AnomalyOrphanSubjectOverride, EntityType: "subject", EntityID: item.subjectID,
				Summary: "作者的人工修改指向已不可见的稳定 ID",
				Detail:  map[string]any{"fields": item.fields, "manualCreated": item.created == 1},
			})
		}
	}

	colOverrideRows, err := db.QueryContext(ctx, `SELECT collection_id, title, category, tree_category FROM v2_admin_collection_overrides ORDER BY collection_id ASC`)
	if err != nil {
		return nil, stats, err
	}
	type collectionOverrideAnomaly struct {
		collectionID string
		fields       []string
	}
	collectionOverrides := []collectionOverrideAnomaly{}
	for colOverrideRows.Next() {
		var item collectionOverrideAnomaly
		var title, category, tree sql.NullString
		if err := colOverrideRows.Scan(&item.collectionID, &title, &category, &tree); err != nil {
			colOverrideRows.Close()
			return nil, stats, err
		}
		if title.Valid {
			item.fields = append(item.fields, "title")
		}
		if category.Valid {
			item.fields = append(item.fields, "category")
		}
		if tree.Valid {
			item.fields = append(item.fields, "treeCategory")
		}
		collectionOverrides = append(collectionOverrides, item)
		stats.CheckedOverrides++
	}
	if err := colOverrideRows.Err(); err != nil {
		colOverrideRows.Close()
		return nil, stats, err
	}
	if err := colOverrideRows.Close(); err != nil {
		return nil, stats, err
	}
	for _, item := range collectionOverrides {
		if !collectionIDs[item.collectionID] {
			add(anomalyFinding{
				Kind: AnomalyOrphanCollectionField, EntityType: "collection", EntityID: item.collectionID, CollectionID: item.collectionID,
				Summary: "合集字段的人工修改指向已不可见的稳定 ID",
				Detail:  map[string]any{"fields": item.fields},
			})
		}
	}

	memberRows, err := db.QueryContext(ctx, `
SELECT collection_id, work_id, included FROM v2_admin_collection_members
ORDER BY collection_id ASC, ordinal ASC, work_id ASC`)
	if err != nil {
		return nil, stats, err
	}
	type memberOverrideAnomaly struct {
		collectionID string
		workID       string
		included     int
	}
	memberOverrides := []memberOverrideAnomaly{}
	for memberRows.Next() {
		var item memberOverrideAnomaly
		if err := memberRows.Scan(&item.collectionID, &item.workID, &item.included); err != nil {
			memberRows.Close()
			return nil, stats, err
		}
		memberOverrides = append(memberOverrides, item)
		stats.CheckedOverrides++
	}
	if err := memberRows.Err(); err != nil {
		memberRows.Close()
		return nil, stats, err
	}
	if err := memberRows.Close(); err != nil {
		return nil, stats, err
	}
	for _, item := range memberOverrides {
		reason := ""
		if !collectionIDs[item.collectionID] {
			reason = "collection_missing"
		} else if _, ok := works[item.workID]; !ok {
			if !collectionIDs[item.workID] {
				reason = "work_missing"
			}
		}
		if reason != "" {
			add(anomalyFinding{
				Kind: AnomalyOrphanCollectionItem, EntityType: "collection_member",
				EntityID: item.collectionID + ":" + item.workID,
				WorkID:   item.workID, CollectionID: item.collectionID,
				Summary: "合集成员的人工调整指向已不可见的稳定 ID",
				Detail: map[string]any{
					"collectionId": item.collectionID, "workId": item.workID,
					"included": item.included == 1, "reason": reason,
				},
			})
		}
	}

	// Collection membership integrity: self membership, dangling rows, cycles.
	memberEdges := map[string][]string{}
	edgeRows, err := db.QueryContext(ctx, `SELECT collection_id, work_id FROM v2_collection_works ORDER BY collection_id ASC, ordinal ASC, work_id ASC`)
	if err != nil {
		return nil, stats, err
	}
	type edge struct{ collectionID, workID string }
	edges := []edge{}
	for edgeRows.Next() {
		var e edge
		if err := edgeRows.Scan(&e.collectionID, &e.workID); err != nil {
			edgeRows.Close()
			return nil, stats, err
		}
		edges = append(edges, e)
	}
	if err := edgeRows.Err(); err != nil {
		edgeRows.Close()
		return nil, stats, err
	}
	if err := edgeRows.Close(); err != nil {
		return nil, stats, err
	}
	for _, e := range edges {
		if e.collectionID == e.workID {
			add(anomalyFinding{
				Kind: AnomalyCollectionSelfMember, EntityType: "collection", EntityID: e.collectionID, CollectionID: e.collectionID,
				Summary: "合集把自己列为成员",
				Detail:  map[string]any{"collectionId": e.collectionID, "workId": e.workID},
			})
		}
		_, colOK := collectionIDs[e.collectionID]
		_, workOK := works[e.workID]
		_, memberColOK := collectionIDs[e.workID]
		if !colOK || (!workOK && !memberColOK) {
			add(anomalyFinding{
				Kind: AnomalyDanglingCollection, EntityType: "collection_member",
				EntityID: e.collectionID + ":" + e.workID,
				WorkID:   e.workID, CollectionID: e.collectionID,
				Summary: "合集成员指向不存在的记录",
				Detail:  map[string]any{"collectionId": e.collectionID, "workId": e.workID},
			})
		}
		if memberColOK && e.workID != e.collectionID {
			memberEdges[e.collectionID] = append(memberEdges[e.collectionID], e.workID)
		}
	}
	// A collection is in a cycle when it can reach itself through collection
	// members. Deterministic over sorted collection ids.
	for _, id := range colIDsSorted {
		if collectionGraphReaches(memberEdges, id, id) {
			add(anomalyFinding{
				Kind: AnomalyCollectionCycle, EntityType: "collection", EntityID: id, CollectionID: id,
				Summary: "合集成员关系存在循环",
				Detail:  map[string]any{"collectionId": id, "title": collections[id].title},
			})
		}
	}

	// Media file existence: read-only stat through os.Root. Quick mode skips
	// filesystem checks entirely; full mode without a media root skips them too
	// because there is nothing safe to stat.
	runMedia := mediaRoot != "" && mode != "quick"
	if runMedia {
		root, err := os.OpenRoot(mediaRoot)
		if err != nil {
			return nil, stats, fmt.Errorf("open media root: %w", err)
		}
		defer root.Close()
		itemRows, err := db.QueryContext(ctx, `
SELECT wi.item_id, wi.work_id, wi.path, wi.file_name, wi.media_type, wi.ordinal
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
ORDER BY wi.work_id ASC, wi.ordinal ASC, wi.item_id ASC`)
		if err != nil {
			return nil, stats, err
		}
		type itemRow struct {
			itemID    string
			workID    string
			path      string
			fileName  string
			mediaType string
			ordinal   int
		}
		items := []itemRow{}
		for itemRows.Next() {
			var row itemRow
			if err := itemRows.Scan(&row.itemID, &row.workID, &row.path, &row.fileName, &row.mediaType, &row.ordinal); err != nil {
				itemRows.Close()
				return nil, stats, err
			}
			items = append(items, row)
			stats.CheckedItems++
		}
		if err := itemRows.Err(); err != nil {
			itemRows.Close()
			return nil, stats, err
		}
		if err := itemRows.Close(); err != nil {
			return nil, stats, err
		}
		for _, item := range items {
			stats.MediaChecked++
			reason := ""
			if err := ValidateRelPath(item.path); err != nil {
				reason = "invalid_path"
			} else if info, statErr := root.Stat(filepath.FromSlash(item.path)); statErr != nil {
				reason = "missing"
			} else if !info.Mode().IsRegular() {
				reason = "not_regular"
			}
			if reason != "" {
				add(anomalyFinding{
					Kind: AnomalyMissingMediaFile, EntityType: "item", EntityID: item.itemID,
					WorkID: item.workID, ItemID: item.itemID,
					Summary: "媒体条目在本地媒体库中不存在或不可读",
					Detail: map[string]any{
						"fileName": item.fileName, "mediaType": item.mediaType,
						"order": item.ordinal, "reason": reason,
					},
				})
			}
		}
	}

	sort.SliceStable(findings, func(i, j int) bool {
		if findings[i].Kind != findings[j].Kind {
			return findings[i].Kind < findings[j].Kind
		}
		if findings[i].EntityType != findings[j].EntityType {
			return findings[i].EntityType < findings[j].EntityType
		}
		return findings[i].EntityID < findings[j].EntityID
	})
	return findings, stats, nil
}

func collectionGraphReaches(edges map[string][]string, from, target string) bool {
	visited := map[string]bool{}
	var walk func(string) bool
	walk = func(id string) bool {
		for _, child := range edges[id] {
			if child == target {
				return true
			}
			if visited[child] {
				continue
			}
			visited[child] = true
			if walk(child) {
				return true
			}
		}
		return false
	}
	visited[from] = true
	return walk(from)
}

func sanitizeScanError(err error) string {
	if err == nil {
		return ""
	}
	// Never echo raw filesystem paths or SQL internals into the admin API.
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "扫描超时或被取消"
	}
	return "扫描未能完成，请稍后重试"
}

func (s *AdminStore) StartAdminScan(ctx context.Context, mode, actor string) (*AdminScanRun, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	mode, ok := validScanMode(mode)
	if !ok {
		return nil, fmt.Errorf("%w: 不支持的扫描模式 %q", ErrInvalidParam, mode)
	}
	s.scanMu.Lock()
	var running int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM v2_admin_scan_runs WHERE status = 'running'`).Scan(&running); err != nil {
		s.scanMu.Unlock()
		return nil, err
	}
	if running > 0 {
		s.scanMu.Unlock()
		return nil, fmt.Errorf("%w: 已有扫描正在运行，请等待完成", ErrAdminConflict)
	}
	// Serialize the whole background scan with directory ingest so a scan
	// cannot write findings from before an ingest transaction.
	if !s.ingestMu.TryLock() {
		s.scanMu.Unlock()
		return nil, fmt.Errorf("%w: 正在执行目录入库，请稍后重试", ErrAdminConflict)
	}
	scanLockHeld := true
	defer func() {
		if scanLockHeld {
			s.ingestMu.Unlock()
		}
	}()
	started := nowRFC3339Nano()
	result, err := db.ExecContext(ctx, `
INSERT INTO v2_admin_scan_runs (mode, status, started_at, actor) VALUES (?, 'running', ?, ?)`,
		mode, started, actor)
	if err != nil {
		s.scanMu.Unlock()
		return nil, err
	}
	runID, err := result.LastInsertId()
	if err != nil {
		s.scanMu.Unlock()
		return nil, err
	}
	s.scanWG.Add(1)
	scanLockHeld = false
	s.scanMu.Unlock()

	go func() {
		defer s.scanWG.Done()
		defer s.ingestMu.Unlock()
		s.runAdminScan(runID, mode)
	}()
	return s.GetAdminScan(ctx, runID)
}

func (s *AdminStore) runAdminScan(runID int64, mode string) {
	finish := monitor.Start(monitor.Scan)
	scanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	roDB, err := openReadOnlyHandle(s.dbPath)
	if err != nil {
		s.finishScanRun(runID, nil, scanStats{CheckedKinds: map[string]bool{}}, err)
		finish(false)
		return
	}
	defer roDB.Close()
	findings, stats, err := computeAnomalies(scanCtx, roDB, s.mediaRoot, mode)
	if err != nil {
		s.finishScanRun(runID, nil, stats, err)
		finish(false)
		return
	}
	finish(s.finishScanRun(runID, findings, stats, nil))
}

func (s *AdminStore) finishScanRun(runID int64, findings []anomalyFinding, stats scanStats, scanErr error) (success bool) {
	db := s.db
	if db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	now := nowRFC3339Nano()
	if scanErr != nil {
		_, _ = db.ExecContext(ctx, `
UPDATE v2_admin_scan_runs SET status = 'failed', finished_at = ?, error_message = ?,
    checked_works = ?, checked_items = ?, checked_collections = ?, checked_overrides = ?, media_checked = ?
WHERE run_id = ?`,
			now, sanitizeScanError(scanErr), stats.CheckedWorks, stats.CheckedItems, stats.CheckedCollections,
			stats.CheckedOverrides, stats.MediaChecked, runID)
		return
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	type existingRow struct {
		status      string
		firstSeenAt string
		kind        string
	}
	existing := map[string]existingRow{}
	rows, err := tx.QueryContext(ctx, `SELECT anomaly_id, status, first_seen_at, kind FROM v2_admin_anomalies`)
	if err != nil {
		return
	}
	for rows.Next() {
		var id string
		var row existingRow
		if err := rows.Scan(&id, &row.status, &row.firstSeenAt, &row.kind); err != nil {
			rows.Close()
			return
		}
		existing[id] = row
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return
	}
	if err := rows.Close(); err != nil {
		return
	}
	foundIDs := map[string]bool{}
	newCount := 0
	for _, f := range findings {
		id := f.anomalyID()
		foundIDs[id] = true
		detailJSON, err := json.Marshal(f.Detail)
		if err != nil {
			return
		}
		if row, ok := existing[id]; ok {
			if row.status == AnomalyStatusResolved {
				if _, err := tx.ExecContext(ctx, `
UPDATE v2_admin_anomalies
SET summary = ?, detail_json = ?, severity = ?, last_seen_at = ?, last_run_id = ?,
    status = 'open', resolved_at = '', resolution = '', updated_at = ?, updated_by = ''
WHERE anomaly_id = ?`,
					f.Summary, string(detailJSON), f.Severity, now, runID, now, id); err != nil {
					return
				}
			} else {
				if _, err := tx.ExecContext(ctx, `
UPDATE v2_admin_anomalies
SET summary = ?, detail_json = ?, severity = ?, last_seen_at = ?, last_run_id = ?, updated_at = ?
WHERE anomaly_id = ?`,
					f.Summary, string(detailJSON), f.Severity, now, runID, now, id); err != nil {
					return
				}
			}
			continue
		}
		newCount++
		if _, err := tx.ExecContext(ctx, `
INSERT INTO v2_admin_anomalies (
    anomaly_id, kind, entity_type, entity_id, work_id, item_id, collection_id,
    severity, summary, detail_json, status, first_seen_at, last_seen_at, last_run_id, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'open', ?, ?, ?, ?)`,
			id, f.Kind, f.EntityType, f.EntityID, f.WorkID, f.ItemID, f.CollectionID,
			f.Severity, f.Summary, string(detailJSON), now, now, runID, now); err != nil {
			return
		}
	}
	resolvedCount := 0
	for id, row := range existing {
		if foundIDs[id] || row.status != AnomalyStatusOpen || !stats.CheckedKinds[row.kind] {
			continue
		}
		resolvedCount++
		if _, err := tx.ExecContext(ctx, `
UPDATE v2_admin_anomalies
SET status = 'resolved', resolved_at = ?, resolution = 'scan', updated_at = ?
WHERE anomaly_id = ? AND status = 'open'`, now, now, id); err != nil {
			return
		}
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE v2_admin_scan_runs SET status = 'completed', finished_at = ?,
    checked_works = ?, checked_items = ?, checked_collections = ?, checked_overrides = ?,
    findings_total = ?, findings_new = ?, findings_resolved = ?, media_checked = ?
WHERE run_id = ?`,
		now, stats.CheckedWorks, stats.CheckedItems, stats.CheckedCollections, stats.CheckedOverrides,
		len(findings), newCount, resolvedCount, stats.MediaChecked, runID); err != nil {
		return
	}
	if err := tx.Commit(); err != nil {
		return
	}
	committed = true
	return true
}

func scanRunColumns() string {
	return `run_id, mode, status, started_at, finished_at, checked_works, checked_items, checked_collections,
	checked_overrides, findings_total, findings_new, findings_resolved, media_checked, error_message, actor`
}

func scanAdminScanRun(scanner rowScanner) (AdminScanRun, error) {
	var run AdminScanRun
	err := scanner.Scan(&run.RunID, &run.Mode, &run.Status, &run.StartedAt, &run.FinishedAt,
		&run.CheckedWorks, &run.CheckedItems, &run.CheckedCollections, &run.CheckedOverrides,
		&run.FindingsTotal, &run.FindingsNew, &run.FindingsResolved, &run.MediaChecked,
		&run.ErrorMessage, &run.Actor)
	return run, err
}

func (s *AdminStore) GetAdminScan(ctx context.Context, runID int64) (*AdminScanRun, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	if runID <= 0 {
		return nil, ErrNotFound
	}
	run, err := scanAdminScanRun(db.QueryRowContext(ctx, `SELECT `+scanRunColumns()+` FROM v2_admin_scan_runs WHERE run_id = ?`, runID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}

func (s *AdminStore) latestScan(ctx context.Context, db *sql.DB, status string) (*AdminScanRun, error) {
	query := `SELECT ` + scanRunColumns() + ` FROM v2_admin_scan_runs`
	args := []any{}
	if status != "" {
		query += ` WHERE status = ?`
		args = append(args, status)
	}
	query += ` ORDER BY run_id DESC LIMIT 1`
	run, err := scanAdminScanRun(db.QueryRowContext(ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}

func (s *AdminStore) LatestAdminScan(ctx context.Context) (*AdminScanRun, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	return s.latestScan(ctx, db, "")
}

func (s *AdminStore) ListAdminScans(ctx context.Context, page, pageSize int) (*AdminScanListResult, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	page, pageSize, err = normalizePage(page, pageSize)
	if err != nil {
		return nil, err
	}
	result := &AdminScanListResult{Items: []AdminScanRun{}, Page: page, PageSize: pageSize}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM v2_admin_scan_runs`).Scan(&result.Total); err != nil {
		return nil, err
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	rows, err := db.QueryContext(ctx, `SELECT `+scanRunColumns()+` FROM v2_admin_scan_runs ORDER BY run_id DESC LIMIT ? OFFSET ?`, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		run, err := scanAdminScanRun(rows)
		if err != nil {
			return nil, err
		}
		result.Items = append(result.Items, run)
	}
	return result, rows.Err()
}

// ---------------------------------------------------------------------------
// Anomaly queries and non-destructive handling
// ---------------------------------------------------------------------------

type AdminAnomalyListParams struct {
	Status       string
	Kind         string
	WorkID       string
	CollectionID string
	Query        string
	Sort         string
	Page         int
	PageSize     int
}

func (s *AdminStore) adminAnomalyWhere(params AdminAnomalyListParams, includeStatus, includeKind bool) (string, []any) {
	clauses := []string{`1 = 1`}
	args := []any{}
	if includeStatus {
		if v := strings.TrimSpace(params.Status); v != "" && v != "all" {
			clauses = append(clauses, `status = ?`)
			args = append(args, v)
		}
	}
	if includeKind {
		if v := strings.TrimSpace(params.Kind); v != "" {
			clauses = append(clauses, `kind = ?`)
			args = append(args, v)
		}
	}
	if v := strings.TrimSpace(params.WorkID); v != "" {
		clauses = append(clauses, `work_id = ?`)
		args = append(args, v)
	}
	if v := strings.TrimSpace(params.CollectionID); v != "" {
		clauses = append(clauses, `collection_id = ?`)
		args = append(args, v)
	}
	if q := strings.TrimSpace(params.Query); q != "" {
		pattern := "%" + escapeLike(q) + "%"
		clauses = append(clauses, `(LOWER(summary) LIKE ? ESCAPE '\' OR LOWER(entity_id) LIKE ? ESCAPE '\' OR LOWER(kind) LIKE ? ESCAPE '\' OR LOWER(note) LIKE ? ESCAPE '\')`)
		args = append(args, pattern, pattern, pattern, pattern)
	}
	return strings.Join(clauses, " AND "), args
}

func adminAnomalyOrderBy(sortKey string) (string, error) {
	switch strings.TrimSpace(sortKey) {
	case "", "recent":
		return `last_seen_at DESC, anomaly_id ASC`, nil
	case "oldest":
		return `last_seen_at ASC, anomaly_id ASC`, nil
	case "kind":
		return `kind ASC, last_seen_at DESC, anomaly_id ASC`, nil
	case "-kind":
		return `kind DESC, last_seen_at DESC, anomaly_id ASC`, nil
	case "severity":
		return `CASE severity WHEN 'error' THEN 0 WHEN 'warning' THEN 1 ELSE 2 END ASC, last_seen_at DESC, anomaly_id ASC`, nil
	case "status":
		return `status ASC, last_seen_at DESC, anomaly_id ASC`, nil
	default:
		return "", fmt.Errorf("%w: unsupported sort %q", ErrInvalidParam, sortKey)
	}
}

const anomalySelectColumns = `anomaly_id, kind, entity_type, entity_id, work_id, item_id, collection_id,
	severity, summary, detail_json, status, first_seen_at, last_seen_at, last_run_id,
	resolved_at, resolution, note, updated_at, updated_by`

func scanAdminAnomaly(scanner rowScanner) (AdminAnomaly, error) {
	var item AdminAnomaly
	var detailJSON string
	if err := scanner.Scan(
		&item.AnomalyID, &item.Kind, &item.EntityType, &item.EntityID, &item.WorkID, &item.ItemID, &item.CollectionID,
		&item.Severity, &item.Summary, &detailJSON, &item.Status, &item.FirstSeenAt, &item.LastSeenAt, &item.LastRunID,
		&item.ResolvedAt, &item.Resolution, &item.Note, &item.UpdatedAt, &item.UpdatedBy,
	); err != nil {
		return AdminAnomaly{}, err
	}
	item.Detail = map[string]any{}
	if strings.TrimSpace(detailJSON) != "" {
		_ = json.Unmarshal([]byte(detailJSON), &item.Detail)
	}
	return item, nil
}

func (s *AdminStore) ListAdminAnomalies(ctx context.Context, params AdminAnomalyListParams) (*AdminAnomalyListResult, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	page, pageSize, err := normalizePage(params.Page, params.PageSize)
	if err != nil {
		return nil, err
	}
	orderBy, err := adminAnomalyOrderBy(params.Sort)
	if err != nil {
		return nil, err
	}
	where, args := s.adminAnomalyWhere(params, true, true)
	result := &AdminAnomalyListResult{
		Items: []AdminAnomaly{}, Page: page, PageSize: pageSize,
		Facets: AdminAnomalyFacets{Kinds: []FacetValue{}, Statuses: []FacetValue{}},
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM v2_admin_anomalies WHERE `+where, args...).Scan(&result.Total); err != nil {
		return nil, err
	}
	result.TotalPages = totalPages(result.Total, pageSize)
	rows, err := db.QueryContext(ctx,
		`SELECT `+anomalySelectColumns+` FROM v2_admin_anomalies WHERE `+where+` ORDER BY `+orderBy+` LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), pageSize, (page-1)*pageSize)...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		item, scanErr := scanAdminAnomaly(rows)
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
	statusWhere, statusArgs := s.adminAnomalyWhere(params, false, true)
	if result.Facets.Statuses, err = queryFacetValues(ctx, db,
		`SELECT status, '', COUNT(*) FROM v2_admin_anomalies WHERE `+statusWhere+` GROUP BY status ORDER BY status ASC`, statusArgs...); err != nil {
		return nil, err
	}
	kindWhere, kindArgs := s.adminAnomalyWhere(params, true, false)
	if result.Facets.Kinds, err = queryFacetValues(ctx, db,
		`SELECT kind, '', COUNT(*) FROM v2_admin_anomalies WHERE `+kindWhere+` GROUP BY kind ORDER BY COUNT(*) DESC, kind ASC`, kindArgs...); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *AdminStore) getAdminAnomaly(ctx context.Context, db *sql.DB, anomalyID string) (*AdminAnomaly, error) {
	anomalyID = strings.TrimSpace(anomalyID)
	if anomalyID == "" {
		return nil, ErrNotFound
	}
	item, err := scanAdminAnomaly(db.QueryRowContext(ctx, `SELECT `+anomalySelectColumns+` FROM v2_admin_anomalies WHERE anomaly_id = ?`, anomalyID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *AdminStore) GetAdminAnomaly(ctx context.Context, anomalyID string) (*AdminAnomaly, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	return s.getAdminAnomaly(ctx, db, anomalyID)
}

func (s *AdminStore) IgnoreAdminAnomaly(ctx context.Context, anomalyID, note, actor string) (*AdminAnomaly, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	note, err = normalizeManualText(note, "忽略说明", 500, true)
	if err != nil {
		return nil, err
	}
	now := nowRFC3339Nano()
	res, err := db.ExecContext(ctx, `
UPDATE v2_admin_anomalies
SET status = 'ignored', note = ?, resolution = 'ignored', resolved_at = ?, updated_at = ?, updated_by = ?
WHERE anomaly_id = ?`, note, now, now, actor, strings.TrimSpace(anomalyID))
	if err != nil {
		return nil, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, ErrNotFound
	}
	return s.getAdminAnomaly(ctx, db, anomalyID)
}

func (s *AdminStore) ReopenAdminAnomaly(ctx context.Context, anomalyID, actor string) (*AdminAnomaly, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	now := nowRFC3339Nano()
	res, err := db.ExecContext(ctx, `
UPDATE v2_admin_anomalies
SET status = 'open', resolved_at = '', resolution = '', updated_at = ?, updated_by = ?
WHERE anomaly_id = ?`, now, actor, strings.TrimSpace(anomalyID))
	if err != nil {
		return nil, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, ErrNotFound
	}
	return s.getAdminAnomaly(ctx, db, anomalyID)
}

// RecheckAdminAnomaly re-evaluates one anomaly against the current database and
// media root. A still-present anomaly is reopened if it had been resolved; an
// absent open anomaly is resolved without deleting anything.
func (s *AdminStore) RecheckAdminAnomaly(ctx context.Context, anomalyID, actor string) (*AdminAnomalyRecheckResult, error) {
	db, err := s.requireDB()
	if err != nil {
		return nil, err
	}
	anomaly, err := s.getAdminAnomaly(ctx, db, anomalyID)
	if err != nil {
		return nil, err
	}
	roDB, err := openReadOnlyHandle(s.dbPath)
	if err != nil {
		return nil, err
	}
	finding, present, evalErr := evaluateAnomaly(ctx, roDB, s.mediaRoot, anomaly)
	_ = roDB.Close()
	if evalErr != nil {
		return nil, evalErr
	}
	now := nowRFC3339Nano()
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
	if present && finding != nil {
		detailJSON, err := json.Marshal(finding.Detail)
		if err != nil {
			return nil, err
		}
		nextStatus := anomaly.Status
		if nextStatus == AnomalyStatusResolved {
			nextStatus = AnomalyStatusOpen
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE v2_admin_anomalies
SET summary = ?, detail_json = ?, severity = ?, status = ?, last_seen_at = ?,
    resolved_at = CASE WHEN ? = 'open' THEN '' ELSE resolved_at END,
    resolution = CASE WHEN ? = 'open' THEN '' ELSE resolution END,
    updated_at = ?, updated_by = ?
WHERE anomaly_id = ?`,
			finding.Summary, string(detailJSON), finding.Severity, nextStatus, now,
			nextStatus, nextStatus, now, actor, anomaly.AnomalyID); err != nil {
			return nil, err
		}
	} else {
		nextStatus := anomaly.Status
		resolvedAt := anomaly.ResolvedAt
		resolution := anomaly.Resolution
		if nextStatus == AnomalyStatusOpen {
			nextStatus = AnomalyStatusResolved
			resolvedAt = now
			resolution = "recheck"
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE v2_admin_anomalies
SET status = ?, resolved_at = ?, resolution = ?, updated_at = ?, updated_by = ?
WHERE anomaly_id = ?`,
			nextStatus, resolvedAt, resolution, now, actor, anomaly.AnomalyID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true
	updated, err := s.getAdminAnomaly(ctx, db, anomaly.AnomalyID)
	if err != nil {
		return nil, err
	}
	return &AdminAnomalyRecheckResult{Anomaly: *updated, StillPresent: present, CheckedAt: now}, nil
}

func evaluateAnomaly(ctx context.Context, db *sql.DB, mediaRoot string, anomaly *AdminAnomaly) (*anomalyFinding, bool, error) {
	makeFinding := func(summary string, detail map[string]any) *anomalyFinding {
		return &anomalyFinding{
			Kind: anomaly.Kind, EntityType: anomaly.EntityType, EntityID: anomaly.EntityID,
			WorkID: anomaly.WorkID, ItemID: anomaly.ItemID, CollectionID: anomaly.CollectionID,
			Severity: anomaly.Severity, Summary: summary, Detail: detail,
		}
	}
	exists := func(ctx context.Context, query string, args ...any) (bool, error) {
		var one int
		err := db.QueryRowContext(ctx, query, args...).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return true, nil
	}
	switch anomaly.Kind {
	case AnomalyEmptyWork:
		var title, category string
		var itemCount int
		err := db.QueryRowContext(ctx, `SELECT title, category, item_count FROM v2_works WHERE work_id = ? AND kind = 'work'`, anomaly.WorkID).Scan(&title, &category, &itemCount)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if itemCount == 0 {
			return makeFinding("作品没有可展示的媒体条目", map[string]any{"title": title, "category": category}), true, nil
		}
		return nil, false, nil
	case AnomalyMissingMediaFile:
		var path, fileName, mediaType string
		var ordinal int
		err := db.QueryRowContext(ctx, `
SELECT wi.path, wi.file_name, wi.media_type, wi.ordinal
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE wi.item_id = ? AND wi.work_id = ?`, anomaly.ItemID, anomaly.WorkID).Scan(&path, &fileName, &mediaType, &ordinal)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		reason := ""
		if err := ValidateRelPath(path); err != nil {
			reason = "invalid_path"
		} else if mediaRoot == "" {
			return nil, false, nil
		} else {
			root, err := os.OpenRoot(mediaRoot)
			if err != nil {
				return nil, false, err
			}
			info, statErr := root.Stat(filepath.FromSlash(path))
			_ = root.Close()
			if statErr != nil {
				reason = "missing"
			} else if !info.Mode().IsRegular() {
				reason = "not_regular"
			}
		}
		if reason == "" {
			return nil, false, nil
		}
		return makeFinding("媒体条目在本地媒体库中不存在或不可读", map[string]any{
			"fileName": fileName, "mediaType": mediaType, "order": ordinal, "reason": reason,
		}), true, nil
	case AnomalyEmptyCollection:
		var title, kind string
		var memberCount, directCount int
		err := db.QueryRowContext(ctx, `SELECT title, kind, member_count, direct_item_count FROM v2_collections WHERE collection_id = ?`, anomaly.CollectionID).Scan(&title, &kind, &memberCount, &directCount)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if memberCount == 0 && directCount == 0 {
			return makeFinding("合集没有任何成员或直属条目", map[string]any{"title": title, "kind": kind}), true, nil
		}
		return nil, false, nil
	case AnomalyOrphanWorkOverride:
		var title, category, tree, subjectID, seriesID sql.NullString
		var cover sql.NullString
		err := db.QueryRowContext(ctx, `SELECT title, category, tree_category, subject_id, series_id, cover_item_id FROM v2_admin_work_overrides WHERE work_id = ?`, anomaly.WorkID).Scan(&title, &category, &tree, &subjectID, &seriesID, &cover)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		visible, err := exists(ctx, `SELECT 1 FROM v2_works WHERE work_id = ? AND kind = 'work'`, anomaly.WorkID)
		if err != nil {
			return nil, false, err
		}
		if visible {
			return nil, false, nil
		}
		fields := []string{}
		if title.Valid {
			fields = append(fields, "title")
		}
		if category.Valid {
			fields = append(fields, "category")
		}
		if tree.Valid {
			fields = append(fields, "treeCategory")
		}
		if subjectID.Valid {
			fields = append(fields, "subjectId")
		}
		if seriesID.Valid {
			fields = append(fields, "seriesId")
		}
		if cover.Valid && cover.String != "" {
			fields = append(fields, "cover")
		}
		return makeFinding("作品的人工修改指向已不可见的稳定 ID", map[string]any{"fields": fields}), true, nil
	case AnomalyOrphanSubjectOverride:
		var created int
		err := db.QueryRowContext(ctx, `SELECT created FROM v2_admin_subject_overrides WHERE subject_id = ?`, anomaly.EntityID).Scan(&created)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		visible, err := exists(ctx, `SELECT 1 FROM v2_subjects WHERE subject_id = ?`, anomaly.EntityID)
		if err != nil {
			return nil, false, err
		}
		if visible {
			return nil, false, nil
		}
		return makeFinding("作者的人工修改指向已不可见的稳定 ID", map[string]any{"fields": []string{}, "manualCreated": created == 1}), true, nil
	case AnomalyOrphanCollectionField:
		visibleOverride, err := exists(ctx, `SELECT 1 FROM v2_admin_collection_overrides WHERE collection_id = ?`, anomaly.CollectionID)
		if err != nil || !visibleOverride {
			return nil, false, err
		}
		visible, err := exists(ctx, `SELECT 1 FROM v2_collections WHERE collection_id = ?`, anomaly.CollectionID)
		if err != nil {
			return nil, false, err
		}
		if visible {
			return nil, false, nil
		}
		return makeFinding("合集字段的人工修改指向已不可见的稳定 ID", map[string]any{"fields": []string{}}), true, nil
	case AnomalyOrphanCollectionItem:
		var included int
		err := db.QueryRowContext(ctx, `SELECT included FROM v2_admin_collection_members WHERE collection_id = ? AND work_id = ?`, anomaly.CollectionID, anomaly.WorkID).Scan(&included)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		colOK, err := exists(ctx, `SELECT 1 FROM v2_collections WHERE collection_id = ?`, anomaly.CollectionID)
		if err != nil {
			return nil, false, err
		}
		workOK, err := exists(ctx, `SELECT 1 FROM v2_works WHERE work_id = ?`, anomaly.WorkID)
		if err != nil {
			return nil, false, err
		}
		if colOK && workOK {
			return nil, false, nil
		}
		reason := "work_missing"
		if !colOK {
			reason = "collection_missing"
		}
		return makeFinding("合集成员的人工调整指向已不可见的稳定 ID", map[string]any{
			"collectionId": anomaly.CollectionID, "workId": anomaly.WorkID,
			"included": included == 1, "reason": reason,
		}), true, nil
	case AnomalyInvalidCoverItem:
		var coverID sql.NullString
		err := db.QueryRowContext(ctx, `SELECT cover_item_id FROM v2_admin_work_overrides WHERE work_id = ?`, anomaly.WorkID).Scan(&coverID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if !coverID.Valid || coverID.String == "" {
			return nil, false, nil
		}
		workOK, err := exists(ctx, `SELECT 1 FROM v2_works WHERE work_id = ? AND kind = 'work'`, anomaly.WorkID)
		if err != nil {
			return nil, false, err
		}
		if !workOK {
			return nil, false, nil
		}
		itemOK, err := exists(ctx, `SELECT 1 FROM v2_work_items WHERE work_id = ? AND item_id = ? AND media_type = 'image'`, anomaly.WorkID, coverID.String)
		if err != nil {
			return nil, false, err
		}
		if itemOK {
			return nil, false, nil
		}
		return makeFinding("人工指定的封面条目已不存在或不是图片", map[string]any{"coverItemId": coverID.String}), true, nil
	case AnomalyInvalidWorkSubject:
		var subjectID string
		err := db.QueryRowContext(ctx, `SELECT subject_id FROM v2_works WHERE work_id = ? AND kind = 'work'`, anomaly.WorkID).Scan(&subjectID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if subjectID == "" {
			return nil, false, nil
		}
		ok, err := exists(ctx, `SELECT 1 FROM v2_subjects WHERE subject_id = ?`, subjectID)
		if err != nil {
			return nil, false, err
		}
		if ok {
			return nil, false, nil
		}
		return makeFinding("作品关联的作者不存在或不可见", map[string]any{"subjectId": subjectID}), true, nil
	case AnomalyInvalidWorkSeries:
		var seriesID string
		err := db.QueryRowContext(ctx, `SELECT series_id FROM v2_works WHERE work_id = ? AND kind = 'work'`, anomaly.WorkID).Scan(&seriesID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if seriesID == "" {
			return nil, false, nil
		}
		ok, err := exists(ctx, `SELECT 1 FROM v2_series WHERE series_id = ?`, seriesID)
		if err != nil {
			return nil, false, err
		}
		if ok {
			return nil, false, nil
		}
		return makeFinding("作品关联的系列不存在或不可见", map[string]any{"seriesId": seriesID}), true, nil
	case AnomalyWorkWithoutAuthor:
		var subjectID, title, category string
		err := db.QueryRowContext(ctx, `SELECT subject_id, title, category FROM v2_works WHERE work_id = ? AND kind = 'work'`, anomaly.WorkID).Scan(&subjectID, &title, &category)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if subjectID != "" {
			return nil, false, nil
		}
		return makeFinding("作品未关联作者", map[string]any{"title": title, "category": category}), true, nil
	case AnomalyCollectionSelfMember:
		ok, err := exists(ctx, `SELECT 1 FROM v2_collection_works WHERE collection_id = ? AND work_id = ?`, anomaly.CollectionID, anomaly.CollectionID)
		if err != nil {
			return nil, false, err
		}
		if !ok {
			return nil, false, nil
		}
		return makeFinding("合集把自己列为成员", map[string]any{"collectionId": anomaly.CollectionID, "workId": anomaly.CollectionID}), true, nil
	case AnomalyCollectionCycle:
		rows, err := db.QueryContext(ctx, `SELECT collection_id, work_id FROM v2_collection_works`)
		if err != nil {
			return nil, false, err
		}
		edges := map[string][]string{}
		collections := map[string]bool{}
		for rows.Next() {
			var collectionID, workID string
			if err := rows.Scan(&collectionID, &workID); err != nil {
				rows.Close()
				return nil, false, err
			}
			collections[collectionID] = true
			if collectionID != workID {
				edges[collectionID] = append(edges[collectionID], workID)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, false, err
		}
		if err := rows.Close(); err != nil {
			return nil, false, err
		}
		// Only treat collection ids as graph nodes.
		for id := range edges {
			filtered := edges[id][:0]
			for _, child := range edges[id] {
				if collections[child] {
					filtered = append(filtered, child)
				}
			}
			edges[id] = filtered
		}
		if !collectionGraphReaches(edges, anomaly.CollectionID, anomaly.CollectionID) {
			return nil, false, nil
		}
		var title string
		_ = db.QueryRowContext(ctx, `SELECT title FROM v2_collections WHERE collection_id = ?`, anomaly.CollectionID).Scan(&title)
		return makeFinding("合集成员关系存在循环", map[string]any{"collectionId": anomaly.CollectionID, "title": title}), true, nil
	case AnomalyDanglingCollection:
		ok, err := exists(ctx, `SELECT 1 FROM v2_collection_works WHERE collection_id = ? AND work_id = ?`, anomaly.CollectionID, anomaly.WorkID)
		if err != nil {
			return nil, false, err
		}
		if !ok {
			return nil, false, nil
		}
		colOK, err := exists(ctx, `SELECT 1 FROM v2_collections WHERE collection_id = ?`, anomaly.CollectionID)
		if err != nil {
			return nil, false, err
		}
		workOK, err := exists(ctx, `SELECT 1 FROM v2_works WHERE work_id = ?`, anomaly.WorkID)
		if err != nil {
			return nil, false, err
		}
		if colOK && workOK {
			return nil, false, nil
		}
		return makeFinding("合集成员指向不存在的记录", map[string]any{"collectionId": anomaly.CollectionID, "workId": anomaly.WorkID}), true, nil
	default:
		return nil, false, fmt.Errorf("%w: 未知异常类型 %q", ErrInvalidParam, anomaly.Kind)
	}
}
