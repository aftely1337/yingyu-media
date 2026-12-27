package v2

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// Resource is the manifest resource projection needed by the V2 importer.
type Resource struct {
	ResourceID          string          `json:"resource_id"`
	Title               string          `json:"title"`
	DisplayTitle        string          `json:"display_title"`
	RawTitle            string          `json:"raw_title"`
	Kind                string          `json:"kind"`
	Category            string          `json:"category"`
	TreeCategory        string          `json:"tree_category"`
	TitleStatus         string          `json:"title_status"`
	Sensitivity         string          `json:"sensitivity"`
	Status              string          `json:"status"`
	Flags               []string        `json:"flags"`
	SourceRel           string          `json:"source_rel"`
	SourcePath          string          `json:"source_path"`
	SourceAnchor        string          `json:"source_anchor"`
	TargetRel           string          `json:"target_rel"`
	TargetPath          string          `json:"target_path"`
	ParentResourceID    string          `json:"parent_resource_id"`
	ChildrenResourceIDs []string        `json:"children_resource_ids"`
	WrapperChain        []string        `json:"wrapper_chain"`
	Relations           json.RawMessage `json:"relations"`
	FileCount           int64           `json:"file_count"`
	TotalBytes          int64           `json:"total_bytes"`
}

// FlexString accepts either a JSON string, null, or the manifest's structured
// object form (author: {canonical_name}, main_tag: {tag}) and extracts the
// display-safe scalar. It never retains paths or evidence.
type FlexString string

func (f *FlexString) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*f = ""
		return nil
	}
	var scalar string
	if err := json.Unmarshal(data, &scalar); err == nil {
		*f = FlexString(strings.TrimSpace(scalar))
		return nil
	}
	var object struct {
		CanonicalName any    `json:"canonical_name"`
		Name          string `json:"name"`
		Tag           any    `json:"tag"`
	}
	if err := json.Unmarshal(data, &object); err != nil {
		return nil
	}
	for _, value := range []any{object.CanonicalName, object.Name, object.Tag} {
		if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
			*f = FlexString(strings.TrimSpace(text))
			return nil
		}
	}
	*f = ""
	return nil
}

type Subject struct {
	SubjectID     string     `json:"subject_id"`
	SubjectType   string     `json:"subject_type"`
	Type          string     `json:"type"`
	ResourceIDs   []string   `json:"resource_ids"`
	Members       []string   `json:"members"`
	SubjectPath   string     `json:"subject_path_rel"`
	DisplayName   string     `json:"display_name"`
	TopLevelTag   string     `json:"top_level_tag"`
	Author        FlexString `json:"author"`
	MainTag       FlexString `json:"main_tag"`
	WorkCount     int64      `json:"work_count"`
	ResourceCount int64      `json:"resource_count"`
}

type Series struct {
	SeriesID     string   `json:"series_id"`
	Title        string   `json:"title"`
	DisplayTitle string   `json:"display_title"`
	BaseTitle    string   `json:"base_title"`
	TreeCategory string   `json:"tree_category"`
	SubjectType  string   `json:"subject_type"`
	Type         string   `json:"type"`
	SubjectID    string   `json:"subject_id"`
	Members      []string `json:"members"`
}

type ManifestTotals struct {
	FinalResources              int64 `json:"final_resources"`
	FinalSubjects               int64 `json:"final_subjects"`
	FinalFilesExcludingManifest int64 `json:"final_files_excluding_manifest"`
	FinalFiles                  int64 `json:"final_files"`
	SourceFiles                 int64 `json:"source_files"`
}

// File is one manifest file entry. Source files have source_path; generated
// files are metadata/preview artifacts and never enter display tables.
type File struct {
	Path         string `json:"path"`
	Origin       string `json:"origin"`
	ResourceID   string `json:"resource_id"`
	Size         int64  `json:"size"`
	MtimeNS      int64  `json:"mtime_ns"`
	Inode        int64  `json:"inode"`
	Dev          int64  `json:"dev"`
	Mode         int64  `json:"mode"`
	UID          int64  `json:"uid"`
	GID          int64  `json:"gid"`
	SourcePath   string `json:"source_path"`
	PreviousPath string `json:"previous_path"`
	Phase        string `json:"phase"`
	SubjectID    string `json:"subject_id"`
}

