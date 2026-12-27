package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/nianzhibai/91/backend/internal/auth"
	"github.com/nianzhibai/91/backend/internal/v2"
)

func (s *Server) v2Store(w http.ResponseWriter, r *http.Request) (*v2.Store, bool) {
	if s.V2 == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("v2 read-only store is not configured"))
		return nil, false
	}
	return s.V2, true
}

func writeV2Error(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, v2.ErrSessionExpired):
		writeErr(w, r, http.StatusUnauthorized, v2.ErrSessionExpired)
	case errors.Is(err, v2.ErrNotFound), errors.Is(err, v2.ErrImageUnavailable):
		writeErr(w, r, http.StatusNotFound, errors.New("not found"))
	case errors.Is(err, v2.ErrInvalidParam):
		writeErr(w, r, http.StatusBadRequest, err)
	case errors.Is(err, v2.ErrProgressConflict), errors.Is(err, v2.ErrVideoProgressConflict), errors.Is(err, v2.ErrAdminConflict):
		writeErr(w, r, http.StatusConflict, err)
	case errors.Is(err, v2.ErrAdminUnavailable):
		writeServiceUnavailable(w, r, "v2 admin store", err)
	case errors.Is(err, v2.ErrFavoritesUnavailable):
		writeServiceUnavailable(w, r, "v2 favorites store", err)
	case errors.Is(err, v2.ErrHistoryUnavailable):
		writeServiceUnavailable(w, r, "v2 history store", err)
	case errors.Is(err, v2.ErrProgressUnavailable):
		writeServiceUnavailable(w, r, "v2 comic progress store", err)
	case errors.Is(err, v2.ErrVideoProgressUnavailable):
		writeServiceUnavailable(w, r, "v2 video playback store", err)
	case errors.Is(err, v2.ErrVideoUnavailable):
		writeErr(w, r, http.StatusNotFound, errors.New("not found"))
	case errors.Is(err, v2.ErrVideoProcessing):
		writeJSON(w, http.StatusTooEarly, map[string]string{"message": "正在准备兼容播放"})
	default:
		writeServiceUnavailable(w, r, "query v2 store", err)
	}
}

func parseQueryInt(q url.Values, key string, defaultValue int) (int, error) {
	raw := strings.TrimSpace(q.Get(key))
	if raw == "" {
		return defaultValue, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%w: %s must be an integer", v2.ErrInvalidParam, key)
	}
	return value, nil
}

func parseQueryPage(q url.Values) (int, int, error) {
	page, err := parseQueryInt(q, "page", 1)
	if err != nil {
		return 0, 0, err
	}
	pageSize, err := parseQueryInt(q, "pageSize", v2.DefaultPageSize)
	if err != nil {
		return 0, 0, err
	}
	if strings.TrimSpace(q.Get("pageSize")) == "" && strings.TrimSpace(q.Get("size")) != "" {
		pageSize, err = parseQueryInt(q, "size", v2.DefaultPageSize)
		if err != nil {
			return 0, 0, err
		}
	}
	return page, pageSize, nil
}

func parseOptionalBool(q url.Values, key string) (*bool, error) {
	raw := strings.ToLower(strings.TrimSpace(q.Get(key)))
	if raw == "" {
		return nil, nil
	}
	switch raw {
	case "true", "1":
		value := true
		return &value, nil
	case "false", "0":
		value := false
		return &value, nil
	default:
		return nil, fmt.Errorf("%w: %s must be true or false", v2.ErrInvalidParam, key)
	}
}

