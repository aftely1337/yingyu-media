package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

func (s *Server) handleShortsFeedback(w http.ResponseWriter, r *http.Request) {
	if s.GetIsolatedPreview != nil && s.GetIsolatedPreview() {
		http.NotFound(w, r)
		return
	}
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	uid, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	var input struct {
		FeedToken string
		Cursor    int
		Action    string
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF || len(input.FeedToken) != 32 || input.Cursor < 1 {
		writeErr(w, r, http.StatusBadRequest, errors.New("invalid shorts feedback"))
		return
	}
	// Serialize reset with validation and writes so delayed reports cannot recreate cleared rows.
	if input.Action == "reset" {
		s.shortsFeedbackMu.Lock()
		defer s.shortsFeedbackMu.Unlock()
	} else {
		s.shortsFeedbackMu.RLock()
		defer s.shortsFeedbackMu.RUnlock()
	}
	s.v2ShortsFeedMu.Lock()
	s.pruneV2ShortsFeedsLocked(s.v2ShortsNow())
	feed := s.v2ShortsFeeds[input.FeedToken]
	if feed == nil || feed.userID != uid || input.Cursor > feed.served {
		s.v2ShortsFeedMu.Unlock()
		writeErr(w, r, http.StatusGone, errShortsFeedExpired)
		return
	}
	ref := feed.refs[input.Cursor-1]
	s.v2ShortsFeedMu.Unlock()
	if input.Action == "reset" {
		if err := store.ResetShortsFeedback(r.Context(), uid); err != nil {
			writeV2Error(w, r, err)
			return
		}
		s.v2ShortsFeedMu.Lock()
		for token, session := range s.v2ShortsFeeds {
			if session.userID == uid {
				delete(s.v2ShortsFeeds, token)
			}
		}
		s.v2ShortsFeedMu.Unlock()
	} else {
		if !s.v2ShortsItemPlayable(r.Context(), ref) {
			http.NotFound(w, r)
			return
		}
		if err := store.RecordShortsFeedback(r.Context(), uid, ref, input.Action); err != nil {
			writeV2Error(w, r, err)
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, struct{}{})
}
