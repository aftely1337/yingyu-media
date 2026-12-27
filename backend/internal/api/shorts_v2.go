package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nianzhibai/91/backend/internal/v2"
)

const (
	v2ShortsDefaultBatch = 5
	v2ShortsMaxBatch     = 20
	v2ShortsFeedTTL      = 24 * time.Hour
	v2ShortsMaxSessions  = 64
)

// V2ShortsItemDTO is one authenticated, strictly eligible video file for the
// immersive shorts page. Every media URL points back at this service's V2
// endpoints; stored library paths are never included.
type V2ShortsItemDTO struct {
	ID               string `json:"id"`
	WorkID           string `json:"workId"`
	ItemID           string `json:"itemId"`
	Href             string `json:"href"`
	Title            string `json:"title"`
	Thumbnail        string `json:"thumbnail"`
	Poster           string `json:"poster"`
	BackgroundPoster string `json:"backgroundPoster,omitempty"`
	VideoSrc         string `json:"videoSrc"`
	PlaybackURL      string `json:"playbackUrl"`
	SourceLabel      string `json:"sourceLabel"`
	Likes            int    `json:"likes"`
	Liked            bool   `json:"liked"`
	SizeBytes        int64  `json:"sizeBytes,omitempty"`
	FeedCursor       int    `json:"feedCursor"`
	Category         string `json:"category"`
	TreeCategory     string `json:"treeCategory"`
	FileName         string `json:"fileName"`
	Folder           string `json:"folder"`
	EpisodeIndex     int    `json:"episodeIndex"`
	EpisodeCount     int    `json:"episodeCount"`
}

type v2ShortsFeedResponse struct {
	Items         []V2ShortsItemDTO `json:"items"`
	Total         int               `json:"total"`
	FeedToken     string            `json:"feedToken"`
	NextCursor    int               `json:"nextCursor"`
	RoundComplete bool              `json:"roundComplete"`
}

type v2ShortsFeedSession struct {
	userID     int64
	refs       []v2.ShortsVideoRef
	served     int
	mode       string
	lastAccess time.Time
}

func (s *Server) v2ShortsNow() time.Time {
	if s.v2ShortsFeedNow != nil {
		return s.v2ShortsFeedNow()
	}
	return time.Now()
}

func (s *Server) storeV2ShortsFeed(token string, userID int64, mode string, refs []v2.ShortsVideoRef) {
	now := s.v2ShortsNow()
	s.v2ShortsFeedMu.Lock()
	defer s.v2ShortsFeedMu.Unlock()
	if s.v2ShortsFeeds == nil {
		s.v2ShortsFeeds = make(map[string]*v2ShortsFeedSession)
	}
	s.pruneV2ShortsFeedsLocked(now)
	for len(s.v2ShortsFeeds) >= v2ShortsMaxSessions {
		var oldestToken string
		var oldestAccess time.Time
		for candidateToken, feed := range s.v2ShortsFeeds {
			if oldestToken == "" || feed.lastAccess.Before(oldestAccess) {
				oldestToken = candidateToken
				oldestAccess = feed.lastAccess
			}
		}
		if oldestToken == "" {
			break
		}
		delete(s.v2ShortsFeeds, oldestToken)
	}
	s.v2ShortsFeeds[token] = &v2ShortsFeedSession{
		userID:     userID,
		refs:       refs,
		mode:       mode,
		lastAccess: now,
	}
}

func (s *Server) loadV2ShortsFeed(token string, userID int64, mode string) ([]v2.ShortsVideoRef, error) {
	now := s.v2ShortsNow()
	s.v2ShortsFeedMu.Lock()
	defer s.v2ShortsFeedMu.Unlock()
	s.pruneV2ShortsFeedsLocked(now)
	feed := s.v2ShortsFeeds[token]
	if feed == nil || feed.userID != userID || feed.mode != mode {
		return nil, errShortsFeedExpired
	}
	feed.lastAccess = now
	return feed.refs, nil
}

func (s *Server) pruneV2ShortsFeedsLocked(now time.Time) {
	for token, feed := range s.v2ShortsFeeds {
		if now.Sub(feed.lastAccess) >= v2ShortsFeedTTL {
			delete(s.v2ShortsFeeds, token)
		}
	}
}

