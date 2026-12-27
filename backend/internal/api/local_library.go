package api

import (
	"net/http"
	"sort"
	"strings"
	"time"
)

type localLibraryDownloadedDTO struct {
	WorkID       string   `json:"workId"`
	Title        string   `json:"title"`
	Category     string   `json:"category"`
	TreeCategory string   `json:"treeCategory"`
	ItemCount    int      `json:"itemCount"`
	ItemBytes    int64    `json:"itemBytes"`
	Sources      []string `json:"sources"`
	EpisodeCount int      `json:"episodeCount"`
	Href         string   `json:"href"`
	UpdatedAt    string   `json:"updatedAt,omitempty"`
}

type localLibraryDTO struct {
	Works           int                         `json:"works"`
	Items           int                         `json:"items"`
	Bytes           int64                       `json:"bytes"`
	DownloadedCount int                         `json:"downloadedCount"`
	Downloaded      []localLibraryDownloadedDTO `json:"downloaded"`
}

// handleLocalLibrary reports read-only local-library totals and admitted
// online download copies. It never deletes files or exposes excluded records:
// every downloaded copy is re-admitted through the same file, source and
// strict V2 checks used by online markers before it is listed.
func (s *Server) handleLocalLibrary(w http.ResponseWriter, r *http.Request) {
	store, ok := s.v2Store(w, r)
	if !ok {
		return
	}
	works, items, itemBytes, err := store.LibraryTotals(r.Context())
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	out := localLibraryDTO{
		Works:      works,
		Items:      items,
		Bytes:      itemBytes,
		Downloaded: []localLibraryDownloadedDTO{},
	}
	if s.Catalog != nil && s.OnlineSources != nil && s.OnlineSources.Len() > 0 {
		origins, err := s.Catalog.ListVideoOnlineOrigins(r.Context())
		if err != nil {
			writeServiceUnavailable(w, r, "query local library downloads", err)
			return
		}
		type aggregate struct {
			workID   string
			href     string
			sources  map[string]struct{}
			episodes map[string]struct{}
			updated  time.Time
		}
		groups := map[string]*aggregate{}
		for _, origin := range origins {
			if _, enabled := s.OnlineSources.Get(origin.SourceID); !enabled {
				continue
			}
			assoc, admitted := s.resolveOnlineLocalAssociation(r.Context(), origin.VideoID)
			if !admitted || assoc.WorkID == "" || !strings.HasPrefix(assoc.Href, "/library/works/") {
				continue
			}
			group := groups[assoc.WorkID]
			if group == nil {
				group = &aggregate{
					workID:   assoc.WorkID,
					href:     assoc.Href,
					sources:  map[string]struct{}{},
					episodes: map[string]struct{}{},
				}
				groups[assoc.WorkID] = group
			}
			group.sources[origin.SourceID] = struct{}{}
			episodeKey := origin.SourceID + "\x00" + origin.EpisodeID
			if origin.EpisodeID == "" {
				episodeKey = origin.SourceID + "\x00" + origin.ItemID
			}
			group.episodes[episodeKey] = struct{}{}
			if origin.CreatedAt.After(group.updated) {
				group.updated = origin.CreatedAt
			}
		}
		for workID, group := range groups {
			detail, err := store.GetWorkDetail(r.Context(), workID)
			if err != nil {
				continue
			}
			sources := make([]string, 0, len(group.sources))
			for source := range group.sources {
				sources = append(sources, source)
			}
			sort.Strings(sources)
			updatedAt := ""
			if !group.updated.IsZero() {
				updatedAt = group.updated.UTC().Format(time.RFC3339)
			}
			out.Downloaded = append(out.Downloaded, localLibraryDownloadedDTO{
				WorkID:       detail.WorkID,
				Title:        detail.Title,
				Category:     detail.Category,
				TreeCategory: detail.TreeCategory,
				ItemCount:    detail.ItemCount,
				ItemBytes:    detail.ItemBytes,
				Sources:      sources,
				EpisodeCount: len(group.episodes),
				Href:         group.href,
				UpdatedAt:    updatedAt,
			})
		}
		sort.Slice(out.Downloaded, func(i, j int) bool {
			if out.Downloaded[i].UpdatedAt != out.Downloaded[j].UpdatedAt {
				return out.Downloaded[i].UpdatedAt > out.Downloaded[j].UpdatedAt
			}
			return out.Downloaded[i].Title < out.Downloaded[j].Title
		})
	}
	out.DownloadedCount = len(out.Downloaded)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}
