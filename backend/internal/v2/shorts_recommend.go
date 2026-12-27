package v2

import (
	"container/heap"
	"context"
	"math/rand/v2"
)

// RankShorts reorders one shuffled, playable snapshot. Only progress matching
// both current IDs can influence the order, even after a library reimport.
func (s *Store) RankShorts(ctx context.Context, userID int64, refs []ShortsVideoRef, previous ShortsVideoRef, seen map[string]string) error {
	if len(refs) < 2 {
		return nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT item_id, work_id, 1, 0 FROM v2_video_progress
 WHERE user_id=? AND (finished=1 OR position_ms>0) UNION ALL
 SELECT item_id,work_id,completion,less FROM v2_shorts_feedback WHERE user_id=?`, userID, userID)
	if err != nil {
		return err
	}
	defer rows.Close()
	if seen == nil {
		seen = make(map[string]string)
	}
	type key struct{ item, work string }
	type preference struct{ complete, reduced bool }
	flags := make(map[key]preference)
	for rows.Next() {
		var item, work string
		var completion, less int
		if err := rows.Scan(&item, &work, &completion, &less); err != nil {
			return err
		}
		if completion == 2 || less != 0 {
			flags[key{item, work}] = preference{completion == 2, less != 0}
		}
		if _, played := seen[item]; completion > 0 && !played {
			seen[item] = work
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i, r := range refs {
		f := flags[key{r.ItemID, r.WorkID}]
		refs[i].mostlyWatched = f.complete
		refs[i].reduced = f.reduced
	}
	orderShorts(refs, seen, previous)
	return nil
}

type shortsWork struct {
	fresh, watched           []int
	freshTotal, watchedTotal int
	affinity                 int
	penalty                  int
	priority                 float64
}

// Spread each work's episodes over the round. Within each slot, bias the
// random draw toward works the account liked or started watching.
func (w *shortsWork) schedule() {
	total, remaining := w.freshTotal, len(w.fresh)
	if remaining == 0 {
		total, remaining = w.watchedTotal, len(w.watched)
	}
	offset := rand.Float64() / float64(1+w.affinity)
	w.priority = (float64(total-remaining) + offset) / float64(total)
}

type shortsWorks []*shortsWork

func (h shortsWorks) Len() int { return len(h) }
func (h shortsWorks) Less(i, j int) bool {
	a, b := h[i], h[j]
	if (len(a.fresh) > 0) != (len(b.fresh) > 0) {
		return len(a.fresh) > 0
	}
	if a.penalty != b.penalty {
		return a.penalty < b.penalty
	}
	return a.priority < b.priority
}
func (h shortsWorks) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *shortsWorks) Push(x any)   { *h = append(*h, x.(*shortsWork)) }
func (h *shortsWorks) Pop() any {
	last := len(*h) - 1
	w := (*h)[last]
	*h = (*h)[:last]
	return w
}

func orderShorts(refs []ShortsVideoRef, seen map[string]string, previous ShortsVideoRef) {
	groups := make(map[string]*shortsWork)
	reducedCategories := make(map[string]bool)
	likedCategories := make(map[string]bool)
	for i, r := range refs {
		w := groups[r.WorkID]
		if w == nil {
			w = &shortsWork{}
			groups[r.WorkID] = w
		}
		if seen[r.ItemID] == r.WorkID {
			w.watched = append(w.watched, i)
			w.affinity = max(w.affinity, 1)
		} else {
			w.fresh = append(w.fresh, i)
		}
		if r.reduced {
			w.penalty = 2
			if r.TreeCategory != "" {
				reducedCategories[r.TreeCategory] = true
			}
		}
		if r.Liked || r.mostlyWatched {
			w.affinity = max(w.affinity, 2)
			if r.Liked {
				w.affinity = 3
			}
			if r.TreeCategory != "" {
				likedCategories[r.TreeCategory] = true
			}
		}
	}
	// Hold the previous work out for one pick, including across rounds. When
	// only one work remains, keep serving it instead of discarding episodes.
	var available shortsWorks
	held := groups[previous.WorkID]
	for _, w := range groups {
		w.freshTotal, w.watchedTotal = len(w.fresh), len(w.watched)
		indices := w.fresh
		if len(indices) == 0 {
			indices = w.watched
		}
		category := refs[indices[0]].TreeCategory
		if reducedCategories[category] {
			w.penalty = max(w.penalty, 1)
		}
		if likedCategories[category] {
			w.affinity = max(w.affinity, 1)
		}
		w.schedule()
		if w != held {
			available = append(available, w)
		}
	}
	heap.Init(&available)
	result := make([]ShortsVideoRef, 0, len(refs))
	for len(result) < len(refs) {
		w := held
		// Prefer unseen episodes even when all other works are exhausted.
		if len(available) > 0 && (held == nil || len(held.fresh) == 0 || len(available[0].fresh) > 0) {
			w = heap.Pop(&available).(*shortsWork)
			if held != nil {
				heap.Push(&available, held)
			}
		}
		if len(w.fresh) > 0 {
			result = append(result, refs[w.fresh[0]])
			w.fresh = w.fresh[1:]
		} else {
			result = append(result, refs[w.watched[0]])
			w.watched = w.watched[1:]
		}
		held = nil
		if len(w.fresh)+len(w.watched) > 0 {
			w.schedule()
			held = w
		}
	}
	// When the last item is the only unseen choice, allow one replay first.
	if len(result) > 1 && result[0].ItemID == previous.ItemID {
		result[0], result[1] = result[1], result[0]
	}
	copy(refs, result)
}
