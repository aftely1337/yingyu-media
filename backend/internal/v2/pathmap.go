package v2

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"unicode/utf8"
)

const (
	// DefaultLegacySourceRoot and DefaultLegacyLibraryRoot are neutral
	// placeholders that keep deployment-specific NAS directories out of source.
	// Deployments mapping an existing manifest should set V2_LEGACY_SOURCE_ROOT
	// and V2_LEGACY_LIBRARY_ROOT to the manifest's source_root and final_root.
	DefaultLegacySourceRoot  = "/srv/91/source"
	DefaultLegacyLibraryRoot = "/srv/91/library"
	LegacyNASDriveID         = "localstorage-nas"
)

// LegacySourceRoot and LegacyLibraryRoot are resolved once at startup from the
// environment so the legacy path mapping can target any deployment directory.
var (
	LegacySourceRoot  = legacyRootFromEnv("V2_LEGACY_SOURCE_ROOT", DefaultLegacySourceRoot)
	LegacyLibraryRoot = legacyRootFromEnv("V2_LEGACY_LIBRARY_ROOT", DefaultLegacyLibraryRoot)
)

func legacyRootFromEnv(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	value = strings.TrimRight(value, "/")
	if value == "" {
		return fallback
	}
	return value
}

var (
	ErrInvalidPath     = errors.New("v2: invalid path")
	ErrPathOutsideRoot = errors.New("v2: path outside legacy source root")
	ErrDuplicatePath   = errors.New("v2: duplicate path")
)

// ValidateRelPath rejects absolute paths, traversal, NUL/control characters,
// backslashes, empty components and non-canonical paths. Only clean relative
// slash-separated paths are accepted.
func ValidateRelPath(p string) error {
	if p == "" {
		return fmt.Errorf("%w: empty", ErrInvalidPath)
	}
	if !utf8.ValidString(p) {
		return fmt.Errorf("%w: invalid utf-8", ErrInvalidPath)
	}
	if strings.ContainsRune(p, 0) {
		return fmt.Errorf("%w: NUL", ErrInvalidPath)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: control character", ErrInvalidPath)
		}
	}
	if strings.ContainsRune(p, '\\') {
		return fmt.Errorf("%w: backslash", ErrInvalidPath)
	}
	if strings.HasPrefix(p, "/") {
		return fmt.Errorf("%w: absolute", ErrInvalidPath)
	}
	if len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) {
		return fmt.Errorf("%w: drive prefix", ErrInvalidPath)
	}
	if strings.HasSuffix(p, "/") || strings.Contains(p, "//") {
		return fmt.Errorf("%w: non-canonical slash", ErrInvalidPath)
	}
	if p == "." || p == ".." || strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") || strings.Contains(p, "/./") || strings.Contains(p, "/../") || strings.HasSuffix(p, "/.") || strings.HasSuffix(p, "/..") {
		return fmt.Errorf("%w: traversal or dot segment", ErrInvalidPath)
	}
	if path.Clean(p) != p {
		return fmt.Errorf("%w: non-canonical", ErrInvalidPath)
	}
	return nil
}

// LegacyRelFromSourcePath converts an absolute manifest source_path under the
// legacy NAS source root into the relative path used by the old localstorage
// drive.
func LegacyRelFromSourcePath(sourcePath string) (string, error) {
	prefix := LegacySourceRoot + "/"
	if !strings.HasPrefix(sourcePath, prefix) {
		return "", fmt.Errorf("%w: %q", ErrPathOutsideRoot, sourcePath)
	}
	rel := strings.TrimPrefix(sourcePath, prefix)
	if err := ValidateRelPath(rel); err != nil {
		return "", fmt.Errorf("%w: source_path %q", err, sourcePath)
	}
	return rel, nil
}

// NewRelFromPath validates a manifest target path (relative to the organized
// library root).
func NewRelFromPath(targetPath string) (string, error) {
	if err := ValidateRelPath(targetPath); err != nil {
		return "", fmt.Errorf("%w: target path %q", err, targetPath)
	}
	return targetPath, nil
}

// LegacyFileID reproduces the old localstorage drive's file id: unpadded
// base64url of the relative path.
func LegacyFileID(legacyRel string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(legacyRel))
}

