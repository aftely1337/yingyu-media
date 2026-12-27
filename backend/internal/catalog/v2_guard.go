package catalog

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
)

// IsV2ProtectedLegacyFile reports whether a legacy NAS file is protected from
// scan cleanup. A file is protected when it is under the bt top-level
// directory or is present in the V2 path mapping table (which includes every
// migrated source path, restricted or not). The guard fails closed on query
// errors; databases created before the V2 migration simply have no mapping
// table and return false.
func (c *Catalog) IsV2ProtectedLegacyFile(ctx context.Context, fileID, videoID string) (bool, error) {
	if c == nil || c.db == nil {
		return false, errors.New("catalog: database is unavailable")
	}
	rel := decodeLegacyRelPath(fileID)
	if rel != "" {
		first, _, _ := strings.Cut(rel, "/")
		if first == "bt" {
			return true, nil
		}
	}
	var found int
	err := c.db.QueryRowContext(ctx,
		`SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'v2_path_mappings' LIMIT 1`,
	).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var scanErr error
	if rel != "" {
		scanErr = c.db.QueryRowContext(ctx, `
SELECT 1 FROM v2_path_mappings
 WHERE legacy_file_id = ?
    OR legacy_rel = ?
    OR (legacy_video_id != '' AND legacy_video_id = ?)
 LIMIT 1`, fileID, rel, videoID).Scan(&found)
	} else {
		scanErr = c.db.QueryRowContext(ctx, `
SELECT 1 FROM v2_path_mappings
 WHERE legacy_file_id = ?
    OR (legacy_video_id != '' AND legacy_video_id = ?)
 LIMIT 1`, fileID, videoID).Scan(&found)
	}
	if errors.Is(scanErr, sql.ErrNoRows) {
		return false, nil
	}
	if scanErr != nil {
		return false, scanErr
	}
	return true, nil
}

func decodeLegacyRelPath(fileID string) string {
	fileID = strings.TrimSpace(fileID)
	if fileID == "" {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(fileID)
	if err != nil {
		return ""
	}
	rel := string(raw)
	if rel == "" || strings.HasPrefix(rel, "/") || strings.ContainsRune(rel, 0) {
		return ""
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." || part == ".." {
			return ""
		}
	}
	return rel
}
