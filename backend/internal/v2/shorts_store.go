package v2

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sort"
	"time"
)

// ShortsLikePrefix is the legacy sentinel prefix that earlier releases used to
// store shorts likes in v2_image_favorites. Migration 0008 moves those rows to
// the shared v2_video_reactions table; the constant stays exported so callers
// can keep recognizing legacy data during upgrades.
const ShortsLikePrefix = "video:"

// ShortsLatestLimit bounds the "latest" snapshot to the newest 100 visible
// video files, matching the original shorts feed semantics.
const ShortsLatestLimit = 100

// ShortsVideoRef is one visible video file candidate in a shorts feed
// snapshot. It carries only display metadata and never the stored path.
type ShortsVideoRef struct {
	ItemID       string
	WorkID       string
	WorkTitle    string
	FileName     string
	Folder       string
	Category     string
	TreeCategory string
	SizeBytes    int64
	EpisodeIndex int
	EpisodeCount int
	Likes        int
	Liked        bool
	LastLikedAt  string

	mostlyWatched, reduced bool
	mtimeNS                int64
}

// ShortsLikeState is the global like total and caller state for one video.
type ShortsLikeState struct {
	ItemID string `json:"itemId"`
	WorkID string `json:"workId"`
	Likes  int    `json:"likes"`
	Liked  bool   `json:"liked"`
}

