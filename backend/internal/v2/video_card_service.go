package v2

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nianzhibai/91/backend/internal/mediaasset"
)

// ErrVideoCoverUnavailable covers every honest per-item cover fallback failure:
// missing sidecar, missing legacy thumbnail, extraction failure or corrupt
// output. Callers map it to the same 404 as hidden items.
var ErrVideoCoverUnavailable = errors.New("v2: video cover unavailable")

const (
	maxVideoCoverBytes  = 8 << 20
	maxLegacyThumbBytes = 16 << 20
	videoNegativeTTL    = 5 * time.Minute
	videoUnavailableTTL = 10 * time.Minute
	videoProbeTimeout   = 15 * time.Second
	videoExtractTimeout = 20 * time.Second
	defaultCoverWorkers = 2
	defaultProbeWorkers = 4
	videoCoverJPEGWidth = DefaultThumbnailMaxDimension
	videoCoverJPEGQual  = DefaultThumbnailQuality
)

// VideoCardOptions configures the per-item video cover and duration service.
type VideoCardOptions struct {
	CacheDir         string
	LegacyPreviewDir string
	FFmpegPath       string
	FFprobePath      string
	MaxConcurrency   int
}

type videoMetaCacheEntry struct {
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	DurationMs int64  `json:"durationMs"`
	Status     string `json:"status"`
	UpdatedAt  int64  `json:"updatedAt"`
}

type coverResult struct {
	manual bool
	data   []byte
	hit    bool
}

type probeResult struct {
	ms    int64
	state string
}

// VideoCardService resolves per-item covers and duration metadata for visible
// local video files. It reuses same-stem sidecar images and existing legacy
// thumbnails first, then extracts frames on demand with bounded concurrency,
// single-flight de-duplication and a disk cache keyed by item id plus file
// signature. It never falls back to a folder-wide or synthetic cover.
type VideoCardService struct {
	coverHits        atomic.Int64
	coverMisses      atomic.Int64
	store            *Store
	video            *VideoService
	images           *ImageService
	legacyPreviewDir string
	cacheDir         string
	ffmpegPath       string
	ffprobePath      string
	extractSem       chan struct{}
	probeSem         chan struct{}

	covers mediaFlights[coverResult]
	probes mediaFlights[probeResult]

	negativeMu sync.Mutex
	negative   map[string]time.Time
	now        func() time.Time
}

// NewVideoCardService creates the per-item cover/duration service. A nil video
// service keeps list and cache reads working while extraction reports
// unavailable.
func NewVideoCardService(store *Store, video *VideoService, images *ImageService, opts VideoCardOptions) (*VideoCardService, error) {
	if store == nil {
		return nil, errors.New("v2 video card service: store is required")
	}
	cacheDir := strings.TrimSpace(opts.CacheDir)
	if cacheDir == "" {
		cacheDir = filepath.Join(os.TempDir(), "91-v2-video-cards")
	}
	workers := opts.MaxConcurrency
	if workers <= 0 {
		workers = defaultCoverWorkers
	}
	if workers > 4 {
		workers = 4
	}
	probeWorkers := defaultProbeWorkers
	if video != nil && video.stream != nil && video.stream.probes.ffprobePath == opts.FFprobePath {
		// One shared slot per card service leaves the other for playback.
		probeWorkers = 1
	}
	return &VideoCardService{
		store:            store,
		video:            video,
		images:           images,
		legacyPreviewDir: strings.TrimSpace(opts.LegacyPreviewDir),
		cacheDir:         cacheDir,
		ffmpegPath:       strings.TrimSpace(opts.FFmpegPath),
		ffprobePath:      strings.TrimSpace(opts.FFprobePath),
		extractSem:       make(chan struct{}, workers),
		probeSem:         make(chan struct{}, probeWorkers),
		negative:         map[string]time.Time{},
		now:              time.Now,
	}, nil
}

func videoCacheKey(itemID string, sizeBytes, mtimeNS, inode int64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%d\x00%d", itemID, sizeBytes, mtimeNS, inode)))
	return hex.EncodeToString(sum[:])
}

func videoSourceCacheKey(source *VideoSource) string {
	return videoCacheKey(source.ItemID, source.SizeBytes, source.MtimeNS, source.Inode)
}

