package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/nianzhibai/91/backend/internal/monitor"
	"github.com/nianzhibai/91/backend/internal/v2"
)

func (s *Server) v2VideoService(w http.ResponseWriter, r *http.Request) (*v2.VideoService, bool) {
	if s.V2Video == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("v2 video service is not configured"))
		return nil, false
	}
	return s.V2Video, true
}

func (s *Server) handleV2VideoWork(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	result, err := store.GetVideoWork(r.Context(), userID, routeParam(r, "id"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleV2VideoProgress(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	result, err := store.GetVideoProgress(r.Context(), userID, routeParam(r, "id"), routeParam(r, "itemId"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleV2SaveVideoProgress(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	// A queued save may outlive a cookie change in another tab. Only the
	// authenticated session determines the user; the header can only veto.
	if expected := r.Header.Get("X-Progress-User"); expected != "" && expected != strconv.FormatInt(userID, 10) {
		writeErr(w, r, http.StatusForbidden, errors.New("progress account changed"))
		return
	}
	var input v2.VideoProgressInput
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeV2Error(w, r, fmt.Errorf("%w: invalid progress body", v2.ErrInvalidParam))
		return
	}
	result, err := store.SaveVideoProgress(r.Context(), userID, routeParam(r, "id"), routeParam(r, "itemId"), input)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleV2VideoProgressList(w http.ResponseWriter, r *http.Request) {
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
	result, err := store.ListVideoProgress(r.Context(), userID, page, pageSize)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleV2VideoPlayback(w http.ResponseWriter, r *http.Request) {
	service, ok := s.v2VideoService(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	prepare := r.Method == http.MethodPost
	refresh := q.Get("refresh") == "1"
	startSeconds := 0.0
	if rawStart := strings.TrimSpace(q.Get("start")); rawStart != "" {
		parsed, err := strconv.ParseFloat(rawStart, 64)
		if err != nil || parsed < 0 {
			writeV2Error(w, r, fmt.Errorf("%w: invalid playback start", v2.ErrInvalidParam))
			return
		}
		startSeconds = parsed
	}
	caps := q.Get("caps")
	if len(caps) > 512 {
		caps = caps[:512]
	}
	if prepare {
		defer s.prepareTime.Start(monitor.Prepare)()
	}
	finish := monitor.Start(monitor.Playback)
	result, err := service.Manifest(
		r.Context(),
		routeParam(r, "id"),
		routeParam(r, "itemId"),
		v2.PlaybackManifestRequest{
			UserID:       userID,
			Selected:     q.Get("source"),
			Prepare:      prepare,
			Prefetch:     !prepare && q.Get("prefetch") == "1",
			PreferCached: q.Get("preferCached") == "1",
			Refresh:      refresh,
			Caps:         caps,
			StartSeconds: startSeconds,
		},
	)
	finish(err == nil)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleV2VideoStream(w http.ResponseWriter, r *http.Request) {
	service, ok := s.v2VideoService(w, r)
	if !ok {
		return
	}
	s.directStreams.Add(1)
	defer s.directStreams.Add(-1)
	err := service.Serve(w, r, routeParam(r, "id"), routeParam(r, "itemId"))
	if err == nil || r.Context().Err() != nil {
		return
	}
	switch {
	case errors.Is(err, v2.ErrVideoProcessing):
		writeJSON(w, http.StatusTooEarly, map[string]string{"message": "正在准备兼容播放"})
	case errors.Is(err, v2.ErrNotFound), errors.Is(err, v2.ErrVideoUnavailable):
		writeErr(w, r, http.StatusNotFound, errors.New("not found"))
	case errors.Is(err, v2.ErrVideoProgressUnavailable):
		writeServiceUnavailable(w, r, "v2 video playback", err)
	default:
		writeServiceUnavailable(w, r, "v2 video playback", err)
	}
}

func (s *Server) handleV2VideoHLS(w http.ResponseWriter, r *http.Request) {
	service, ok := s.v2VideoService(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	err := service.ServeHLS(
		w, r, userID,
		routeParam(r, "id"), routeParam(r, "itemId"),
		routeParam(r, "sessionID"), routeParam(r, "resource"),
	)
	if err == nil || r.Context().Err() != nil {
		return
	}
	switch {
	case errors.Is(err, v2.ErrVideoProcessing):
		writeJSON(w, http.StatusTooEarly, map[string]string{"message": "正在准备自适应播放"})
	case errors.Is(err, v2.ErrNotFound), errors.Is(err, v2.ErrVideoUnavailable):
		writeErr(w, r, http.StatusNotFound, errors.New("not found"))
	default:
		writeServiceUnavailable(w, r, "v2 video hls", err)
	}
}

func (s *Server) handleV2VideoPlaybackSession(w http.ResponseWriter, r *http.Request) {
	service, ok := s.v2VideoService(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	err := service.CancelSession(
		r.Context(), userID,
		routeParam(r, "id"), routeParam(r, "itemId"), routeParam(r, "sessionID"),
	)
	if err != nil {
		if errors.Is(err, v2.ErrNotFound) || errors.Is(err, v2.ErrVideoUnavailable) {
			writeErr(w, r, http.StatusNotFound, errors.New("not found"))
			return
		}
		writeV2Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleV2VideoHover(w http.ResponseWriter, r *http.Request) {
	service, ok := s.v2VideoService(w, r)
	if !ok {
		return
	}
	result, err := service.Hover(r.Context(), routeParam(r, "id"), routeParam(r, "itemId"))
	if err != nil {
		switch {
		case errors.Is(err, v2.ErrNotFound), errors.Is(err, v2.ErrVideoUnavailable):
			writeErr(w, r, http.StatusNotFound, errors.New("not found"))
		case errors.Is(err, v2.ErrInvalidParam):
			writeV2Error(w, r, err)
		default:
			writeServiceUnavailable(w, r, "v2 video hover", err)
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleV2VideoHoverStream(w http.ResponseWriter, r *http.Request) {
	service, ok := s.v2VideoService(w, r)
	if !ok {
		return
	}
	err := service.ServeHover(w, r, routeParam(r, "id"), routeParam(r, "itemId"), r.URL.Query().Get("v"))
	if err == nil || r.Context().Err() != nil {
		return
	}
	switch {
	case errors.Is(err, v2.ErrVideoProcessing):
		writeJSON(w, http.StatusTooEarly, map[string]string{"message": "正在生成悬停预览"})
	case errors.Is(err, v2.ErrNotFound), errors.Is(err, v2.ErrVideoUnavailable):
		writeErr(w, r, http.StatusNotFound, errors.New("not found"))
	default:
		writeServiceUnavailable(w, r, "v2 video hover stream", err)
	}
}
