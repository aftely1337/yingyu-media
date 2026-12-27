package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/nianzhibai/91/backend/internal/catalog"
	"github.com/nianzhibai/91/backend/internal/drives/localstorage"
	"github.com/nianzhibai/91/backend/internal/playback"
)

func (s *Server) hasLocalPlayback(v *catalog.Video) bool {
	if s.Playback == nil {
		return false
	}
	if v.DriveID == localUploadDriveID {
		return true
	}
	if s.Proxy != nil {
		if drive, ok := s.Proxy.Registry.Get(v.DriveID); ok {
			return drive.Kind() == localstorage.Kind
		}
	}
	return false
}

func (s *Server) serveLocalPlaybackMetadata(w http.ResponseWriter, r *http.Request, v *catalog.Video, manifest PlaybackManifestDTO, selected string, refresh bool) {
	path := strings.TrimSuffix(r.URL.Path, "/prepare")
	if mediaType, err := s.Playback.OriginalMediaType(r.Context(), v, r.Header); err == nil && mediaType != "" {
		manifest.Sources[0].MediaType = mediaType
	} else if errors.Is(err, playback.ErrMetadataPending) {
		manifest.Sources[0].MediaTypePending = true
		manifest.Sources[0].SourceInfoURL = path + "?source=original"
	}
	resolveURL := path + "?" + url.Values{"source": {"cloud-local"}}.Encode()
	local := PlaybackSourceDTO{ID: "cloud-local", Label: "本地兼容播放", Kind: "transcoded", Protocol: "file", Status: "unknown", ResolveURL: resolveURL}
	if selected == "" || selected == "original" {
		manifest.Sources = append(manifest.Sources, local)
		writeJSON(w, http.StatusOK, manifest)
		return
	}
	if selected != "cloud" && selected != local.ID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "未知的本地播放源"})
		return
	}
	var result playback.Result
	var err error
	if refresh {
		result, err = s.Playback.RetryWithHeader(r.Context(), v, r.Header)
	} else {
		result, err = s.Playback.PrepareWithHeader(r.Context(), v, r.Header)
	}
	if err != nil {
		writeServiceUnavailable(w, r, "prepare local playback", err)
		return
	}
	local.MediaType = "video/mp4"
	switch result.Status {
	case playback.StatusDirect:
		local.Status, local.URL = "ready", manifest.Sources[0].URL
	case playback.StatusReady:
		local.Status = "ready"
		local.URL = "/p/playback/" + pathSegment(v.ID) + "/cloud-local?v=" + pathSegment(result.Signature)
		if shareID := routeParam(r, "shareID"); shareID != "" {
			local.URL = "/p/share/" + pathSegment(shareID) + "/playback/cloud-local?v=" + pathSegment(result.Signature)
		}
	case playback.StatusProcessing:
		local.Status, local.Message = "processing", "正在准备本地兼容副本，完成后自动播放"
	case playback.StatusFailed:
		local.Status, local.Message = "unavailable", result.Error
	}
	manifest.Sources = append(manifest.Sources, local)
	writeJSON(w, http.StatusOK, manifest)
}

func (s *Server) serveLocalPlaybackFile(w http.ResponseWriter, r *http.Request, v *catalog.Video) {
	result, err := s.Playback.PrepareWithHeader(r.Context(), v, r.Header)
	if err != nil {
		writeServiceUnavailable(w, r, "prepare local playback file", err)
		return
	}
	switch result.Status {
	case playback.StatusReady:
		if err := s.Playback.ServeAsset(w, r, result.LocalPath); err != nil {
			writeServiceUnavailable(w, r, "serve local playback file", err)
		}
	case playback.StatusDirect:
		if v.DriveID == localUploadDriveID {
			s.serveUploadedVideo(w, r, v)
		} else {
			s.Proxy.ServeStream(w, r, v.DriveID, v.FileID)
		}
	case playback.StatusProcessing:
		writeJSON(w, http.StatusTooEarly, map[string]string{"message": "正在准备本地兼容播放"})
	default:
		writeServiceUnavailable(w, r, "prepare local playback file", errors.New("local compatibility preparation failed"))
	}
}
