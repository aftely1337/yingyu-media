package v2

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	HomeRuleID        = "visible-fill-desc-v1"
	HomeMaxFeatures   = 3
	HomeMaxPosters    = 8
	HomeMaxRulePicks  = 3
	HomeMaxContinue   = 2
	homeContinueQuery = 6
)

func homeRule() HomeRuleDTO {
	return HomeRuleDTO{
		ID:   HomeRuleID,
		Name: "规则推荐（可见作品条目数）",
		Description: "仅从通过严格准入且含媒体文件的可见作品中选取：按条目数降序、总字节数降序、作品 ID 升序排序。" +
			"精选位先覆盖不同分类再按顺序补齐，海报与规则推荐依次取后续作品，三组之间互不重复。" +
			"结果由规则自动生成，不是人工编辑推荐。",
		Editorial: false,
	}
}

type homeCandidate struct {
	workID    string
	category  string
	itemCount int
	itemBytes int64
}

// selectHomeSections returns disjoint work-id lists for the hero features,
// poster wall and rule picks. The first pass gives the hero one work per
// category before filling remaining slots in ranking order; the next two
// passes take subsequent works in the same deterministic order.
func selectHomeSections(candidates []homeCandidate) (features, posters, picks []string) {
	features = []string{}
	posters = []string{}
	picks = []string{}
	selected := make(map[string]struct{}, HomeMaxFeatures+HomeMaxPosters+HomeMaxRulePicks)
	seenCategory := make(map[string]struct{}, HomeMaxFeatures)

	for _, candidate := range candidates {
		if len(features) >= HomeMaxFeatures {
			break
		}
		if _, ok := seenCategory[candidate.category]; ok {
			continue
		}
		seenCategory[candidate.category] = struct{}{}
		features = append(features, candidate.workID)
		selected[candidate.workID] = struct{}{}
	}
	for _, candidate := range candidates {
		if len(features) >= HomeMaxFeatures {
			break
		}
		if _, ok := selected[candidate.workID]; ok {
			continue
		}
		features = append(features, candidate.workID)
		selected[candidate.workID] = struct{}{}
	}
	for _, candidate := range candidates {
		if len(posters) >= HomeMaxPosters {
			break
		}
		if _, ok := selected[candidate.workID]; ok {
			continue
		}
		posters = append(posters, candidate.workID)
		selected[candidate.workID] = struct{}{}
	}
	for _, candidate := range candidates {
		if len(picks) >= HomeMaxRulePicks {
			break
		}
		if _, ok := selected[candidate.workID]; ok {
			continue
		}
		picks = append(picks, candidate.workID)
		selected[candidate.workID] = struct{}{}
	}
	return features, posters, picks
}

