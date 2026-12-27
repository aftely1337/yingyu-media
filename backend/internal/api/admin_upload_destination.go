package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
)

type uploadDestinationResponse struct {
	Current      UploadDestinationState    `json:"current"`
	Destinations []UploadDestinationOption `json:"destinations"`
}

type uploadDestinationRequest struct {
	DriveID string `json:"driveId"`
	DirID   string `json:"dirId"`
}

func (a *AdminServer) handleListUploadDestinations(w http.ResponseWriter, r *http.Request) {
	if a.ListUploadDestinations == nil || a.GetUploadDestination == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("upload destinations are not configured"))
		return
	}
	destinations, err := a.ListUploadDestinations(r.Context())
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err)
		return
	}
	current, err := a.GetUploadDestination(r.Context())
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err)
		return
	}
	if destinations == nil {
		destinations = []UploadDestinationOption{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, uploadDestinationResponse{
		Current:      current,
		Destinations: destinations,
	})
}

func (a *AdminServer) handleListUploadDestinationDirs(w http.ResponseWriter, r *http.Request) {
	if a.ListUploadDestinationDirs == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("upload destination browsing is not configured"))
		return
	}
	driveID := strings.TrimSpace(chi.URLParam(r, "id"))
	if driveID == "" {
		writeErr(w, r, http.StatusBadRequest, errors.New("drive id is required"))
		return
	}
	entries, err := a.ListUploadDestinationDirs(r.Context(), driveID, r.URL.Query().Get("parent"))
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err)
		return
	}
	if entries == nil {
		entries = []DriveDirEntry{}
	}
	writeJSON(w, http.StatusOK, entries)
}

func (a *AdminServer) handleSetUploadDestination(w http.ResponseWriter, r *http.Request) {
	if a.SetUploadDestination == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("upload destinations are not configured"))
		return
	}
	var body uploadDestinationRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("request body must contain one JSON object")
		}
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(body.DriveID) == "" {
		writeErr(w, r, http.StatusBadRequest, errors.New("drive id is required"))
		return
	}
	state, err := a.SetUploadDestination(r.Context(), body.DriveID, body.DirID)
	if err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, state)
}
