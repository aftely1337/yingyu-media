package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/nianzhibai/91/backend/internal/v2"
)

// v2WorkSearchFromQuery parses the combined-search fields shared by /api/works
// and the flat per-video endpoints. Only server-side code supplies the cache
// reader and download snapshot, never URL parameters.
func v2WorkSearchFromQuery(q url.Values, cards *v2.VideoCardService) v2.WorkSearch {
	return v2.WorkSearch{
		Tag:      q.Get("tag"),
		Duration: q.Get("duration"),
		Quality:  q.Get("quality"),
		Watched:  q.Get("watched"),
		Favorite: q.Get("favorite"),
		Source:   q.Get("source"),
		Seed:     q.Get("seed"),
		Cards:    cards,
	}
}

func v2VideoMediaTypeError(q url.Values) error {
	media := strings.TrimSpace(q.Get("mediaType"))
	if media != "" && media != "video" {
		return fmt.Errorf("%w: unsupported mediaType %q", v2.ErrInvalidParam, media)
	}
	return nil
}

// applyV2SearchSource classifies the server-side local/download snapshot for a
// combined source filter. A missing or failing download index is a 503 rather
// than silently treating downloads as local files.
func (s *Server) applyV2SearchSource(w http.ResponseWriter, r *http.Request, search *v2.WorkSearch) bool {
	if search.Source != "local" && search.Source != "download" {
		return true
	}
	// Preview has no online downloads. Never infer them from a legacy catalog.
	if s.GetIsolatedPreview != nil && s.GetIsolatedPreview() {
		return true
	}
	if s.Catalog == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("download index unavailable"))
		return false
	}
	origins, err := s.Catalog.SearchDownloadSources(r.Context())
	if err != nil {
		writeServiceUnavailable(w, r, "query download sources", err)
		return false
	}
	for id, sources := range origins {
		enabled := false
		if s.OnlineSources != nil {
			for _, source := range sources {
				if _, ok := s.OnlineSources.Get(source); ok {
					enabled = true
					break
				}
			}
		}
		if enabled {
			search.DownloadIDs = append(search.DownloadIDs, id)
		} else {
			search.ExcludedIDs = append(search.ExcludedIDs, id)
		}
	}
	return true
}