// A delivered page provides a boundary cooldown only. Resolve actual playback
// hints against the caller's unexpired snapshots without extending their TTL.
func (s *Server) shortsRecommendationContext(userID int64, hints string) (v2.ShortsVideoRef, map[string]string) {
	s.v2ShortsFeedMu.Lock()
	defer s.v2ShortsFeedMu.Unlock()
	s.pruneV2ShortsFeedsLocked(s.v2ShortsNow())
	var latest *v2ShortsFeedSession
	for _, feed := range s.v2ShortsFeeds {
		if feed.userID == userID && feed.mode == "recommend" && feed.served > 0 && (latest == nil || feed.lastAccess.After(latest.lastAccess)) {
			latest = feed
		}
	}
	var previous v2.ShortsVideoRef
	if latest != nil {
		previous = latest.refs[latest.served-1]
	}
	seen := make(map[string]string)
	if len(hints) > 4096 || strings.Count(hints, ",") >= 64 {
		return previous, seen
	}
	for hint := range strings.SplitSeq(hints, ",") {
		token, raw, ok := strings.Cut(hint, ":")
		feed := s.v2ShortsFeeds[token]
		if !ok || feed == nil || feed.userID != userID {
			continue
		}
		cursor, err := strconv.Atoi(raw)
		if err != nil || cursor < 1 || cursor > len(feed.refs) {
			continue
		}
		ref := feed.refs[cursor-1]
		seen[ref.ItemID] = ref.WorkID
	}
	return previous, seen
}

// handleV2ShortsNext serves an idempotent token/cursor shorts snapshot over
// the same strict-eligible video items used by the flat grid and playback.
// A new token ranks playable video files for recommend, keeps the
// newest 100 for latest, or keeps liked videos ordered by likes for hot.
func (s *Server) handleV2ShortsNext(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	mode := strings.TrimSpace(r.URL.Query().Get("mode"))
	if mode == "" {
		mode = "recommend"
	}
	switch mode {
	case "recommend", "random", "liked", "latest", "hot":
	default:
		writeErr(w, r, http.StatusBadRequest, errors.New("invalid shorts mode"))
		return
	}
	count, err := shortsQueryInt(r, "count", v2ShortsDefaultBatch)
	if err != nil || count < 1 {
		writeErr(w, r, http.StatusBadRequest, errors.New("invalid shorts count"))
		return
	}
	if count > v2ShortsMaxBatch {
		count = v2ShortsMaxBatch
	}
	cursor, err := shortsQueryInt(r, "cursor", 0)
	if err != nil || cursor < 0 {
		writeErr(w, r, http.StatusBadRequest, errors.New("invalid shorts cursor"))
		return
	}
	feedToken := strings.TrimSpace(r.URL.Query().Get("feedToken"))
	if len(feedToken) > 128 {
		writeErr(w, r, http.StatusBadRequest, errors.New("invalid shorts feed token"))
		return
	}

	var refs []v2.ShortsVideoRef
	if feedToken == "" {
		if cursor != 0 {
			writeErr(w, r, http.StatusBadRequest, errors.New("shorts cursor requires a feed token"))
			return
		}
		refs, err = store.ListShortsCandidates(r.Context(), userID, mode)
		if err != nil {
			writeV2Error(w, r, err)
			return
		}
		// Drop entries whose media file is missing or unreadable before the
		// snapshot is frozen so total and paging describe playable items.
		if len(refs) > 0 {
			playable := make([]v2.ShortsVideoRef, 0, len(refs))
			for _, ref := range refs {
				if s.v2ShortsItemPlayable(r.Context(), ref) {
					playable = append(playable, ref)
				}
			}
			refs = playable
		}
		if len(refs) > 0 {
			if mode == "recommend" {
				previous, seen := s.shortsRecommendationContext(userID, r.Header.Get("X-Shorts-Seen"))
				if err := store.RankShorts(r.Context(), userID, refs, previous, seen); err != nil {
					writeV2Error(w, r, err)
					return
				}
				if r.URL.Query().Get("likedLast") == "true" {
					// Preserve the existing ranking within each group and freeze it for paging.
					sort.SliceStable(refs, func(i, j int) bool { return !refs[i].Liked && refs[j].Liked })
				}
			}
			feedToken, err = newShortsFeedToken()
			if err != nil {
				writeErr(w, r, http.StatusInternalServerError, err)
				return
			}
			s.storeV2ShortsFeed(feedToken, userID, mode, refs)
		}
	} else {
		refs, err = s.loadV2ShortsFeed(feedToken, userID, mode)
		if err != nil {
			writeErr(w, r, http.StatusGone, err)
			return
		}
	}
	if cursor > len(refs) {
		writeErr(w, r, http.StatusBadRequest, errors.New("shorts cursor is outside the feed"))
		return
	}

	items := make([]V2ShortsItemDTO, 0, count)
	nextCursor := cursor
	for nextCursor < len(refs) && len(items) < count {
		ref := refs[nextCursor]
		nextCursor++
		if !s.v2ShortsItemPlayable(r.Context(), ref) {
			continue
		}
		items = append(items, mapV2ShortsItem(ref, nextCursor))
	}

	if len(items) > 0 {
		ids := make([]string, len(items))
		for i := range items {
			ids[i] = items[i].ItemID
		}
		states, err := store.ShortsLikeStates(r.Context(), userID, ids)
		if err != nil {
			writeV2Error(w, r, err)
			return
		}
		for i := range items {
			if state, ok := states[items[i].ItemID]; ok {
				items[i].Likes = state.Likes
				items[i].Liked = state.Liked
			}
		}
	}

	if mode == "liked" {
		liked := items[:0]
		for _, item := range items {
			if item.Liked {
				liked = append(liked, item)
			}
		}
		if len(liked) == 0 && len(items) > 0 && nextCursor < len(refs) {
			writeErr(w, r, http.StatusGone, errShortsFeedExpired)
			return
		}
		items = liked
	}
	if len(items) > 0 {
		s.v2ShortsFeedMu.Lock()
		if feed := s.v2ShortsFeeds[feedToken]; feed != nil {
			feed.served = max(feed.served, items[len(items)-1].FeedCursor)
		}
		s.v2ShortsFeedMu.Unlock()
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, v2ShortsFeedResponse{
		Items:         items,
		Total:         len(refs),
		FeedToken:     feedToken,
		NextCursor:    nextCursor,
		RoundComplete: nextCursor >= len(refs),
	})
}

