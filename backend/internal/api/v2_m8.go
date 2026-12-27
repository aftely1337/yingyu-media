package api

import (
	"net/http"
)

// noStoreV2Home sets the private no-store policy before authentication so
// unauthorized and failed responses are never cached either.
func noStoreV2Home(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// handleV2Home serves the V2 home payload. Recommendations come from the
// strict-eligible display tables; favorites and continue entries are scoped to
// the authenticated user. The response is private and never cached.
func (s *Server) handleV2Home(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	result, err := store.GetHome(r.Context(), userID)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
