package api

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/nianzhibai/91/backend/internal/v2"
)

func (s *Server) handleV2ComicStructure(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	result, err := store.GetComic(r.Context(), routeParam(r, "id"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleV2ComicPages(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	offset, err := parseQueryInt(q, "offset", 0)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	limit, err := parseQueryInt(q, "limit", v2.ComicPageWindowDefault)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	result, err := store.ListComicPages(r.Context(), routeParam(r, "id"), offset, limit)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleV2ComicProgress(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	result, err := store.GetComicProgress(r.Context(), userID, routeParam(r, "id"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleV2SaveComicProgress(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	var input v2.ComicProgressInput
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeV2Error(w, r, fmt.Errorf("%w: invalid progress body", v2.ErrInvalidParam))
		return
	}
	result, err := store.SaveComicProgress(r.Context(), userID, routeParam(r, "id"), input)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleV2ComicProgressList(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	page, pageSize, err := parseQueryPage(q)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	result, err := store.ListComicProgress(r.Context(), userID, page, pageSize)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}
