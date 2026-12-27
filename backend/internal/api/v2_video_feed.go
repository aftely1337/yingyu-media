package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/nianzhibai/91/backend/internal/v2"
)

const (
	v2VideoFeedDefaultCount = 24
	v2VideoFeedMaxCount     = 60
	v2VideoFeedTTL          = 24 * time.Hour
	v2VideoFeedMaxSessions  = 64
)

var errV2VideoFeedExpired = errors.New("video feed expired")

// V2VideoFeedResponse is one token/cursor page of the home video feed. Every
// item is the same strict-eligible video file DTO used by the flat list;
// feedToken pins an immutable id snapshot so infinite scroll never duplicates
// or skips items, and recommend rounds are deduplicated within the round.
type V2VideoFeedResponse struct {
	Items      []v2.VideoListItemDTO `json:"items"`
	Total      int                   `json:"total"`
	TotalBytes int64                 `json:"totalBytes"`
	FeedToken  string                `json:"feedToken"`
	NextCursor int                   `json:"nextCursor"`
	Complete   bool                  `json:"complete"`
	Kind       string                `json:"kind"`
	Facets     v2.VideoListFacets    `json:"facets"`
}

type v2VideoFeedSession struct {
	reasons    map[string]string
	userID     int64
	key        string
	ids        []string
	total      int
	totalBytes int64
	facets     v2.VideoListFacets
	lastAccess time.Time
}

func (s *Server) v2VideoFeedNow_() time.Time {
	if s.v2VideoFeedNow != nil {
		return s.v2VideoFeedNow()
	}
	return time.Now()
}

func v2VideoFeedKey(kind string, params v2.VideoListParams) string {
	f := params.Search
	return strings.Join([]string{
		kind,
		strings.TrimSpace(params.Query),
		strings.TrimSpace(params.Tag),
		strings.TrimSpace(params.Category),
		strings.TrimSpace(params.TreeCategory),
		strings.TrimSpace(params.SubjectID),
		strings.TrimSpace(params.SeriesID),
		strings.TrimSpace(params.CollectionID),
		strings.TrimSpace(params.Scope),
		strings.TrimSpace(params.Sort),
		strings.TrimSpace(f.Duration),
		strings.TrimSpace(f.Quality),
		strings.TrimSpace(f.Watched),
		strings.TrimSpace(f.Favorite),
		strings.TrimSpace(f.Source),
		strings.TrimSpace(f.Seed),
	}, "\x00")
}

func (s *Server) storeV2VideoFeed(token string, session *v2VideoFeedSession) {
	now := s.v2VideoFeedNow_()
	s.v2VideoFeedMu.Lock()
	defer s.v2VideoFeedMu.Unlock()
	if s.v2VideoFeeds == nil {
		s.v2VideoFeeds = make(map[string]*v2VideoFeedSession)
	}
	for candidate, feed := range s.v2VideoFeeds {
		if now.Sub(feed.lastAccess) >= v2VideoFeedTTL {
			delete(s.v2VideoFeeds, candidate)
		}
	}
	for len(s.v2VideoFeeds) >= v2VideoFeedMaxSessions {
		var oldestToken string
		var oldestAccess time.Time
		for candidateToken, feed := range s.v2VideoFeeds {
			if oldestToken == "" || feed.lastAccess.Before(oldestAccess) {
				oldestToken = candidateToken
				oldestAccess = feed.lastAccess
			}
		}
		if oldestToken == "" {
			break
		}
		delete(s.v2VideoFeeds, oldestToken)
	}
	session.lastAccess = now
	s.v2VideoFeeds[token] = session
}

func (s *Server) loadV2VideoFeed(token string, userID int64, key string) (*v2VideoFeedSession, error) {
	now := s.v2VideoFeedNow_()
	s.v2VideoFeedMu.Lock()
	defer s.v2VideoFeedMu.Unlock()
	for candidate, feed := range s.v2VideoFeeds {
		if now.Sub(feed.lastAccess) >= v2VideoFeedTTL {
			delete(s.v2VideoFeeds, candidate)
		}
	}
	feed := s.v2VideoFeeds[token]
	if feed == nil || feed.userID != userID || feed.key != key {
		return nil, errV2VideoFeedExpired
	}
	feed.lastAccess = now
	return feed, nil
}

