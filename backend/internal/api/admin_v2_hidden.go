package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

type adminV2HideInput struct {
	Reason string `json:"reason"`
}

func (a *AdminServer) handleAdminV2HiddenList(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	entries, err := store.ListHidden(r.Context())
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": entries, "total": len(entries)})
}

func (a *AdminServer) handleAdminV2HideWork(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	var input adminV2HideInput
	if !decodeAdminV2OptionalJSON(w, r, &input) {
		return
	}
	result, err := store.HideWork(r.Context(), chi.URLParam(r, "workId"), input.Reason, a.adminActor(r.Context()))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2RestoreWork(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	result, err := store.RestoreWork(r.Context(), chi.URLParam(r, "workId"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2HideItem(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	var input adminV2HideInput
	if !decodeAdminV2OptionalJSON(w, r, &input) {
		return
	}
	result, err := store.HideVideoItem(
		r.Context(), chi.URLParam(r, "workId"), chi.URLParam(r, "itemId"), input.Reason, a.adminActor(r.Context()),
	)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2RestoreItem(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	result, err := store.RestoreVideoItem(r.Context(), chi.URLParam(r, "workId"), chi.URLParam(r, "itemId"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
