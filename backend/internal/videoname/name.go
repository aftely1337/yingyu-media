// Package videoname contains the filename rules shared by scanners, uploads,
// and crawler migrations. Downloads keep their display title separately.
package videoname

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxFileNameBytes = 255
const collisionSuffixBytes = 9 // "-" plus the last eight upload-id bytes.

// TitleFromFileName removes only the last extension from a filename.
func TitleFromFileName(fileName string) string {
	name := strings.TrimSpace(filepath.Base(fileName))
	ext := filepath.Ext(name)
	if ext != "" {
		name = strings.TrimSuffix(name, ext)
	}
	return strings.TrimSpace(name)
}

// ValidateUploadTitle checks that title can safely become a single physical
// filename component. Space for a possible collision suffix is reserved so a
// later same-name upload can always be made unique without truncating the title.
func ValidateUploadTitle(title, ext string) error {
	if title == "" || strings.TrimSpace(title) != title {
		return fmt.Errorf("video title must not be empty or have leading/trailing whitespace")
	}
	if strings.HasPrefix(title, ".") || strings.HasSuffix(title, ".") {
		return fmt.Errorf("video title must not start or end with a dot")
	}
	for _, r := range title {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return fmt.Errorf("video title contains characters that cannot be used in a filename")
		}
	}
	ext = strings.TrimSpace(ext)
	if len([]byte(title))+len([]byte(ext))+collisionSuffixBytes > maxFileNameBytes {
		return fmt.Errorf("video title is too long for a filename")
	}
	return nil
}

// UploadFileName builds a physical filename and optionally appends a stable
// collision suffix derived from the upload id.
func UploadFileName(title, ext, uploadID string, collision bool) string {
	if collision {
		suffix := uploadID
		if len(suffix) > 8 {
			suffix = suffix[len(suffix)-8:]
		}
		title += "-" + suffix
	}
	return title + ext
}

// DownloadFileName bounds a physical filename without shortening its display
// title. Supported media extensions and the upload collision suffix are reserved.
func DownloadFileName(title, ext, uploadID string, collision bool) string {
	name := SanitizeTitle(title)
	if name == "" {
		name = "video"
	}
	limit := maxFileNameBytes - len(ext) - collisionSuffixBytes
	if len(name) > limit {
		digest := sha256.Sum256([]byte(title))
		suffix := fmt.Sprintf("-%x", digest[:8])
		end := limit - len(suffix)
		for !utf8.RuneStart(name[end]) {
			end--
		}
		name = strings.TrimRight(name[:end], " .") + suffix
	}
	return UploadFileName(name, ext, uploadID, collision)
}

// SanitizeTitle turns any text into a string that can stand as one filename
// component. Control characters are dropped, the characters a filename cannot
// hold become spaces, runs of whitespace collapse into a single space, and
// the dots at the edges are removed so the name is neither hidden nor ends on
// a dot. The result is empty when nothing usable is left.
//
// A title that arrives from outside carries whatever the site used, so it is
// made safe here instead of being refused.
func SanitizeTitle(title string) string {
	var builder strings.Builder
	builder.Grow(len(title))
	prevSpace := false
	for _, r := range title {
		switch {
		case unicode.IsSpace(r):
			if !prevSpace {
				builder.WriteRune(' ')
				prevSpace = true
			}
		case unicode.IsControl(r):
			// A control character carries no meaning in a name.
		case isFilenameForbidden(r):
			if !prevSpace {
				builder.WriteRune(' ')
				prevSpace = true
			}
		default:
			builder.WriteRune(r)
			prevSpace = false
		}
	}
	return strings.TrimFunc(builder.String(), func(r rune) bool {
		return unicode.IsSpace(r) || r == '.'
	})
}

func isFilenameForbidden(r rune) bool {
	switch r {
	case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
		return true
	}
	return false
}