func (s *Server) v2ShortsItemPlayable(ctx context.Context, ref v2.ShortsVideoRef) bool {
	if s.V2Video != nil {
		return s.V2Video.CheckVisibleVideo(ctx, ref.WorkID, ref.ItemID) == nil
	}
	if s.V2 == nil {
		return false
	}
	_, err := s.V2.GetVisibleVideoSource(ctx, ref.WorkID, ref.ItemID)
	return err == nil
}

func mapV2ShortsItem(ref v2.ShortsVideoRef, feedCursor int) V2ShortsItemDTO {
	workID := url.PathEscape(ref.WorkID)
	itemID := url.PathEscape(ref.ItemID)
	coverURL := "/api/works/" + workID + "/items/" + itemID + "/video/cover"
	title := ref.WorkTitle
	if ref.EpisodeCount > 1 && ref.FileName != "" {
		title = ref.WorkTitle + " · " + ref.FileName
	}
	return V2ShortsItemDTO{
		ID:               ref.ItemID,
		WorkID:           ref.WorkID,
		ItemID:           ref.ItemID,
		Href:             "/library/works/" + workID + "?play=1&item=" + itemID,
		Title:            title,
		Thumbnail:        coverURL,
		Poster:           coverURL,
		BackgroundPoster: coverURL,
		VideoSrc:         "/p/v2/" + workID + "/" + itemID,
		PlaybackURL:      "/api/works/" + workID + "/items/" + itemID + "/playback",
		SourceLabel:      "本地",
		SizeBytes:        ref.SizeBytes,
		FeedCursor:       feedCursor,
		Category:         ref.Category,
		TreeCategory:     ref.TreeCategory,
		FileName:         ref.FileName,
		Folder:           ref.Folder,
		EpisodeIndex:     ref.EpisodeIndex,
		EpisodeCount:     ref.EpisodeCount,
	}
}

func (s *Server) handleV2SetVideoLike(w http.ResponseWriter, r *http.Request) {
	s.handleV2ShortsLike(w, r, true)
}

func (s *Server) handleV2DeleteVideoLike(w http.ResponseWriter, r *http.Request) {
	s.handleV2ShortsLike(w, r, false)
}

func (s *Server) handleV2ShortsLike(w http.ResponseWriter, r *http.Request, liked bool) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	state, err := store.SetShortsVideoLike(
		r.Context(),
		userID,
		routeParam(r, "id"),
		routeParam(r, "itemId"),
		liked,
	)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, state)
}
