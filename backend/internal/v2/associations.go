package v2

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// IsCollectionKind reports whether a manifest resource kind is a collection
// container rather than a leaf work. Collection containers keep stable resource
// ids and may have zero direct source items; their child works remain separate
// work records.
func IsCollectionKind(kind string) bool {
	switch strings.TrimSpace(kind) {
	case "collection", "multi_work_collection", "author_collection":
		return true
	default:
		return false
	}
}

func cleanMemberIDs(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func subjectMembers(subject Subject) []string {
	if len(subject.ResourceIDs) > 0 {
		return cleanMemberIDs(subject.ResourceIDs)
	}
	return cleanMemberIDs(subject.Members)
}

func allEligible(members []string, elig *Eligibility) bool {
	if len(members) == 0 {
		return false
	}
	for _, id := range members {
		if _, ok := elig.Eligible[id]; !ok {
			return false
		}
	}
	return true
}

func countVisibleSubjects(subjects []Subject, elig *Eligibility) int {
	count := 0
	for _, subject := range subjects {
		if allEligible(subjectMembers(subject), elig) {
			count++
		}
	}
	return count
}

func countVisibleSeries(series []Series, elig *Eligibility) int {
	count := 0
	for _, item := range series {
		if allEligible(cleanMemberIDs(item.Members), elig) {
			count++
		}
	}
	return count
}

func countVisibleCollections(resources []Resource, elig *Eligibility) int {
	count := 0
	for _, resource := range resources {
		if IsCollectionKind(resource.Kind) {
			if _, ok := elig.Eligible[strings.TrimSpace(resource.ResourceID)]; ok {
				count++
			}
		}
	}
	return count
}

type relationWorkMember struct {
	ResourceID string `json:"resource_id"`
	Role       string `json:"role"`
}

type relationGroup struct {
	ID      string               `json:"id"`
	Key     string               `json:"key"`
	Primary string               `json:"primary"`
	Members []relationWorkMember `json:"members"`
}

type relationEnvelope struct {
	VersionGroups   []relationGroup `json:"version_groups"`
	DuplicateGroups []relationGroup `json:"duplicate_groups"`
}

// importAssociations materializes only the final eligible entities and their
// visible associations inside the same import transaction. Raw manifest
// relation JSON is never copied verbatim: it contains physical paths and
// unregistered series ids that must not reach the read API.
func importAssociations(ctx context.Context, tx *sql.Tx, meta *ManifestMeta, elig *Eligibility, byID map[string]Resource, analysis *analysisResult) error {
	visibleSubjects := make(map[string]struct{})
	insertSubject, err := tx.PrepareContext(ctx, `
INSERT INTO v2_subjects (
    subject_id, subject_type, display_name, top_level_tag, author, main_tag,
    work_count, collection_count, item_count, item_bytes
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare subject insert: %w", err)
	}
	defer insertSubject.Close()
	insertSubjectWork, err := tx.PrepareContext(ctx, `
INSERT INTO v2_subject_works (subject_id, work_id, ordinal) VALUES (?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare subject work insert: %w", err)
	}
	defer insertSubjectWork.Close()
	for _, subject := range meta.Subjects {
		subjectID := strings.TrimSpace(subject.SubjectID)
		if subjectID == "" {
			continue
		}
		members := subjectMembers(subject)
		if !allEligible(members, elig) {
			continue
		}
		subjectType := strings.TrimSpace(subject.SubjectType)
		if subjectType == "" {
			subjectType = strings.TrimSpace(subject.Type)
		}
		displayName := strings.TrimSpace(subject.DisplayName)
		if displayName == "" {
			displayName = subjectID
		}
		var workCount, collectionCount int
		var itemCount, itemBytes int64
		for _, memberID := range members {
			if IsCollectionKind(byID[memberID].Kind) {
				collectionCount++
			} else {
				workCount++
			}
			itemCount += analysis.WorkItemCounts[memberID]
			itemBytes += analysis.WorkItemBytes[memberID]
		}
		if _, err := insertSubject.ExecContext(ctx,
			subjectID, subjectType, displayName, strings.TrimSpace(subject.TopLevelTag),
			strings.TrimSpace(string(subject.Author)), strings.TrimSpace(string(subject.MainTag)),
			workCount, collectionCount, itemCount, itemBytes,
		); err != nil {
			return fmt.Errorf("insert subject %s: %w", subjectID, err)
		}
		visibleSubjects[subjectID] = struct{}{}
		for ordinal, memberID := range members {
			if _, err := insertSubjectWork.ExecContext(ctx, subjectID, memberID, ordinal); err != nil {
				return fmt.Errorf("insert subject %s member %s: %w", subjectID, memberID, err)
			}
		}
	}

	insertSeries, err := tx.PrepareContext(ctx, `
INSERT INTO v2_series (
    series_id, title, base_title, tree_category, subject_id, work_count, item_count, item_bytes
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare series insert: %w", err)
	}
	defer insertSeries.Close()
	insertSeriesWork, err := tx.PrepareContext(ctx, `
INSERT INTO v2_series_works (series_id, work_id, ordinal) VALUES (?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare series work insert: %w", err)
	}
	defer insertSeriesWork.Close()
	for _, item := range meta.Series {
		seriesID := strings.TrimSpace(item.SeriesID)
		if seriesID == "" {
			continue
		}
		members := cleanMemberIDs(item.Members)
		if !allEligible(members, elig) {
			continue
		}
		title := strings.TrimSpace(item.DisplayTitle)
		if title == "" {
			title = strings.TrimSpace(item.Title)
		}
		if title == "" {
			title = strings.TrimSpace(item.BaseTitle)
		}
		baseTitle := strings.TrimSpace(item.BaseTitle)
		if baseTitle == "" {
			baseTitle = strings.TrimSpace(item.Title)
		}
		subjectID := strings.TrimSpace(item.SubjectID)
		if _, ok := visibleSubjects[subjectID]; !ok {
			subjectID = ""
		}
		var workCount int
		var itemCount, itemBytes int64
		for _, memberID := range members {
			if !IsCollectionKind(byID[memberID].Kind) {
				workCount++
			}
			itemCount += analysis.WorkItemCounts[memberID]
			itemBytes += analysis.WorkItemBytes[memberID]
		}
		if _, err := insertSeries.ExecContext(ctx,
			seriesID, title, baseTitle, strings.TrimSpace(item.TreeCategory), subjectID,
			workCount, itemCount, itemBytes,
		); err != nil {
			return fmt.Errorf("insert series %s: %w", seriesID, err)
		}
		for ordinal, memberID := range members {
			if _, err := insertSeriesWork.ExecContext(ctx, seriesID, memberID, ordinal); err != nil {
				return fmt.Errorf("insert series %s member %s: %w", seriesID, memberID, err)
			}
		}
	}

	insertCollection, err := tx.PrepareContext(ctx, `
INSERT INTO v2_collections (
    collection_id, kind, category, tree_category, title,
    direct_item_count, direct_item_bytes, member_count, work_count, collection_count
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare collection insert: %w", err)
	}
	defer insertCollection.Close()
	insertCollectionWork, err := tx.PrepareContext(ctx, `
INSERT INTO v2_collection_works (collection_id, work_id, ordinal) VALUES (?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare collection work insert: %w", err)
	}
	defer insertCollectionWork.Close()
	for _, collectionID := range elig.EligibleResourceIDs() {
		resource := byID[collectionID]
		if !IsCollectionKind(resource.Kind) {
			continue
		}
		children := cleanMemberIDs(resource.ChildrenResourceIDs)
		for _, childID := range children {
			if _, ok := elig.Eligible[childID]; !ok {
				return fmt.Errorf("collection %s has ineligible child %s", collectionID, childID)
			}
			if childID == collectionID {
				return fmt.Errorf("collection %s lists itself as a child", collectionID)
			}
		}
		var workCount, collectionCount int
		for _, childID := range children {
			if IsCollectionKind(byID[childID].Kind) {
				collectionCount++
			} else {
				workCount++
			}
		}
		title := strings.TrimSpace(resource.DisplayTitle)
		if title == "" {
			title = strings.TrimSpace(resource.Title)
		}
		if _, err := insertCollection.ExecContext(ctx,
			collectionID, resource.Kind, resource.Category, strings.TrimSpace(resource.TreeCategory), title,
			analysis.WorkItemCounts[collectionID], analysis.WorkItemBytes[collectionID],
			len(children), workCount, collectionCount,
		); err != nil {
			return fmt.Errorf("insert collection %s: %w", collectionID, err)
		}
		for ordinal, childID := range children {
			if _, err := insertCollectionWork.ExecContext(ctx, collectionID, childID, ordinal); err != nil {
				return fmt.Errorf("insert collection %s member %s: %w", collectionID, childID, err)
			}
		}
	}

	insertRelation, err := tx.PrepareContext(ctx, `
INSERT OR IGNORE INTO v2_work_relations (
    work_id, relation_type, relation_id, relation_title, primary_work_id, related_work_id, role, ordinal
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare work relation insert: %w", err)
	}
	defer insertRelation.Close()
	insertGroups := func(relationType string, groups []relationGroup) error {
		for _, group := range groups {
			groupID := strings.TrimSpace(group.ID)
			if groupID == "" {
				continue
			}
			type visibleMember struct {
				id   string
				role string
			}
			members := make([]visibleMember, 0, len(group.Members))
			seen := make(map[string]struct{}, len(group.Members))
			valid := true
			for _, member := range group.Members {
				memberID := strings.TrimSpace(member.ResourceID)
				if memberID == "" {
					continue
				}
				if _, ok := elig.Eligible[memberID]; !ok {
					valid = false
					break
				}
				if _, ok := seen[memberID]; ok {
					continue
				}
				seen[memberID] = struct{}{}
				members = append(members, visibleMember{id: memberID, role: strings.TrimSpace(member.Role)})
			}
			if !valid || len(members) < 2 {
				continue
			}
			primaryID := strings.TrimSpace(group.Primary)
			if _, ok := elig.Eligible[primaryID]; !ok {
				primaryID = ""
			}
			title := strings.TrimSpace(group.Key)
			if title == "" {
				title = groupID
			}
			for _, owner := range members {
				for ordinal, related := range members {
					if _, err := insertRelation.ExecContext(ctx,
						owner.id, relationType, groupID, title, primaryID, related.id, related.role, ordinal,
					); err != nil {
						return fmt.Errorf("insert relation %s/%s for %s: %w", relationType, groupID, owner.id, err)
					}
				}
			}
		}
		return nil
	}
	for _, workID := range elig.EligibleResourceIDs() {
		resource := byID[workID]
		rawRelations := strings.TrimSpace(string(resource.Relations))
		if rawRelations == "" || rawRelations == "null" || strings.HasPrefix(rawRelations, "[") {
			continue
		}
		var relations relationEnvelope
		if err := json.Unmarshal(resource.Relations, &relations); err != nil {
			return fmt.Errorf("decode relations for %s: %w", workID, err)
		}
		if err := insertGroups("version_group", relations.VersionGroups); err != nil {
			return err
		}
		if err := insertGroups("duplicate_group", relations.DuplicateGroups); err != nil {
			return err
		}
	}
	return nil
}