func (s *Server) handleV2Works(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	page, pageSize, err := parseQueryPage(q)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	scope := strings.TrimSpace(q.Get("scope"))
	var userID int64
	if (scope != "" && scope != "all") || q.Get("watched") != "" || q.Get("favorite") != "" || q.Get("duration") != "" {
		var ok bool
		userID, ok = s.v2UserID(w, r)
		if !ok {
			return
		}
	}
	search := v2WorkSearchFromQuery(q, s.V2VideoCards)
	if !s.applyV2SearchSource(w, r, &search) {
		return
	}
	result, err := store.ListWorks(r.Context(), v2.WorkListParams{
		Search:       search,
		Query:        q.Get("q"),
		Category:     q.Get("category"),
		TreeCategory: q.Get("treeCategory"),
		MediaType:    q.Get("mediaType"),
		SubjectID:    q.Get("subjectId"),
		SeriesID:     q.Get("seriesId"),
		CollectionID: q.Get("collectionId"),
		Sort:         q.Get("sort"),
		Scope:        scope,
		UserID:       userID,
		Page:         page,
		PageSize:     pageSize,
	})
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

type v2WorkDetailResponse struct {
	*v2.WorkDetail
	OnlineOrigins []OnlineOriginDTO `json:"onlineOrigins,omitempty"`
}

func (s *Server) handleV2WorkDetail(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	detail, err := store.GetWorkDetail(r.Context(), routeParam(r, "id"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, v2WorkDetailResponse{
		WorkDetail:    detail,
		OnlineOrigins: s.v2WorkOnlineOrigins(r.Context(), detail.WorkID),
	})
}

func (s *Server) handleV2WorkItems(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	page, pageSize, err := parseQueryPage(q)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	result, err := store.ListWorkItems(r.Context(), routeParam(r, "id"), v2.WorkItemsParams{
		MediaType: q.Get("mediaType"),
		Sort:      q.Get("sort"),
		Page:      page,
		PageSize:  pageSize,
	})
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleV2Collections(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	page, pageSize, err := parseQueryPage(q)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	hasDirect, err := parseOptionalBool(q, "hasDirectItems")
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	result, err := store.ListCollections(r.Context(), v2.CollectionListParams{
		Query:         q.Get("q"),
		Kind:          q.Get("kind"),
		Category:      q.Get("category"),
		TreeCategory:  q.Get("treeCategory"),
		SubjectID:     q.Get("subjectId"),
		HasDirectOnly: hasDirect,
		Sort:          q.Get("sort"),
		Page:          page,
		PageSize:      pageSize,
	})
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleV2CollectionDetail(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	detail, err := store.GetCollectionDetail(r.Context(), routeParam(r, "id"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleV2Subjects(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	page, pageSize, err := parseQueryPage(q)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	result, err := store.ListSubjects(r.Context(), v2.SubjectListParams{
		Query:       q.Get("q"),
		Type:        q.Get("type"),
		TopLevelTag: q.Get("topLevelTag"),
		Sort:        q.Get("sort"),
		Page:        page,
		PageSize:    pageSize,
	})
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleV2SubjectDetail(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	detail, err := store.GetSubjectDetail(r.Context(), routeParam(r, "id"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleV2Series(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	page, pageSize, err := parseQueryPage(q)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	result, err := store.ListSeries(r.Context(), v2.SeriesListParams{
		Query:        q.Get("q"),
		TreeCategory: q.Get("treeCategory"),
		Sort:         q.Get("sort"),
		Page:         page,
		PageSize:     pageSize,
	})
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleV2SeriesDetail(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	detail, err := store.GetSeriesDetail(r.Context(), routeParam(r, "id"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) v2ImageService(w http.ResponseWriter, r *http.Request) (*v2.ImageService, bool) {
	if s.V2Images == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("v2 image service is not configured"))
		return nil, false
	}
	return s.V2Images, true
}

func writeV2Image(w http.ResponseWriter, r *http.Request, data []byte, contentType string) {
	w.Header().Set("Vary", "Cookie")
	if tag := w.Header().Get("ETag"); tag != "" {
		w.Header().Set("Cache-Control", "private, no-cache, must-revalidate")
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	} else {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func writeV2ImageNotFound(w http.ResponseWriter, r *http.Request) {
	if r.Context().Err() != nil {
		return
	}
	writeErr(w, r, http.StatusNotFound, errors.New("not found"))
}

// handleV2WorkCover serves the first readable visible image thumbnail of a
// work. Visibility is checked before any cache or filesystem access.
func (s *Server) handleV2WorkCover(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	images, ok := s.v2ImageService(w, r)
	if !ok {
		return
	}
	sources, err := store.ListVisibleImageSources(r.Context(), routeParam(r, "id"), 8)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	for i := range sources {
		data, _, err := images.Thumbnail(r.Context(), &sources[i])
		if err == nil {
			writeV2Image(w, r, data, "image/jpeg")
			return
		}
		if r.Context().Err() != nil {
			return
		}
	}
	// Video-only works and mixed works whose image items are unreadable fall
	// back to the first available per-item video cover. A folder-wide or
	// synthetic image is never substituted; if no video frame can be resolved
	// the response stays the same 404.
	if s.V2VideoCards != nil {
		videos, err := store.ListVisibleVideoSourcesForWork(r.Context(), routeParam(r, "id"), 3)
		if err == nil {
			for i := range videos {
				data, err := s.V2VideoCards.Cover(r.Context(), videos[i].WorkID, videos[i].ItemID)
				if err == nil {
					writeV2Image(w, r, data, "image/jpeg")
					return
				}
				if r.Context().Err() != nil {
					return
				}
			}
		}
	}
	writeV2ImageNotFound(w, r)
}

// handleV2WorkItemOriginal serves validated original bytes for one visible
// image item. Only stable ids are accepted; the stored path is never echoed.
func (s *Server) handleV2WorkItemOriginal(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	images, ok := s.v2ImageService(w, r)
	if !ok {
		return
	}
	source, err := store.GetVisibleImageSource(r.Context(), routeParam(r, "id"), routeParam(r, "itemId"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	data, contentType, err := images.Original(r.Context(), source)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		writeV2ImageNotFound(w, r)
		return
	}
	writeV2Image(w, r, data, contentType)
}

func (s *Server) handleV2WorkItemThumbnail(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	images, ok := s.v2ImageService(w, r)
	if !ok {
		return
	}
	source, err := store.GetVisibleImageSource(r.Context(), routeParam(r, "id"), routeParam(r, "itemId"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	thumbnail := images.Thumbnail
	if r.URL.Query().Get("size") == "small" {
		thumbnail = images.SmallThumbnail
	}
	data, _, err := thumbnail(r.Context(), source)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		writeV2ImageNotFound(w, r)
		return
	}
	writeV2Image(w, r, data, "image/jpeg")
}

func (s *Server) v2UserID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	userID, ok := auth.UserIDFromContext(r.Context())
	if !ok || userID <= 0 {
		writeErr(w, r, http.StatusUnauthorized, errors.New("unauthorized"))
		return 0, false
	}
	return userID, true
}

func (s *Server) handleV2ImageFavorites(w http.ResponseWriter, r *http.Request) {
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
	result, err := store.ListImageFavorites(r.Context(), userID, page, pageSize)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleV2SetImageFavorite(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	favorite, err := store.SetImageFavorite(r.Context(), userID, routeParam(r, "id"), routeParam(r, "itemId"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, favorite)
}

func (s *Server) handleV2DeleteImageFavorite(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	userID, ok := s.v2UserID(w, r)
	if !ok {
		return
	}
	state, err := store.DeleteImageFavorite(r.Context(), userID, routeParam(r, "id"), routeParam(r, "itemId"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, state)
}
