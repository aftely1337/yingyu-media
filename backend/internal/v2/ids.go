package v2

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
)

var resourceIDPattern = regexp.MustCompile(`^rc-[0-9a-f]{10}$`)
var itemIDPattern = regexp.MustCompile(`^wi-[0-9a-f]{32}$`)
var chapterIDPattern = regexp.MustCompile(`^cc-[0-9a-f]{32}$`)

var ErrInvalidResourceID = errors.New("v2: invalid resource id")

// WorkID returns the stable work identifier for a manifest resource. It is
// derived only from the manifest resource_id, never from a filesystem path, so
// renaming or moving the resource directory does not change it.
func WorkID(resourceID string) (string, error) {
	if !resourceIDPattern.MatchString(strings.TrimSpace(resourceID)) {
		return "", ErrInvalidResourceID
	}
	return strings.TrimSpace(resourceID), nil
}

// ItemID returns the stable item identifier for a source file. It binds the
// work's resource_id to the original source-relative path (legacy_rel), which
// is independent of the current library target path. Moving/renaming the file
// inside the organized library therefore keeps the item ID stable.
func ItemID(workID, legacyRel string) (string, error) {
	if _, err := WorkID(workID); err != nil {
		return "", err
	}
	if err := ValidateRelPath(legacyRel); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(workID + "\x00" + legacyRel))
	return "wi-" + hex.EncodeToString(sum[:16]), nil
}

// ChapterID returns the stable chapter identifier for a work and a chapter
// key derived only from reliable chapter evidence (a single volume marker or
// an explicit chapter directory name). It never depends on page counts or
// filesystem locations outside the chapter name.
func ChapterID(workID, chapterKey string) (string, error) {
	if _, err := WorkID(workID); err != nil {
		return "", err
	}
	key := strings.TrimSpace(chapterKey)
	if key == "" {
		return "", ErrInvalidResourceID
	}
	sum := sha256.Sum256([]byte(workID + "\x00chapter\x00" + key))
	return "cc-" + hex.EncodeToString(sum[:16]), nil
}
