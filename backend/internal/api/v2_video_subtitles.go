package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/nianzhibai/91/backend/internal/catalog"
	"github.com/nianzhibai/91/backend/internal/subtitles"
	"github.com/nianzhibai/91/backend/internal/v2"
)

// v2VideoSubtitleTarget resolves one visible V2 video item into the synthetic
// lookup descriptor consumed by the shared subtitle loader. It never touches
// the legacy catalog: hidden works, non-video items and cross-work ids behave
// as unknown ids, and the stored path is never used.
func (s *Server) v2VideoSubtitleTarget(ctx context.Context, workID, itemID string) (*v2.VideoSource, *catalog.Video, error) {
	if s.V2 == nil {
		return nil, nil, errors.New("v2 store is not configured")
	}
	source, err := s.V2.GetVisibleVideoSource(ctx, workID, itemID)
	if err != nil {
		return nil, nil, err
	}
	legacy := &catalog.Video{
		ID:       "v2:" + source.WorkID + ":" + source.ItemID,
		FileID:   source.ItemID,
		FileName: source.FileName,
		Title:    source.WorkTitle,
	}
	return source, legacy, nil
}

func mapV2Subtitles(workID, itemID string, subs []subtitles.Subtitle) []SubtitleDTO {
	out := make([]SubtitleDTO, 0, len(subs))
	base := "/p/v2/" + pathSegment(workID) + "/" + pathSegment(itemID) + "/subtitle/"
	for index, sub := range subs {
		ext := normalizeSubtitleExt(sub.Ext)
		typ := subtitlePlayerType(ext)
		if typ == "" {
			continue
		}
		out = append(out, SubtitleDTO{
			Name:     strings.TrimSpace(sub.Name),
			Label:    subtitleLabel(sub, index),
			Language: strings.TrimSpace(sub.Language),
			Ext:      ext,
			Type:     typ,
			URL:      fmt.Sprintf("%s%d", base, index),
			Source:   strings.TrimSpace(sub.SourceLabel),
		})
	}
	return out
}

// handleV2VideoSubtitles lists online subtitle candidates for one visible V2
// video item. Lookup is best effort: a missing client or upstream failure
// yields an empty list instead of interrupting playback.
func (s *Server) handleV2VideoSubtitles(w http.ResponseWriter, r *http.Request) {
	workID := routeParam(r, "id")
	itemID := routeParam(r, "itemId")
	if _, video, err := s.v2VideoSubtitleTarget(r.Context(), workID, itemID); err != nil {
		writeV2Error(w, r, err)
		return
	} else {
		subs, err := s.loadVideoSubtitles(r.Context(), video)
		if err != nil {
			writeErr(w, r, http.StatusBadGateway, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, mapV2Subtitles(workID, itemID, subs))
	}
}

// handleV2VideoSubtitleFile proxies one selected subtitle as UTF-8 text to
// same-origin V2 clients. Only vtt/srt/ass selections can be addressed; the
// upstream URL is never echoed to the browser.
func (s *Server) handleV2VideoSubtitleFile(w http.ResponseWriter, r *http.Request) {
	index, err := strconv.Atoi(routeParam(r, "index"))
	if err != nil || index < 0 {
		writeErr(w, r, http.StatusBadRequest, errors.New("invalid subtitle index"))
		return
	}
	workID := routeParam(r, "id")
	itemID := routeParam(r, "itemId")
	_, video, err := s.v2VideoSubtitleTarget(r.Context(), workID, itemID)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	var sub subtitles.Subtitle
	var resp *http.Response
	for attempt := 0; attempt < 2; attempt++ {
		subs, err := s.loadVideoSubtitles(r.Context(), video)
		if err != nil {
			writeErr(w, r, http.StatusBadGateway, err)
			return
		}
		if index >= len(subs) {
			writeErr(w, r, http.StatusNotFound, errors.New("subtitle not found"))
			return
		}
		sub = subs[index]
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, sub.URL, nil)
		if err != nil {
			writeErr(w, r, http.StatusBadGateway, err)
			return
		}
		req.Header.Set("User-Agent", "Mozilla/5.0")
		resp, err = subtitleHTTPClient.Do(req)
		if err != nil {
			writeErr(w, r, http.StatusBadGateway, err)
			return
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			break
		}
		status := resp.StatusCode
		_ = resp.Body.Close()
		if attempt == 0 && (status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusGone) {
			s.invalidateSubtitleCache(video.ID)
			continue
		}
		writeErr(w, r, http.StatusBadGateway, fmt.Errorf("subtitle upstream status=%d", status))
		return
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSubtitleBytes+1))
	if err != nil {
		writeErr(w, r, http.StatusBadGateway, err)
		return
	}
	if int64(len(data)) > maxSubtitleBytes {
		writeErr(w, r, http.StatusBadGateway, errSubtitleTooLarge)
		return
	}
	data, err = normalizeSubtitleUTF8(data, resp.Header.Get("Content-Type"), maxSubtitleBytes)
	if err != nil {
		writeErr(w, r, http.StatusBadGateway, err)
		return
	}
	w.Header().Set("Content-Type", subtitleContentType(sub.Ext))
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