// ListShortsCandidates returns the ordered snapshot of visible video files for
// the requested shorts mode. Visibility uses the same display tables and
// strict admission as the flat video list and authenticated playback.
func (s *Store) ListShortsCandidates(ctx context.Context, userID int64, mode string) ([]ShortsVideoRef, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("v2 store is not open")
	}
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id is required", ErrInvalidParam)
	}
	switch mode {
	case "", "recommend", "random", "liked", "latest", "hot":
	default:
		return nil, fmt.Errorf("%w: invalid shorts mode", ErrInvalidParam)
	}

	likes, lastLiked, liked, err := s.shortsLikeMaps(ctx, userID)
	if err != nil {
		return nil, err
	}

	rows, err := s.db.QueryContext(ctx, `
SELECT wi.item_id, wi.work_id, w.title, wi.file_name, `+manifestFolderSQL+`,
       w.category, w.tree_category, wi.size_bytes, wi.mtime_ns
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE wi.media_type = 'video'
  AND `+itemNotHiddenSQL("w", "wi")+`
ORDER BY wi.work_id ASC, wi.ordinal ASC, wi.item_id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	refs := make([]ShortsVideoRef, 0, 1024)
	for rows.Next() {
		var ref ShortsVideoRef
		if err := rows.Scan(
			&ref.ItemID, &ref.WorkID, &ref.WorkTitle, &ref.FileName, &ref.Folder,
			&ref.Category, &ref.TreeCategory, &ref.SizeBytes, &ref.mtimeNS,
		); err != nil {
			return nil, err
		}
		ref.Likes = likes[ref.ItemID]
		ref.LastLikedAt = lastLiked[ref.ItemID]
		_, ref.Liked = liked[ref.ItemID]
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Rows already follow visible work/ordinal/item order. Count each group once.
	for start := 0; start < len(refs); {
		end := start + 1
		for end < len(refs) && refs[end].WorkID == refs[start].WorkID {
			end++
		}
		for i := start; i < end; i++ {
			refs[i].EpisodeIndex = i - start + 1
			refs[i].EpisodeCount = end - start
		}
		start = end
	}

	switch mode {
	case "", "recommend", "random", "liked":
		if mode == "liked" {
			likedRefs := refs[:0]
			for _, ref := range refs {
				if ref.Liked {
					likedRefs = append(likedRefs, ref)
				}
			}
			refs = likedRefs
		}
		rand.Shuffle(len(refs), func(i, j int) { refs[i], refs[j] = refs[j], refs[i] })
	case "latest":
		sort.SliceStable(refs, func(i, j int) bool {
			if refs[i].mtimeNS != refs[j].mtimeNS {
				return refs[i].mtimeNS > refs[j].mtimeNS
			}
			if refs[i].WorkID != refs[j].WorkID {
				return refs[i].WorkID < refs[j].WorkID
			}
			return refs[i].ItemID < refs[j].ItemID
		})
		if len(refs) > ShortsLatestLimit {
			refs = refs[:ShortsLatestLimit]
		}
	case "hot":
		hot := make([]ShortsVideoRef, 0, len(refs))
		for _, ref := range refs {
			if ref.Likes > 0 {
				hot = append(hot, ref)
			}
		}
		sort.SliceStable(hot, func(i, j int) bool {
			if hot[i].Likes != hot[j].Likes {
				return hot[i].Likes > hot[j].Likes
			}
			if hot[i].LastLikedAt != hot[j].LastLikedAt {
				return hot[i].LastLikedAt > hot[j].LastLikedAt
			}
			if hot[i].mtimeNS != hot[j].mtimeNS {
				return hot[i].mtimeNS > hot[j].mtimeNS
			}
			return hot[i].ItemID < hot[j].ItemID
		})
		refs = hot
	}
	return refs, nil
}

// ShortsLikeStates returns current like totals and the caller's state for a
// batch of visible video item ids. Likes are shared with the detail-page
// reaction endpoints through v2_video_reactions.
func (s *Store) ShortsLikeStates(ctx context.Context, userID int64, itemIDs []string) (map[string]ShortsLikeState, error) {
	result := make(map[string]ShortsLikeState, len(itemIDs))
	if len(itemIDs) == 0 {
		return result, nil
	}
	states, err := s.VideoReactionStates(ctx, userID, itemIDs)
	if err != nil {
		return nil, err
	}
	for _, itemID := range itemIDs {
		state := states[itemID]
		result[itemID] = ShortsLikeState{
			ItemID: itemID,
			Likes:  state.Likes,
			Liked:  state.Reaction == "like",
		}
	}
	return result, nil
}

// SetShortsVideoLike idempotently adds or removes the caller's like for one
// visible video file and returns the resulting visible total. It writes the
// same reaction row used by the detail page, so a dislike set there clears
// the like here and vice versa. Hidden works, cross-work item ids and
// non-video items behave as unknown ids.
func (s *Store) SetShortsVideoLike(ctx context.Context, userID int64, workID, itemID string, liked bool) (*ShortsLikeState, error) {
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
	reactionDB, err := s.requireFavoritesDB()
	if err != nil {
		return nil, err
	}
	if liked {
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := execUserWrite(ctx, reactionDB, userID, `
INSERT INTO v2_video_reactions (user_id, work_id, item_id, reaction, created_at, updated_at)
VALUES (?, ?, ?, 'like', ?, ?)
ON CONFLICT(user_id, item_id) DO UPDATE SET
    work_id = excluded.work_id,
    reaction = 'like',
    updated_at = excluded.updated_at
WHERE v2_video_reactions.reaction <> 'like'`, userID, workID, itemID, now, now); err != nil {
			return nil, err
		}
	} else {
		if _, err := execUserWrite(ctx, reactionDB, userID, `
DELETE FROM v2_video_reactions WHERE user_id = ? AND item_id = ? AND reaction = 'like'`, userID, itemID); err != nil {
			return nil, err
		}
	}
	states, err := s.VideoReactionStates(ctx, userID, []string{itemID})
	if err != nil {
		return nil, err
	}
	state := states[itemID]
	return &ShortsLikeState{
		ItemID: itemID,
		WorkID: workID,
		Likes:  state.Likes,
		Liked:  state.Reaction == "like",
	}, nil
}

func (s *Store) shortsLikeMaps(ctx context.Context, userID int64) (map[string]int, map[string]string, map[string]struct{}, error) {
	likes := map[string]int{}
	lastLiked := map[string]string{}
	liked := map[string]struct{}{}
	if s == nil || s.db == nil {
		return nil, nil, nil, errors.New("v2 store is not open")
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT r.item_id, r.user_id, r.updated_at
FROM v2_video_reactions r
JOIN v2_work_items wi ON wi.item_id = r.item_id AND wi.work_id = r.work_id AND wi.media_type = 'video'
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE r.reaction = 'like' AND `+itemNotHiddenSQL("w", "wi"))
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var itemID, updatedAt string
		var rowUser int64
		if err := rows.Scan(&itemID, &rowUser, &updatedAt); err != nil {
			return nil, nil, nil, err
		}
		likes[itemID]++
		if updatedAt > lastLiked[itemID] {
			lastLiked[itemID] = updatedAt
		}
		if rowUser == userID {
			liked[itemID] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	return likes, lastLiked, liked, nil
}