// handleV2VideoFeed serves the home feed: recommend (a personalized round per
// new snapshot token, no duplicates across pages), latest (file mtime desc),
// or list (query/tag/category filters plus hot/latest/recent and legacy sorts).
func (s *Server) handleV2VideoFeed(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	if err := v2VideoMediaTypeError(q); err != nil {
		writeV2Error(w, r, err)
		return
	}
	kind := strings.TrimSpace(q.Get("kind"))
	if kind == "" {
		kind = "recommend"
	}
	switch kind {
	case "recommend", "latest", "list":
	default:
		writeV2Error(w, r, fmt.Errorf("%w: unsupported feed kind", v2.ErrInvalidParam))
		return
	}
	count, err := shortsQueryInt(r, "count", v2VideoFeedDefaultCount)
	if err != nil || count < 1 {
		writeV2Error(w, r, fmt.Errorf("%w: invalid feed count", v2.ErrInvalidParam))
		return
	}
	if count > v2VideoFeedMaxCount {
		count = v2VideoFeedMaxCount
	}
	cursor, err := shortsQueryInt(r, "cursor", 0)
	if err != nil || cursor < 0 {
		writeV2Error(w, r, fmt.Errorf("%w: invalid feed cursor", v2.ErrInvalidParam))
		return
	}
	feedToken := strings.TrimSpace(q.Get("feedToken"))
	if len(feedToken) > 128 {
		writeV2Error(w, r, fmt.Errorf("%w: invalid feed token", v2.ErrInvalidParam))
		return
	}
	search := v2WorkSearchFromQuery(q, s.V2VideoCards)
	if !s.applyV2SearchSource(w, r, &search) {
		return
	}
	params := v2.VideoListParams{
		Query:        strings.TrimSpace(q.Get("q")),
		Tag:          strings.TrimSpace(q.Get("tag")),
		Category:     strings.TrimSpace(q.Get("category")),
		TreeCategory: strings.TrimSpace(q.Get("treeCategory")),
		SubjectID:    strings.TrimSpace(q.Get("subjectId")),
		SeriesID:     strings.TrimSpace(q.Get("seriesId")),
		CollectionID: strings.TrimSpace(q.Get("collectionId")),
		Scope:        strings.TrimSpace(q.Get("scope")),
		Sort:         strings.TrimSpace(q.Get("sort")),
		Search:       search,
		UserID:       userID,
	}
	key := v2VideoFeedKey(kind, params)
	if params.Query != "" {
		key += fmt.Sprintf("/folders/%d", folderRevision.Load())
	}

	var session *v2VideoFeedSession
	if feedToken == "" {
		if cursor != 0 {
			writeV2Error(w, r, fmt.Errorf("%w: feed cursor requires a feed token", v2.ErrInvalidParam))
			return
		}
		built, err := store.BuildVisibleVideoFeed(r.Context(), params, kind)
		if err != nil {
			writeV2Error(w, r, err)
			return
		}
		session = &v2VideoFeedSession{
			userID:     userID,
			key:        key,
			ids:        built.IDs,
			reasons:    built.Reasons,
			total:      built.Total,
			totalBytes: built.TotalBytes,
			facets:     built.Facets,
		}
		if len(session.ids) > 0 {
			feedToken, err = newShortsFeedToken()
			if err != nil {
				writeErr(w, r, http.StatusInternalServerError, err)
				return
			}
			s.storeV2VideoFeed(feedToken, session)
		}
	} else {
		session, err = s.loadV2VideoFeed(feedToken, userID, key)
		if err != nil {
			writeErr(w, r, http.StatusGone, err)
			return
		}
	}
	if cursor > len(session.ids) {
		writeV2Error(w, r, fmt.Errorf("%w: feed cursor is outside the feed", v2.ErrInvalidParam))
		return
	}
	end := cursor + count
	if end > len(session.ids) {
		end = len(session.ids)
	}
	ids := session.ids[cursor:end]
	items, err := store.ListVisibleVideosByIDs(r.Context(), userID, ids)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	if s.V2VideoCards != nil {
		s.V2VideoCards.Enrich(items)
	}
	for i := range items {
		items[i].Reason = session.reasons[items[i].ItemID]
	}
	if items == nil {
		items = []v2.VideoListItemDTO{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, V2VideoFeedResponse{
		Items:      items,
		Total:      session.total,
		TotalBytes: session.totalBytes,
		FeedToken:  feedToken,
		NextCursor: end,
		Complete:   end >= len(session.ids),
		Kind:       kind,
		Facets:     session.facets,
	})
}