// LegacyVideoID reproduces the old catalog video id for the NAS localstorage
// drive.
func LegacyVideoID(legacyFileID string) string {
	return LegacyNASDriveID + "-" + legacyFileID
}

// DecodeLegacyFileID decodes an old localstorage file id back to its relative
// path. Invalid ids return an error.
func DecodeLegacyFileID(fileID string) (string, error) {
	if strings.TrimSpace(fileID) == "" {
		return "", fmt.Errorf("%w: empty file id", ErrInvalidPath)
	}
	raw, err := base64.RawURLEncoding.DecodeString(fileID)
	if err != nil {
		return "", fmt.Errorf("%w: decode file id: %v", ErrInvalidPath, err)
	}
	rel := string(raw)
	if err := ValidateRelPath(rel); err != nil {
		return "", err
	}
	return rel, nil
}

// IsBTRel reports whether the path is under the legacy bt top-level directory.
// bt is never imported into display tables and is always protected.
func IsBTRel(rel string) bool {
	first, _, _ := strings.Cut(rel, "/")
	return first == "bt"
}

// ItemKey derives the per-work item key from the resource target and the
// library target path. For a single-file work (path == target_rel) the file
// name is used; for a directory work the relative path under target_rel is
// used. If a file falls outside target_rel, the full path is retained as a
// deterministic fallback.
func ItemKey(targetRel, filePath string) string {
	if targetRel != "" {
		if filePath == targetRel {
			return path.Base(filePath)
		}
		if strings.HasPrefix(filePath, targetRel+"/") {
			return strings.TrimPrefix(filePath, targetRel+"/")
		}
	}
	return filePath
}

var imageExts = map[string]struct{}{
	".jpg": {}, ".jpeg": {}, ".jfif": {}, ".png": {}, ".webp": {}, ".gif": {},
	".bmp": {}, ".tif": {}, ".tiff": {}, ".avif": {}, ".heic": {}, ".heif": {},
	".svg": {}, ".ico": {},
}

var videoExts = map[string]struct{}{
	".mp4": {}, ".m4v": {}, ".mkv": {}, ".mov": {}, ".avi": {}, ".wmv": {},
	".flv": {}, ".webm": {}, ".ts": {}, ".m2ts": {}, ".mts": {}, ".mpg": {},
	".mpeg": {}, ".rmvb": {}, ".rm": {}, ".3gp": {}, ".vob": {}, ".strm": {},
	".f4v": {}, ".ogv": {}, ".divx": {}, ".asf": {},
}

var audioExts = map[string]struct{}{
	".mp3": {}, ".flac": {}, ".wav": {}, ".m4a": {}, ".aac": {}, ".ogg": {},
	".opus": {}, ".wma": {}, ".ape": {},
}

var documentExts = map[string]struct{}{
	".pdf": {}, ".txt": {}, ".md": {}, ".epub": {}, ".doc": {}, ".docx": {},
	".xls": {}, ".xlsx": {}, ".ppt": {}, ".pptx": {}, ".csv": {}, ".json": {},
	".url": {}, ".nfo": {}, ".srt": {}, ".ass": {}, ".vtt": {},
}

var archiveExts = map[string]struct{}{
	".zip": {}, ".rar": {}, ".7z": {}, ".cbz": {}, ".cbr": {}, ".cb7": {},
	".tar": {}, ".gz": {}, ".bz2": {}, ".xz": {},
}

// ClassifyMediaType maps a file path to a coarse media type for display and
// filtering. Work category still carries comic/gallery/video semantics.
func ClassifyMediaType(filePath string) string {
	ext := strings.ToLower(path.Ext(filePath))
	switch {
	case hasExt(imageExts, ext):
		return "image"
	case hasExt(videoExts, ext):
		return "video"
	case hasExt(audioExts, ext):
		return "audio"
	case hasExt(documentExts, ext):
		return "document"
	case hasExt(archiveExts, ext):
		return "archive"
	default:
		return "other"
	}
}

func hasExt(set map[string]struct{}, ext string) bool {
	_, ok := set[ext]
	return ok
}
