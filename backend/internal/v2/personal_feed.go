package v2

import (
	"context"
	"math/rand/v2"
	"sort"
)

// Rank only an unfiltered recommendation round. The feed token freezes both
// order and explanations; the normal page lookup still rechecks visibility.
func (s *Store) personalRound(ctx context.Context, uid int64, where string, feed *VisibleVideoFeed) error {
	type candidate struct {
		id, work, author, category, reason string
		score                              int
		seen, disliked                     bool
	}
	authors, categories, favorites := map[string]int{}, map[string]int{}, map[string]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT w.work_id,w.subject_id,w.category
 FROM v2_image_favorites f JOIN v2_works w ON w.work_id=f.work_id AND w.kind='work'
 WHERE f.user_id=? AND `+workNotHiddenSQL("w")+` AND (f.item_id='work:'||w.work_id OR EXISTS
 (SELECT 1 FROM v2_work_items i WHERE i.work_id=w.work_id AND i.item_id=f.item_id AND `+itemNotHiddenSQL("w", "i")+`))`, uid)
	if err != nil {
		return err
	}
	for rows.Next() {
		var work, author, category string
		if err := rows.Scan(&work, &author, &category); err != nil {
			rows.Close()
			return err
		}
		favorites[work] = true
		if author != "" {
			authors[author] += 6
		}
		categories[category] += 2
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	rows, err = s.db.QueryContext(ctx, `SELECT wi.item_id,w.work_id,w.subject_id,w.category,COALESCE(p.position_ms,0),COALESCE(p.duration_ms,0),COALESCE(p.finished,0),COALESCE(r.reaction,'' ) `+videoListFrom+`
 LEFT JOIN v2_video_reactions r ON r.user_id=? AND r.work_id=w.work_id AND r.item_id=wi.item_id WHERE `+where, uid, uid)
	if err != nil {
		return err
	}
	defer rows.Close()
	pool := make([]candidate, 0, feed.Total)
	for rows.Next() {
		var c candidate
		var pos, dur int64
		var finished int
		var reaction string
		if err := rows.Scan(&c.id, &c.work, &c.author, &c.category, &pos, &dur, &finished, &reaction); err != nil {
			return err
		}
		weight := 0
		switch {
		case reaction == "dislike":
			c.disliked = true
			weight = -6
		case reaction == "like":
			weight = 6
		case finished == 1 || dur > 0 && pos >= dur*9/10:
			weight = 4
		case pos > 0 && pos <= 10000 && dur >= 60000:
			weight = -1
		case pos > 10000:
			weight = 2
		}
		c.seen = pos > 0 || finished == 1
		if c.author != "" {
			authors[c.author] += weight
		}
		categories[c.category] += weight
		pool = append(pool, c)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rand.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
	for i := range pool {
		c := &pool[i]
		a, k := authors[c.author], categories[c.category]
		c.score = min(16, max(-16, a))*2 + min(6, max(-6, k))
		c.reason = "随机探索"
		if k > 0 {
			c.reason = "常看或收藏的类型"
		}
		if a > 0 {
			c.reason = "偏好作者"
		}
		if favorites[c.work] {
			c.score += 12
			c.reason = "收藏作品"
		}
		if c.seen {
			c.score -= 40
			c.reason = "看过的内容"
		}
		if c.disliked {
			c.score = -100
			c.reason = "已点踩 · 降至末尾"
		}
	}
	sort.SliceStable(pool, func(i, j int) bool { return pool[i].score > pool[j].score })
	// First pass across works prevents a long series monopolising the front.
	seen := map[string]bool{}
	var first, rest, negative []candidate
	for _, c := range pool {
		switch {
		case c.disliked:
			negative = append(negative, c)
		case seen[c.work]:
			rest = append(rest, c)
		default:
			first = append(first, c)
			seen[c.work] = true
		}
	}
	feed.Reasons = make(map[string]string, len(pool))
	for i := range first {
		if i%5 == 4 && i+1 < len(first) {
			j := i + rand.IntN(len(first)-i)
			first[i], first[j] = first[j], first[i]
			first[i].reason = "换个口味"
		}
	}
	for _, group := range [][]candidate{first, rest, negative} {
		for _, c := range group {
			feed.IDs = append(feed.IDs, c.id)
			feed.Reasons[c.id] = c.reason
		}
	}
	return nil
}