func (s *Store) homeWorkSummaries(ctx context.Context, ids []string) (map[string]WorkSummary, error) {
	out := make(map[string]WorkSummary, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+workSelectColumns+` `+workFromJoin+` WHERE w.kind = 'work' AND `+workNotHiddenSQL("w")+` AND w.work_id IN (`+placeholders(len(ids))+`)`, args...)
	if err != nil {
		return nil, err
	}
	items := make([]WorkSummary, 0, len(ids))
	for rows.Next() {
		item, err := scanWorkSummary(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := s.loadWorkExtras(ctx, items); err != nil {
		return nil, err
	}
	for _, item := range items {
		out[item.WorkID] = item
	}
	return out, nil
}

func (s *Store) homeFavoriteIDs(ctx context.Context, userID int64, ids []string) (map[string]struct{}, error) {
	out := make(map[string]struct{})
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(ids)+1)
	args = append(args, userID)
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.favDB.QueryContext(ctx, `
SELECT work_id FROM v2_image_favorites
WHERE user_id = ? AND item_id = 'work:' || work_id
  AND work_id IN (`+placeholders(len(ids))+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var workID string
		if err := rows.Scan(&workID); err != nil {
			return nil, err
		}
		out[workID] = struct{}{}
	}
	return out, rows.Err()
}

func (s *Store) homeProgressWorkIDs(ctx context.Context, query string, userID int64, ids []string) ([]string, error) {
	args := make([]any, 0, len(ids)+1)
	args = append(args, userID)
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.favDB.QueryContext(ctx, query+` AND work_id IN (`+placeholders(len(ids))+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := []string{}
	seen := map[string]struct{}{}
	for rows.Next() {
		var workID string
		if err := rows.Scan(&workID); err != nil {
			return nil, err
		}
		if _, ok := seen[workID]; ok {
			continue
		}
		seen[workID] = struct{}{}
		found = append(found, workID)
	}
	return found, rows.Err()
}

func progressUpdatedLater(left, right string) bool {
	leftTime, leftErr := time.Parse(time.RFC3339Nano, left)
	rightTime, rightErr := time.Parse(time.RFC3339Nano, right)
	if leftErr == nil && rightErr == nil {
		return leftTime.After(rightTime)
	}
	return left > right
}

// enrichHomeWorks attaches the current user's favorite state and resume
// progress to each selected visible work using bounded batch queries.
func (s *Store) enrichHomeWorks(ctx context.Context, userID int64, works []*HomeWorkDTO) error {
	if len(works) == 0 {
		return nil
	}
	ids := make([]string, 0, len(works))
	byID := make(map[string]*HomeWorkDTO, len(works))
	for _, work := range works {
		ids = append(ids, work.WorkID)
		byID[work.WorkID] = work
	}
	favorites, err := s.homeFavoriteIDs(ctx, userID, ids)
	if err != nil {
		return err
	}
	comicIDs, err := s.homeProgressWorkIDs(ctx, `SELECT work_id FROM v2_comic_progress WHERE user_id = ?`, userID, ids)
	if err != nil {
		return err
	}
	videoIDs, err := s.homeProgressWorkIDs(ctx, `SELECT work_id FROM v2_video_progress WHERE user_id = ?`, userID, ids)
	if err != nil {
		return err
	}
	for _, work := range works {
		if _, ok := favorites[work.WorkID]; ok {
			work.Favorited = true
		}
	}
	for _, workID := range comicIDs {
		work, ok := byID[workID]
		if !ok {
			continue
		}
		item, err := getVisibleComicProgressItem(ctx, s.favDB, userID, workID)
		if err != nil {
			return err
		}
		if item == nil {
			continue
		}
		work.Progress = &HomeWorkProgressDTO{
			Kind:         "comic",
			Percent:      item.Percent,
			Finished:     item.Finished,
			UpdatedAt:    item.UpdatedAt,
			ChapterTitle: item.ChapterTitle,
			ChapterIndex: item.ChapterIndex,
			ChapterCount: item.ChapterCount,
			GlobalIndex:  item.GlobalIndex,
			TotalPages:   item.TotalPages,
		}
	}
	for _, workID := range videoIDs {
		work, ok := byID[workID]
		if !ok {
			continue
		}
		item, err := getVisibleVideoProgressItem(ctx, s.favDB, userID, workID)
		if err != nil {
			return err
		}
		if item == nil {
			continue
		}
		if work.Progress != nil && !progressUpdatedLater(item.UpdatedAt, work.Progress.UpdatedAt) {
			continue
		}
		work.Progress = &HomeWorkProgressDTO{
			Kind:         "video",
			Percent:      item.Percent,
			Finished:     item.Finished,
			UpdatedAt:    item.UpdatedAt,
			ItemID:       item.ItemID,
			PositionMs:   item.PositionMs,
			DurationMs:   item.DurationMs,
			EpisodeIndex: item.EpisodeIndex,
			EpisodeCount: item.EpisodeCount,
		}
	}
	return nil
}

// GetHome returns the V2 home payload: deterministic visible-only rule
// selections plus the current user's two newest visible continue entries.
// Every query reads only the strict-eligible display tables; the response is
// per-user and must be served with Cache-Control: no-store.
func (s *Store) GetHome(ctx context.Context, userID int64) (*HomeDTO, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	if _, err := s.requireFavoritesDB(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT w.work_id, w.category, `+visibleWorkItemCountSQL("w")+`, `+visibleWorkItemBytesSQL("w")+`
FROM v2_works w
WHERE w.kind = 'work' AND `+workNotHiddenSQL("w")+`
  AND `+visibleWorkItemCountSQL("w")+` > 0
ORDER BY `+visibleWorkItemCountSQL("w")+` DESC, `+visibleWorkItemBytesSQL("w")+` DESC, w.work_id ASC`)
	if err != nil {
		return nil, err
	}
	candidates := []homeCandidate{}
	stats := HomeStatsDTO{}
	for rows.Next() {
		var candidate homeCandidate
		if err := rows.Scan(&candidate.workID, &candidate.category, &candidate.itemCount, &candidate.itemBytes); err != nil {
			rows.Close()
			return nil, err
		}
		candidates = append(candidates, candidate)
		stats.Works++
		stats.Items += candidate.itemCount
		stats.Bytes += candidate.itemBytes
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	featureIDs, posterIDs, pickIDs := selectHomeSections(candidates)
	allIDs := make([]string, 0, len(featureIDs)+len(posterIDs)+len(pickIDs))
	allIDs = append(allIDs, featureIDs...)
	allIDs = append(allIDs, posterIDs...)
	allIDs = append(allIDs, pickIDs...)
	summaries, err := s.homeWorkSummaries(ctx, allIDs)
	if err != nil {
		return nil, err
	}

	build := func(ids []string) []HomeWorkDTO {
		out := make([]HomeWorkDTO, 0, len(ids))
		for _, id := range ids {
			if summary, ok := summaries[id]; ok {
				out = append(out, HomeWorkDTO{WorkSummary: summary})
			}
		}
		return out
	}
	result := &HomeDTO{
		UserID:    userID,
		Rule:      homeRule(),
		Stats:     stats,
		Features:  build(featureIDs),
		Posters:   build(posterIDs),
		RulePicks: build(pickIDs),
		Continue:  []ContinueItemDTO{},
	}
	allWorks := make([]*HomeWorkDTO, 0, len(allIDs))
	for i := range result.Features {
		allWorks = append(allWorks, &result.Features[i])
	}
	for i := range result.Posters {
		allWorks = append(allWorks, &result.Posters[i])
	}
	for i := range result.RulePicks {
		allWorks = append(allWorks, &result.RulePicks[i])
	}
	if err := s.enrichHomeWorks(ctx, userID, allWorks); err != nil {
		return nil, err
	}

	continueResult, err := s.ListContinue(ctx, userID, "", 1, homeContinueQuery)
	if err != nil {
		return nil, err
	}
	result.ContinueCounts = continueResult.Counts
	seenWork := make(map[string]struct{}, HomeMaxContinue)
	for _, item := range continueResult.Items {
		if _, ok := seenWork[item.WorkID]; ok {
			continue
		}
		seenWork[item.WorkID] = struct{}{}
		result.Continue = append(result.Continue, item)
		if len(result.Continue) >= HomeMaxContinue {
			break
		}
	}
	return result, nil
}