// Older unversioned files may contain a removed manual thumbnail. Only
// generated frames can populate this namespace. Metadata keeps its old key.
func generatedCoverName(key string) string {
	return "frame-v1-" + key + ".jpg"
}

func (s *VideoCardService) coverCachePath(key string) string {
	return filepath.Join(s.cacheDir, "covers", generatedCoverName(key))
}

func (s *VideoCardService) metaCachePath(key string) string {
	return filepath.Join(s.cacheDir, "meta", key+".json")
}

// List returns one page of the flat video grid. For duration sorting it loads
// the matching set, fills cached durations and sorts stably in Go; every other
// sort stays in SQL with a stable item_id tie-break.
func (s *VideoCardService) List(ctx context.Context, params VideoListParams) (*VideoListResult, error) {
	if params.Search.Cards == nil {
		params.Search.Cards = s
	}
	sortKey := strings.TrimSpace(params.Sort)
	if sortKey == "duration" || sortKey == "-duration" {
		all := params
		all.All = true
		result, err := s.store.ListVisibleVideos(ctx, all)
		if err != nil {
			return nil, err
		}
		s.enrichItems(result.Items)
		desc := sortKey == "-duration"
		sort.SliceStable(result.Items, func(i, j int) bool {
			left, right := result.Items[i], result.Items[j]
			if left.DurationMs != right.DurationMs {
				if desc {
					return left.DurationMs > right.DurationMs
				}
				return left.DurationMs < right.DurationMs
			}
			return left.ItemID < right.ItemID
		})
		page, pageSize := params.Page, params.PageSize
		result.Total = len(result.Items)
		result.Page = page
		result.PageSize = pageSize
		result.TotalPages = totalPages(result.Total, pageSize)
		start := (page - 1) * pageSize
		if start >= len(result.Items) {
			result.Items = []VideoListItemDTO{}
		} else {
			end := start + pageSize
			if end > len(result.Items) {
				end = len(result.Items)
			}
			result.Items = result.Items[start:end]
		}
		return result, nil
	}
	result, err := s.store.ListVisibleVideos(ctx, params)
	if err != nil {
		return nil, err
	}
	s.enrichItems(result.Items)
	return result, nil
}

// Enrich fills cached duration and quality metadata for a list of visible
// video items. It never probes media: missing metadata stays pending or
// unknown so search/listing cannot trigger ffprobe work.
func (s *VideoCardService) Enrich(items []VideoListItemDTO) {
	s.enrichItems(items)
}

func (s *VideoCardService) enrichItems(items []VideoListItemDTO) {
	for i := range items {
		item := &items[i]
		item.Quality = "unknown"
		v := VideoSource{
			WorkID: item.WorkID, ItemID: item.ItemID, Path: item.relPath,
			SizeBytes: item.SizeBytes, MtimeNS: item.mtimeNS, Inode: item.inode,
		}
		progressMs := int64(0)
		if item.Progress.DurationMs > 0 {
			progressMs = item.Progress.DurationMs
			item.DurationMs = progressMs
			item.DurationState = "ready"
		}
		metaMs, pixels := s.searchMeta(v, progressMs, true)
		item.Quality = videoQualityBucket(pixels)
		if progressMs > 0 {
			continue
		}
		key := videoCacheKey(item.ItemID, item.SizeBytes, item.mtimeNS, item.inode)
		ms, state := s.readMetaCache(key)
		if metaMs > 0 {
			// Cached meta or a reusable stream-probe entry gave us real metadata.
			item.DurationMs = metaMs
			item.DurationState = "ready"
		} else {
			item.DurationMs = ms
			item.DurationState = state
		}
	}
}

func (s *VideoCardService) readMetaCache(key string) (int64, string) {
	data, err := os.ReadFile(s.metaCachePath(key))
	if err != nil {
		return 0, "pending"
	}
	var entry videoMetaCacheEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return 0, "pending"
	}
	switch entry.Status {
	case "ready":
		if entry.DurationMs > 0 {
			return entry.DurationMs, "ready"
		}
	case "unavailable":
		if s.now().Unix()-entry.UpdatedAt < int64(videoUnavailableTTL/time.Second) {
			return 0, "unavailable"
		}
	}
	return 0, "pending"
}