// ManifestMeta is the pass-1 result: resource/subject/series definitions plus
// manifest identity. Files are intentionally streamed separately.
type ManifestMeta struct {
	Resources []Resource
	Subjects  []Subject
	Series    []Series
	Totals    ManifestTotals
	SHA256    string
	Bytes     int64
}

// ReadManifestMeta performs a read-only streaming pass over the manifest,
// decoding only resources, subjects, series and totals while skipping the large
// files array. It hashes every byte of the manifest.
func ReadManifestMeta(ctx context.Context, manifestPath string) (*ManifestMeta, error) {
	f, err := os.Open(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("open manifest: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat manifest: %w", err)
	}
	hasher := sha256.New()
	tee := io.TeeReader(f, hasher)
	dec := json.NewDecoder(bufio.NewReaderSize(tee, 1<<20))
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("decode manifest start: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("manifest root must be a JSON object")
	}
	meta := &ManifestMeta{Bytes: info.Size()}
	for dec.More() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		keyTok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("decode manifest key: %w", err)
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, errors.New("manifest object key is not a string")
		}
		switch key {
		case "resources":
			if err := dec.Decode(&meta.Resources); err != nil {
				return nil, fmt.Errorf("decode resources: %w", err)
			}
		case "subjects":
			if err := dec.Decode(&meta.Subjects); err != nil {
				return nil, fmt.Errorf("decode subjects: %w", err)
			}
		case "series":
			if err := dec.Decode(&meta.Series); err != nil {
				return nil, fmt.Errorf("decode series: %w", err)
			}
		case "totals":
			if err := dec.Decode(&meta.Totals); err != nil {
				return nil, fmt.Errorf("decode totals: %w", err)
			}
		default:
			if err := skipJSONValue(dec); err != nil {
				return nil, fmt.Errorf("skip manifest key %q: %w", key, err)
			}
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("decode manifest end: %w", err)
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
		return nil, errors.New("manifest root object not closed")
	}
	// Drain any trailing bytes (for example a final newline) so the hash covers
	// the whole file.
	if _, err := io.Copy(io.Discard, tee); err != nil {
		return nil, fmt.Errorf("drain manifest: %w", err)
	}
	meta.SHA256 = hex.EncodeToString(hasher.Sum(nil))
	return meta, nil
}

// StreamManifestFiles performs a read-only streaming pass over the manifest
// files array. The callback is called once per file entry in manifest order.
func StreamManifestFiles(ctx context.Context, manifestPath string, fn func(File) error) error {
	f, err := os.Open(manifestPath)
	if err != nil {
		return fmt.Errorf("open manifest: %w", err)
	}
	defer f.Close()
	dec := json.NewDecoder(bufio.NewReaderSize(f, 1<<20))
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("decode manifest start: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return errors.New("manifest root must be a JSON object")
	}
	foundFiles := false
	for dec.More() {
		if err := ctx.Err(); err != nil {
			return err
		}
		keyTok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("decode manifest key: %w", err)
		}
		key, ok := keyTok.(string)
		if !ok {
			return errors.New("manifest object key is not a string")
		}
		if key != "files" {
			if err := skipJSONValue(dec); err != nil {
				return fmt.Errorf("skip manifest key %q: %w", key, err)
			}
			continue
		}
		foundFiles = true
		arrTok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("decode files start: %w", err)
		}
		if delim, ok := arrTok.(json.Delim); !ok || delim != '[' {
			return errors.New("manifest files must be an array")
		}
		for dec.More() {
			if err := ctx.Err(); err != nil {
				return err
			}
			var file File
			if err := dec.Decode(&file); err != nil {
				return fmt.Errorf("decode file entry: %w", err)
			}
			if err := fn(file); err != nil {
				return err
			}
		}
		arrEnd, err := dec.Token()
		if err != nil {
			return fmt.Errorf("decode files end: %w", err)
		}
		if delim, ok := arrEnd.(json.Delim); !ok || delim != ']' {
			return errors.New("manifest files array not closed")
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("decode manifest end: %w", err)
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
		return errors.New("manifest root object not closed")
	}
	if !foundFiles {
		return errors.New("manifest has no files array")
	}
	return nil
}

func skipJSONValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok || (delim != '{' && delim != '[') {
		return nil
	}
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		if next, ok := tok.(json.Delim); ok {
			switch next {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			}
		}
	}
	return nil
}
