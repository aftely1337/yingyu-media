package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/nianzhibai/91/backend/internal/v2"
)

type v2VideoReactionInput struct {
	Reaction string `json:"reaction"`
}

// handleV2VideoReaction returns the shared like/dislike counts and the caller's
// current reaction for one visible video item.
func (s *Server) handleV2VideoReaction(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	state, err := store.GetVideoReaction(r.Context(), userID, routeParam(r, "id"), routeParam(r, "itemId"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, state)
}

// handleV2SetVideoReaction sets or clears ("") the caller's reaction for one
// visible video item. The same store powers shorts likes, so both surfaces
// stay in sync.
func (s *Server) handleV2SetVideoReaction(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	var input v2VideoReactionInput
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<16))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeV2Error(w, r, errors.Join(v2.ErrInvalidParam, err))
		return
	}
	state, err := store.SetVideoReaction(r.Context(), userID, routeParam(r, "id"), routeParam(r, "itemId"), input.Reaction)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, state)
}

// handleV2VideoRecommendations returns the related-video rail for a visible
// work, ranked by shared series/collection/author/tree/category signals.
func (s *Server) handleV2VideoRecommendations(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	limit, err := parseQueryInt(r.URL.Query(), "limit", 12)
	if err != nil || limit < 1 {
		writeV2Error(w, r, errors.Join(v2.ErrInvalidParam, err))
		return
	}
	result, err := store.GetVideoRecommendations(r.Context(), userID, routeParam(r, "id"), limit)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleRelatedMedia(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	if _, ok := s.v2UserID(w, r); !ok {
		return
	}
	result, err := store.RelatedMedia(r.Context(), routeParam(r, "id"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}
