package api

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nianzhibai/91/backend/internal/drives/localstorage"
	"github.com/nianzhibai/91/backend/internal/localpath"
)

// onlineLocalAssociation is the admitted local target for one downloaded
// online episode. Href is either a visible V2 work link or the legacy local
// video detail route; it is only produced after the file and strict
// admission checks pass.
type onlineLocalAssociation struct {
	Href   string
	WorkID string
}

// resolveOnlineLocalAssociation admits a local catalog video for display as a
// downloaded copy. It requires a visible catalog row, a real non-empty file
// reachable through the authenticated route, and strict V2 admission whenever
// a V2 import mapping exists. Errors and excluded mappings fail closed.
// ResolveOnlineLocalTaskHref exposes the admitted local target for the
// V2-scoped admin task center. It fails closed on every ineligible mapping.
func (s *Server) ResolveOnlineLocalTaskHref(ctx context.Context, videoID string) (string, bool) {
	association, ok := s.resolveOnlineLocalAssociation(ctx, videoID)
	if !ok {
		return "", false
	}
	return association.Href, true
}

func (s *Server) resolveOnlineLocalAssociation(ctx context.Context, videoID string) (onlineLocalAssociation, bool) {
	if s == nil || s.Catalog == nil {
		return onlineLocalAssociation{}, false
	}
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return onlineLocalAssociation{}, false
	}
	v, err := s.Catalog.GetVideo(ctx, videoID)
	if err != nil || v == nil || v.Hidden {
		return onlineLocalAssociation{}, false
	}

	if s.V2 != nil {
		mapping, err := s.V2.ResolveLegacyVideoMapping(ctx, v.ID)
		if err != nil {
			return onlineLocalAssociation{}, false
		}
		if mapping.Found {
			if !mapping.Visible || s.V2Video == nil {
				return onlineLocalAssociation{}, false
			}
			if err := s.V2Video.CheckVisibleVideo(ctx, mapping.WorkID, mapping.ItemID); err != nil {
				return onlineLocalAssociation{}, false
			}
			query := url.Values{"play": {"1"}, "item": {mapping.ItemID}}
			return onlineLocalAssociation{
				Href:   "/library/works/" + pathSegment(mapping.WorkID) + "?" + query.Encode(),
				WorkID: mapping.WorkID,
			}, true
		}
		// Files without an import mapping are user-created local downloads or
		// uploads. Only writable local destinations are admitted.
		switch v.DriveID {
		case localUploadDriveID:
			if !s.localUploadFileExists(v.FileID) {
				return onlineLocalAssociation{}, false
			}
		default:
			if !s.writableLocalStorageFileExists(ctx, v.DriveID, v.FileID) {
				return onlineLocalAssociation{}, false
			}
		}
		return onlineLocalAssociation{Href: "/video/" + pathSegment(v.ID)}, true
	}

	// Legacy-only deployments have no strict V2 tables. Preserve local links
	// only when the real file is reachable through its authenticated route.
	switch v.DriveID {
	case localUploadDriveID:
		if !s.localUploadFileExists(v.FileID) {
			return onlineLocalAssociation{}, false
		}
	default:
		if !s.mountedLocalStorageFileExists(ctx, v.DriveID, v.FileID) {
			return onlineLocalAssociation{}, false
		}
	}
	return onlineLocalAssociation{Href: "/video/" + pathSegment(v.ID)}, true
}

func (s *Server) localUploadFileExists(fileID string) bool {
	path, err := s.localUploadFilePath(fileID)
	if err != nil {
		return false
	}
	root := s.localUploadDir()
	if root == "" {
		return false
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	cleanPath, ok := localpath.Within(realRoot, realPath)
	if !ok {
		return false
	}
	info, err := os.Stat(cleanPath)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func (s *Server) mountedLocalStorageFileExists(ctx context.Context, driveID, fileID string) bool {
	if s.Proxy == nil || s.Proxy.Registry == nil {
		return false
	}
	drive, ok := s.Proxy.Registry.Get(driveID)
	if !ok || drive.Kind() != localstorage.Kind {
		return false
	}
	entry, err := drive.Stat(ctx, fileID)
	if err != nil || entry == nil || entry.IsDir || entry.Size <= 0 {
		return false
	}
	return true
}

func (s *Server) writableLocalStorageFileExists(ctx context.Context, driveID, fileID string) bool {
	if s.Catalog == nil {
		return false
	}
	driveConfig, err := s.Catalog.GetDrive(ctx, driveID)
	if err != nil || driveConfig == nil || driveConfig.Kind != localstorage.Kind {
		return false
	}
	raw := strings.TrimSpace(driveConfig.Credentials["allow_upload"])
	allowUpload, err := strconv.ParseBool(raw)
	if err != nil || !allowUpload {
		return false
	}
	return s.mountedLocalStorageFileExists(ctx, driveID, fileID)
}

func (s *Server) v2WorkOnlineOrigins(ctx context.Context, workID string) []OnlineOriginDTO {
	if s == nil || s.V2 == nil || s.Catalog == nil || s.OnlineSources == nil || s.OnlineSources.Len() == 0 {
		return nil
	}
	videoIDs, err := s.V2.LegacyVideoIDsForWork(ctx, workID)
	if err != nil {
		return nil
	}
	seen := map[string]struct{}{}
	out := []OnlineOriginDTO{}
	for _, videoID := range videoIDs {
		origins, err := s.Catalog.GetVideoOnlineOrigins(ctx, videoID)
		if err != nil {
			return nil
		}
		for _, origin := range origins {
			if _, enabled := s.OnlineSources.Get(origin.SourceID); !enabled {
				continue
			}
			key := origin.SourceID + "\x00" + origin.ItemID + "\x00" + origin.EpisodeID
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			item := OnlineOriginDTO{
				SourceID: origin.SourceID, ItemID: origin.ItemID,
				EpisodeID: origin.EpisodeID, OriginURL: origin.OriginURL,
			}
			if origin.AuthorID != "" && origin.AuthorName != "" {
				item.Author = &OnlineAuthorDTO{ID: origin.AuthorID, Name: origin.AuthorName}
			}
			out = append(out, item)
		}
	}
	return out
}