func (s *VideoCardService) writeMetaCache(key string, entry videoMetaCacheEntry) {
	dir := filepath.Join(s.cacheDir, "meta")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".meta-*.json")
	if err != nil {
		return
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return
	}
	if err := os.Rename(name, s.metaCachePath(key)); err != nil {
		_ = os.Remove(name)
	}
}

func (s *VideoCardService) readCoverCache(key string) ([]byte, error) {
	data, err := os.ReadFile(s.coverCachePath(key))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > maxVideoCoverBytes {
		return nil, ErrVideoCoverUnavailable
	}
	if _, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil {
		return nil, err
	}
	return data, nil
}

func (s *VideoCardService) writeCoverCache(key string, data []byte) error {
	if len(data) == 0 || len(data) > maxVideoCoverBytes {
		return ErrVideoCoverUnavailable
	}
	dir := filepath.Join(s.cacheDir, "covers")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".cover-*.jpg")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, s.coverCachePath(key)); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

func (s *VideoCardService) markNegative(key string) {
	s.negativeMu.Lock()
	defer s.negativeMu.Unlock()
	now := s.now()
	for k, until := range s.negative {
		if now.After(until) {
			delete(s.negative, k)
		}
	}
	s.negative[key] = now.Add(videoNegativeTTL)
}

func (s *VideoCardService) isNegative(key string) bool {
	s.negativeMu.Lock()
	defer s.negativeMu.Unlock()
	until, ok := s.negative[key]
	if !ok {
		return false
	}
	if s.now().After(until) {
		delete(s.negative, key)
		return false
	}
	return true
}

func videoStem(relPath string) string {
	base := path.Base(relPath)
	return strings.ToLower(strings.TrimSuffix(base, path.Ext(base)))
}

func sameDirAndStem(videoPath, imagePath string) bool {
	if path.Dir(videoPath) != path.Dir(imagePath) {
		return false
	}
	videoStemValue := videoStem(videoPath)
	return videoStemValue != "" && videoStemValue == videoStem(imagePath)
}

