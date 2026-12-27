package api

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"

	"github.com/nianzhibai/91/backend/internal/monitor"
	"github.com/nianzhibai/91/backend/internal/v2"
)

func (s *Server) v2VideoCards(w http.ResponseWriter, r *http.Request) (*v2.VideoCardService, bool) {
	if s.V2VideoCards == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("v2 video card service is not configured"))
		return nil, false
	}
	return s.V2VideoCards, true
}

// handleV2VideoList returns one page of the flat visible video grid. Every
// visible video file of every visible work appears once, including mixed works
// and works with several folders. Filters, counts and pagination share the
// same strict-eligible SQL conditions as playback.
func (s *Server) handleV2VideoList(w http.ResponseWriter, r *http.Request) {
	defer s.listTime.Start(monitor.List)()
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
	page, pageSize, err := parseQueryPage(q)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	search := v2WorkSearchFromQuery(q, s.V2VideoCards)
	if !s.applyV2SearchSource(w, r, &search) {
		return
	}
	params := v2.VideoListParams{
		Query:        q.Get("q"),
		Tag:          q.Get("tag"),
		Category:     q.Get("category"),
		TreeCategory: q.Get("treeCategory"),
		SubjectID:    q.Get("subjectId"),
		SeriesID:     q.Get("seriesId"),
		CollectionID: q.Get("collectionId"),
		Scope:        q.Get("scope"),
		Sort:         q.Get("sort"),
		Search:       search,
		Page:         page,
		PageSize:     pageSize,
		UserID:       userID,
	}
	var result *v2.VideoListResult
	if s.V2VideoCards != nil {
		result, err = s.V2VideoCards.List(r.Context(), params)
	} else {
		result, err = store.ListVisibleVideos(r.Context(), params)
	}
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

// handleV2VideoItemCover serves one visible video file's per-item cover. It
// never substitutes a folder-wide cover; unavailable covers return 404.
func (s *Server) handleV2VideoItemCover(w http.ResponseWriter, r *http.Request) {
	defer s.coverTime.Start(monitor.Cover)()
	cards, ok := s.v2VideoCards(w, r)
	if !ok {
		return
	}
	data, err := cards.Cover(r.Context(), routeParam(r, "id"), routeParam(r, "itemId"))
	if err == nil {
		// Revalidate only after authorization, visibility and manual cover resolution.
		if r.URL.Query().Get("revalidate") == "1" {
			userID, ok := s.v2UserID(w, r)
			if !ok {
				return
			}
			sum := sha256.New()
			fmt.Fprintf(sum, "%d:", userID)
			sum.Write(data)
			w.Header().Set("ETag", fmt.Sprintf(`"%x"`, sum.Sum(nil)))
		}
		writeV2Image(w, r, data, "image/jpeg")
		return
	}
	if r.Context().Err() != nil {
		return
	}
	switch {
	case errors.Is(err, v2.ErrNotFound),
		errors.Is(err, v2.ErrVideoCoverUnavailable),
		errors.Is(err, v2.ErrVideoUnavailable),
		errors.Is(err, v2.ErrImageUnavailable):
		writeV2ImageNotFound(w, r)
	default:
		writeV2Error(w, r, err)
	}
}

// handleV2VideoItemMeta returns the on-demand duration state of one visible
// video file. Probing is limited-concurrency and cached by file signature.
func (s *Server) handleV2VideoItemMeta(w http.ResponseWriter, r *http.Request) {
	cards, ok := s.v2VideoCards(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	result, err := cards.Meta(r.Context(), userID, routeParam(r, "id"), routeParam(r, "itemId"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}
