package v2

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// VideoReactionState is the shared like/dislike total and caller reaction for
// one visible video item. Reaction is "", "like" or "dislike".
type VideoReactionState struct {
	WorkID   string `json:"workId"`
	ItemID   string `json:"itemId"`
	Reaction string `json:"reaction"`
	Likes    int    `json:"likes"`
	Dislikes int    `json:"dislikes"`
}

func normalizeVideoReaction(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "":
		return "", nil
	case "like":
		return "like", nil
	case "dislike":
		return "dislike", nil
	default:
		return "", fmt.Errorf("%w: unsupported reaction %q", ErrInvalidParam, value)
	}
}

// GetVideoReaction returns the shared reaction counts and caller state for one
// visible video item. Hidden works/items and unknown ids return ErrNotFound.
func (s *Store) GetVideoReaction(ctx context.Context, userID int64, workID, itemID string) (*VideoReactionState, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	workID, err := validateWorkID(workID)
	if err != nil {
		return nil, err
	}
	itemID, err = validateItemID(itemID)
	if err != nil {
		return nil, err
	}
	if err := requireVisibleVideoItem(ctx, s.db, workID, itemID); err != nil {
		return nil, err
	}
	states, err := s.VideoReactionStates(ctx, userID, []string{itemID})
	if err != nil {
		return nil, err
	}
	state, ok := states[itemID]
	if !ok {
		state = VideoReactionState{}
	}
	state.WorkID = workID
	state.ItemID = itemID
	return &state, nil
}

// SetVideoReaction idempotently sets or clears ("") the caller's reaction for
// one visible video item and returns the resulting shared counts. Switching
// between like and dislike replaces the caller's single row, so likes and
// dislikes are mutually exclusive per user and item.
func (s *Store) SetVideoReaction(ctx context.Context, userID int64, workID, itemID, reaction string) (*VideoReactionState, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	workID, err := validateWorkID(workID)
	if err != nil {
		return nil, err
	}
	itemID, err = validateItemID(itemID)
	if err != nil {
		return nil, err
	}
	reaction, err = normalizeVideoReaction(reaction)
	if err != nil {
		return nil, err
	}
	if err := requireVisibleVideoItem(ctx, s.db, workID, itemID); err != nil {
		return nil, err
	}
	reactionDB, err := s.requireFavoritesDB()
	if err != nil {
		return nil, err
	}
	if reaction == "" {
		if _, err := execUserWrite(ctx, reactionDB, userID, `
DELETE FROM v2_video_reactions WHERE user_id = ? AND item_id = ?`, userID, itemID); err != nil {
			return nil, err
		}
	} else {
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := execUserWrite(ctx, reactionDB, userID, `
INSERT INTO v2_video_reactions (user_id, work_id, item_id, reaction, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(user_id, item_id) DO UPDATE SET
    work_id = excluded.work_id,
    reaction = excluded.reaction,
    updated_at = excluded.updated_at`, userID, workID, itemID, reaction, now, now); err != nil {
			return nil, err
		}
	}
	states, err := s.VideoReactionStates(ctx, userID, []string{itemID})
	if err != nil {
		return nil, err
	}
	state, ok := states[itemID]
	if !ok {
		state = VideoReactionState{}
	}
	state.WorkID = workID
	state.ItemID = itemID
	state.Reaction = reaction
	return &state, nil
}

// VideoReactionStates returns shared reaction counts and the caller's reaction
// for a batch of item ids. Rows for hidden works/items are omitted so counts
// only reflect currently visible videos.
func (s *Store) VideoReactionStates(ctx context.Context, userID int64, itemIDs []string) (map[string]VideoReactionState, error) {
	result := make(map[string]VideoReactionState, len(itemIDs))
	if s == nil || s.db == nil {
		return result, errors.New("v2 store is not open")
	}
	if len(itemIDs) == 0 {
		return result, nil
	}
	unique := make([]string, 0, len(itemIDs))
	seen := make(map[string]struct{}, len(itemIDs))
	for _, itemID := range itemIDs {
		if itemID == "" {
			continue
		}
		if _, ok := seen[itemID]; ok {
			continue
		}
		seen[itemID] = struct{}{}
		unique = append(unique, itemID)
	}
	if len(unique) == 0 {
		return result, nil
	}
	for _, itemID := range unique {
		result[itemID] = VideoReactionState{ItemID: itemID}
	}
	const chunkSize = 400
	for start := 0; start < len(unique); start += chunkSize {
		end := start + chunkSize
		if end > len(unique) {
			end = len(unique)
		}
		chunk := unique[start:end]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, userID)
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := s.db.QueryContext(ctx, `
SELECT r.item_id,
       SUM(CASE WHEN r.reaction = 'like' THEN 1 ELSE 0 END),
       SUM(CASE WHEN r.reaction = 'dislike' THEN 1 ELSE 0 END),
       COALESCE(MAX(CASE WHEN r.user_id = ? THEN r.reaction ELSE '' END), '')
FROM v2_video_reactions r
JOIN v2_work_items wi ON wi.item_id = r.item_id AND wi.work_id = r.work_id AND wi.media_type = 'video'
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE r.item_id IN (`+placeholders(len(chunk))+`)
  AND `+itemNotHiddenSQL("w", "wi")+`
GROUP BY r.item_id`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var state VideoReactionState
			var likeCount, dislikeCount sql.NullInt64
			if err := rows.Scan(&state.ItemID, &likeCount, &dislikeCount, &state.Reaction); err != nil {
				rows.Close()
				return nil, err
			}
			state.Likes = int(likeCount.Int64)
			state.Dislikes = int(dislikeCount.Int64)
			result[state.ItemID] = state
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// fillVideoItemReactions attaches shared reaction counts to video list items
// in place. It is best effort for read-only stores: missing reaction counts
// leave zero values instead of failing the browse request.
func (s *Store) fillVideoItemReactions(ctx context.Context, userID int64, items []VideoListItemDTO) error {
	if len(items) == 0 || s == nil || s.db == nil {
		return nil
	}
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ItemID
	}
	states, err := s.VideoReactionStates(ctx, userID, ids)
	if err != nil {
		return err
	}
	for i := range items {
		if state, ok := states[items[i].ItemID]; ok {
			items[i].Likes = state.Likes
			items[i].Dislikes = state.Dislikes
			items[i].Reaction = state.Reaction
		}
	}
	return nil
}