// findSidecarImages returns visible image items that share the video's folder
// and filename stem. Same-work sidecars are preferred, then any visible work.
func (s *VideoCardService) findSidecarImages(ctx context.Context, source *VideoSource) ([]ImageSource, error) {
	rows, err := s.store.db.QueryContext(ctx, `
SELECT wi.work_id, wi.item_id, wi.path, wi.size_bytes, wi.mtime_ns, wi.inode, wi.phase, wi.dev,
       w.title, wi.file_name, wi.ordinal
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE wi.work_id = ? AND wi.media_type = 'image'
  AND `+itemNotHiddenSQL("w", "wi")+` AND `+workNotHiddenSQL("w")+`
ORDER BY wi.ordinal ASC, wi.item_id ASC`, source.WorkID)
	if err != nil {
		return nil, err
	}
	out := []ImageSource{}
	for rows.Next() {
		var img ImageSource
		if err := rows.Scan(
			&img.WorkID, &img.ItemID, &img.Path, &img.SizeBytes, &img.MtimeNS, &img.Inode, &img.phase, &img.dev,
			&img.WorkTitle, &img.FileName, &img.Order,
		); err != nil {
			rows.Close()
			return nil, err
		}
		if ValidateRelPath(img.Path) == nil && sameDirAndStem(source.Path, img.Path) {
			out = append(out, img)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(out) > 0 {
		return out, nil
	}
	// Cross-work sidecar: only paths sharing the same folder and stem prefix
	// are candidates, then re-checked exactly in Go.
	dir := path.Dir(source.Path)
	prefix := videoStem(source.Path)
	if dir != "." && dir != "" && dir != "/" {
		prefix = dir + "/" + prefix
	}
	rows, err = s.store.db.QueryContext(ctx, `
SELECT wi.work_id, wi.item_id, wi.path, wi.size_bytes, wi.mtime_ns, wi.inode, wi.phase, wi.dev,
       w.title, wi.file_name, wi.ordinal
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE wi.media_type = 'image' AND LOWER(wi.path) LIKE ? ESCAPE '\'
  AND `+itemNotHiddenSQL("w", "wi")+` AND `+workNotHiddenSQL("w")+`
ORDER BY wi.work_id ASC, wi.ordinal ASC, wi.item_id ASC
LIMIT 8`, escapeLike(prefix)+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var img ImageSource
		if err := rows.Scan(
			&img.WorkID, &img.ItemID, &img.Path, &img.SizeBytes, &img.MtimeNS, &img.Inode, &img.phase, &img.dev,
			&img.WorkTitle, &img.FileName, &img.Order,
		); err != nil {
			return nil, err
		}
		if ValidateRelPath(img.Path) == nil && sameDirAndStem(source.Path, img.Path) {
			out = append(out, img)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *VideoCardService) sidecarCover(ctx context.Context, source *VideoSource) ([]byte, error) {
	if s.images == nil {
		return nil, ErrVideoCoverUnavailable
	}
	images, err := s.findSidecarImages(ctx, source)
	if err != nil || len(images) == 0 {
		if err != nil {
			return nil, err
		}
		return nil, ErrVideoCoverUnavailable
	}
	for i := range images {
		data, _, err := s.images.Thumbnail(ctx, &images[i])
		if err == nil {
			return data, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, ErrVideoCoverUnavailable
}

func (s *VideoCardService) legacyCover(ctx context.Context, source *VideoSource) ([]byte, error) {
	if s.legacyPreviewDir == "" {
		return nil, ErrVideoCoverUnavailable
	}
	legacyID, err := s.store.LegacyVideoIDForPath(ctx, source.Path)
	if err != nil || legacyID == "" {
		return nil, ErrVideoCoverUnavailable
	}
	for _, candidate := range mediaasset.ThumbnailPathCandidates(s.legacyPreviewDir, legacyID) {
		info, err := os.Stat(candidate)
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxLegacyThumbBytes {
			continue
		}
		// The manual thumbnail is already persistent and can be replaced in place.
		img, err := mediaasset.DecodeImage(candidate)
		if err != nil {
			continue
		}
		data, err := encodeThumbnail(img, videoCoverJPEGWidth, videoCoverJPEGQual)
		if err != nil {
			continue
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return data, nil
	}
	return nil, ErrVideoCoverUnavailable
}

// Cover resolves one visible video file's cover in strict priority order:
// same-stem sidecar image, existing legacy thumbnail, cached per-item cover,
// then bounded on-demand frame extraction. Failure returns
// ErrVideoCoverUnavailable; a folder cover is never substituted.
func (s *VideoCardService) Cover(ctx context.Context, workID, itemID string) ([]byte, error) {
	if s == nil || s.store == nil {
		return nil, ErrVideoCoverUnavailable
	}
	source, err := s.store.GetVisibleVideoSource(ctx, workID, itemID)
	if err != nil {
		return nil, err
	}
	if data, err := s.sidecarCover(ctx, source); err == nil {
		return data, nil
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	key := videoSourceCacheKey(source)
	result, err := s.covers.do(ctx, key, func(ctx context.Context) (coverResult, error) {
		if legacy, err := s.legacyCover(ctx, source); err == nil {
			return coverResult{data: legacy, manual: true}, nil
		} else if ctx.Err() != nil {
			return coverResult{}, ctx.Err()
		}
		if data, err := s.readCoverCache(key); err == nil {
			return coverResult{data: data, hit: true}, nil
		}
		if s.isNegative(key) || s.video == nil || s.ffmpegPath == "" {
			return coverResult{}, ErrVideoCoverUnavailable
		}
		data, err := s.extractCoverOnce(ctx, source, key)
		if err != nil && ctx.Err() == nil {
			s.markNegative(key)
		}
		return coverResult{data: data}, err
	})
	if ctx.Err() == nil && !result.manual {
		if result.hit {
			s.coverHits.Add(1)
		} else {
			s.coverMisses.Add(1)
		}
	}
	return result.data, err
}

type coverCandidate struct {
	data    []byte
	quality mediaasset.FrameQuality
}

func (s *VideoCardService) cacheCover(key string, data []byte) []byte {
	if err := s.writeCoverCache(key, data); err != nil {
		// A read-only cache directory must not hide an otherwise valid frame.
		return data
	}
	return data
}

func (s *VideoCardService) extractCoverOnce(ctx context.Context, source *VideoSource, key string) ([]byte, error) {
	resolved, err := s.video.resolve(ctx, source.WorkID, source.ItemID)
	if err != nil {
		return nil, ErrVideoCoverUnavailable
	}
	durationMs := int64(0)
	if ms, state := s.readMetaCache(key); state == "ready" {
		durationMs = ms
	} else {
		probeCtx, cancel := context.WithTimeout(ctx, videoProbeTimeout)
		ms, _ := s.ensureDuration(probeCtx, key, resolved)
		cancel()
		durationMs = ms
	}
	select {
	case s.extractSem <- struct{}{}:
		defer func() { <-s.extractSem }()
	case <-ctx.Done():
		return nil, ErrVideoCoverUnavailable
	}
	dir := filepath.Join(s.cacheDir, "covers")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, ErrVideoCoverUnavailable
	}
	// Keep the existing per-cover processing budget: all quality retries share
	// one videoExtractTimeout deadline instead of multiplying it per candidate.
	budgetCtx, cancelBudget := context.WithTimeout(ctx, videoExtractTimeout)
	defer cancelBudget()
	var best *coverCandidate
	for _, offset := range videoCoverCandidates(durationMs) {
		if budgetCtx.Err() != nil {
			break
		}
		tmp, err := os.CreateTemp(dir, ".extract-*.jpg")
		if err != nil {
			return nil, ErrVideoCoverUnavailable
		}
		tmpPath := tmp.Name()
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		quality, err := s.extractFrame(budgetCtx, resolved.absPath, offset, tmpPath)
		if err != nil {
			_ = os.Remove(tmpPath)
			if budgetCtx.Err() != nil {
				break
			}
			continue
		}
		data, err := os.ReadFile(tmpPath)
		_ = os.Remove(tmpPath)
		if err != nil || len(data) == 0 || len(data) > maxVideoCoverBytes {
			continue
		}
		if _, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil {
			continue
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if quality.Acceptable() {
			return s.cacheCover(key, data), nil
		}
		// Pure black and blank frames are never cached as a cover. A merely
		// blurry frame is kept only as a last resort if no sharper frame is
		// available within the budget.
		if !quality.Black && !quality.Blank {
			if best == nil || quality.Sharpness > best.quality.Sharpness {
				best = &coverCandidate{data: data, quality: quality}
			}
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if best != nil {
		return s.cacheCover(key, best.data), nil
	}
	return nil, ErrVideoCoverUnavailable
}

// videoCoverCandidates keeps the original middle/5s/1s/0s order for normal
// material and adds a few spread-out quality fallbacks only when a candidate is
// unusable (for example a long black opening). Normal extraction still stops
// on the first acceptable frame, so the common path stays a single ffmpeg call.
func videoCoverCandidates(durationMs int64) []float64 {
	base := videoCoverOffsets(durationMs)
	if durationMs <= 0 || len(base) == 0 {
		return base
	}
	durationSec := float64(durationMs) / 1000
	out := make([]float64, 0, len(base)+3)
	seen := map[string]bool{}
	add := func(offset float64) {
		if offset < 0 {
			return
		}
		key := strconv.FormatFloat(offset, 'f', 3, 64)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, offset)
	}
	add(base[0])
	add(durationSec * 0.75)
	add(durationSec * 0.25)
	add(durationSec * 0.9)
	for _, offset := range base[1:] {
		add(offset)
	}
	return out
}

// videoCoverOffsets picks a representative frame: middle of the video when
// duration is known, then the same 5s/1s/0s fallbacks the preview generator
// uses for short or unprobeable files.
func videoCoverOffsets(durationMs int64) []float64 {
	candidates := []float64{}
	if durationMs > 0 {
		durationSec := float64(durationMs) / 1000
		mid := durationSec / 2
		if mid > 0 {
			candidates = append(candidates, mid)
		}
		for _, offset := range []float64{5, 1, 0} {
			if offset < durationSec {
				candidates = append(candidates, offset)
			}
		}
	} else {
		candidates = append(candidates, 5, 1, 0)
	}
	out := make([]float64, 0, len(candidates))
	seen := map[string]bool{}
	for _, offset := range candidates {
		if offset < 0 {
			continue
		}
		key := strconv.FormatFloat(offset, 'f', 3, 64)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, offset)
	}
	return out
}

func (s *VideoCardService) extractFrame(ctx context.Context, absPath string, offsetSec float64, outPath string) (mediaasset.FrameQuality, error) {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y"}
	if offsetSec > 0 {
		args = append(args, "-ss", strconv.FormatFloat(offsetSec, 'f', 3, 64))
	}
	args = append(args,
		"-i", absPath,
		"-frames:v", "1",
		"-vf", fmt.Sprintf("scale=%d:-2:out_range=pc,format=yuvj420p", videoCoverJPEGWidth),
		"-q:v", "3",
		outPath,
	)
	cmd := exec.CommandContext(ctx, s.ffmpegPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return mediaasset.FrameQuality{}, fmt.Errorf("extract frame: %w", err)
	}
	info, err := os.Stat(outPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxVideoCoverBytes {
		return mediaasset.FrameQuality{}, ErrVideoCoverUnavailable
	}
	// Decode the whole frame so a truncated or bogus file is never cached or
	// served as a cover, and score it in-memory for quality-aware selection.
	img, err := mediaasset.DecodeImage(outPath)
	if err != nil {
		return mediaasset.FrameQuality{}, ErrVideoCoverUnavailable
	}
	if img.Bounds().Dx() <= 0 || img.Bounds().Dy() <= 0 {
		return mediaasset.FrameQuality{}, ErrVideoCoverUnavailable
	}
	return mediaasset.AnalyzeFrame(img), nil
}

var ffmpegDurationPattern = regexp.MustCompile(`Duration:\s*(\d+):(\d+):(\d+(?:\.\d+)?)`)

func (s *VideoCardService) probeDuration(ctx context.Context, absPath string, entry *videoMetaCacheEntry) (int64, error) {
	if s.ffprobePath != "" {
		probeCtx, cancel := context.WithTimeout(ctx, videoProbeTimeout)
		cmd := exec.CommandContext(probeCtx, s.ffprobePath,
			"-v", "error", "-print_format", "json", "-show_format", "-show_streams", absPath)
		out, err := cmd.Output()
		cancel()
		if err == nil {
			if ms := parseFFprobeDuration(out); ms > 0 {
				if info, err := parseFFprobeInfo(out); err == nil {
					entry.Width, entry.Height = info.Width, info.Height
				}
				return ms, nil
			}
		}
	}
	return s.ffmpegDuration(ctx, absPath)
}

func (s *VideoCardService) ffmpegDuration(ctx context.Context, absPath string) (int64, error) {
	if s.ffmpegPath == "" {
		return 0, ErrVideoCoverUnavailable
	}
	probeCtx, cancel := context.WithTimeout(ctx, videoProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, s.ffmpegPath, "-hide_banner", "-nostdin", "-i", absPath)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	_ = cmd.Run() // ffmpeg -i exits non-zero when no output file is given
	match := ffmpegDurationPattern.FindStringSubmatch(stderr.String())
	if len(match) != 4 {
		return 0, ErrVideoCoverUnavailable
	}
	hours, _ := strconv.ParseInt(match[1], 10, 64)
	minutes, _ := strconv.ParseInt(match[2], 10, 64)
	seconds, _ := strconv.ParseFloat(match[3], 64)
	ms := int64(float64(hours*3600+minutes*60)*1000 + seconds*1000 + 0.5)
	if ms <= 0 || ms > maxVideoProgressMs {
		return 0, ErrVideoCoverUnavailable
	}
	return ms, nil
}

func parseFFprobeDuration(raw []byte) int64 {
	var parsed struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			Duration string `json:"duration"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return 0
	}
	best := 0.0
	if value, err := strconv.ParseFloat(strings.TrimSpace(parsed.Format.Duration), 64); err == nil && value > best {
		best = value
	}
	for _, stream := range parsed.Streams {
		if value, err := strconv.ParseFloat(strings.TrimSpace(stream.Duration), 64); err == nil && value > best {
			best = value
		}
	}
	if best <= 0 {
		return 0
	}
	ms := int64(best*1000 + 0.5)
	if ms <= 0 || ms > maxVideoProgressMs {
		return 0
	}
	return ms
}

// ensureDuration probes one resolved file once, sharing the result with
// concurrent callers for the same item signature.
func (s *VideoCardService) ensureDuration(ctx context.Context, key string, resolved *resolvedVideo) (int64, string) {
	if key != videoSourceCacheKey(resolved.source) {
		return 0, "pending"
	}
	if ms, state := s.readMetaCache(key); state == "ready" || state == "unavailable" {
		return ms, state
	}
	result, err := s.probes.do(ctx, key, func(ctx context.Context) (probeResult, error) {
		ms, state := s.probeAndStore(ctx, key, resolved)
		return probeResult{ms, state}, nil
	})
	if err != nil {
		return 0, "pending"
	}
	return result.ms, result.state
}

func (s *VideoCardService) probeAndStore(ctx context.Context, key string, resolved *resolvedVideo) (int64, string) {
	if ms, state := s.readMetaCache(key); state == "ready" || state == "unavailable" {
		return ms, state
	}
	select {
	case s.probeSem <- struct{}{}:
		defer func() { <-s.probeSem }()
	case <-ctx.Done():
		return 0, "pending"
	}
	entry := videoMetaCacheEntry{Status: "unavailable", UpdatedAt: s.now().Unix()}
	var ms int64
	var err error
	if s.video.stream != nil && s.ffprobePath != "" && s.video.stream.probes.ffprobePath == s.ffprobePath {
		sig := sourceSignature(resolved)
		info, ready, _ := s.video.stream.probes.Get(ctx, sig, resolved.source.ItemID, resolved.absPath, videoProbeTimeout, probeCard)
		if !ready || ctx.Err() != nil || sourceSignature(resolved) != sig {
			return 0, "pending"
		}
		// Duration-only results still work for cards; playback requires a video stream.
		if info.DurationMs > 0 && info.DurationMs <= maxVideoProgressMs {
			entry.Width, entry.Height = info.Width, info.Height
			ms = info.DurationMs
		} else {
			ms, err = s.ffmpegDuration(ctx, resolved.absPath)
		}
	} else {
		ms, err = s.probeDuration(ctx, resolved.absPath, &entry)
	}
	if ctx.Err() != nil {
		return 0, "pending"
	}
	if err == nil && ms > 0 {
		entry.Status = "ready"
		entry.DurationMs = ms
		s.writeMetaCache(key, entry)
		return ms, "ready"
	}
	s.writeMetaCache(key, entry)
	return 0, "unavailable"
}

// Meta returns the duration state of one visible video item. Hidden or
// cross-work ids return ErrNotFound; a visible item whose file cannot be
// probed returns durationState "unavailable" instead of an error.
func (s *VideoCardService) Meta(ctx context.Context, userID int64, workID, itemID string) (*VideoItemMetaDTO, error) {
	if s == nil || s.store == nil {
		return nil, ErrVideoCoverUnavailable
	}
	source, err := s.store.GetVisibleVideoSource(ctx, workID, itemID)
	if err != nil {
		return nil, err
	}
	dto := &VideoItemMetaDTO{WorkID: source.WorkID, ItemID: source.ItemID, DurationState: "unavailable", Quality: "unknown"}
	if userID > 0 {
		if progress, err := s.store.GetVideoProgress(ctx, userID, workID, itemID); err == nil && progress.DurationMs > 0 {
			dto.DurationMs = progress.DurationMs
			dto.DurationState = "ready"
			_, pixels := s.searchMeta(*source, progress.DurationMs, true)
			dto.Quality = videoQualityBucket(pixels)
			return dto, nil
		}
	}
	key := videoSourceCacheKey(source)
	if ms, state := s.readMetaCache(key); state == "ready" {
		dto.DurationMs = ms
		dto.DurationState = "ready"
		_, pixels := s.searchMeta(*source, ms, true)
		dto.Quality = videoQualityBucket(pixels)
		return dto, nil
	} else if state == "unavailable" {
		return dto, nil
	}
	if s.video == nil {
		return dto, nil
	}
	resolved, err := s.video.resolve(ctx, workID, itemID)
	if err != nil {
		return dto, nil
	}
	ms, state := s.ensureDuration(ctx, key, resolved)
	switch state {
	case "ready":
		dto.DurationMs = ms
		dto.DurationState = "ready"
		_, pixels := s.searchMeta(*source, ms, true)
		dto.Quality = videoQualityBucket(pixels)
	case "unavailable":
		dto.DurationState = "unavailable"
	default:
		dto.DurationState = "pending"
	}
	return dto, nil
}
