package v2

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nianzhibai/91/backend/internal/localpath"
	"github.com/nianzhibai/91/backend/internal/playback"
)

// ErrVideoProcessing means a compatibility copy is still being generated.
var ErrVideoProcessing = errors.New("v2: video compatibility asset is processing")

// VideoService resolves visible video items through a read-only media root and
// serves playback through either the adaptive HLS pipeline (when the client
// announces browser capabilities) or the legacy whole-file compatibility
// pipeline for older clients. Every manifest, playlist, segment, hover clip
// and cache-backed response re-checks visibility and authentication first.
type VideoService struct {
	foreground   atomic.Int64
	lastPlayback atomic.Int64
	store        *Store
	root         *os.Root
	rootPath     string
	playback     *playback.Service
	stream       *streamManager
	opts         VideoServiceOptions

	prewarmCancel context.CancelFunc
	prewarmWg     sync.WaitGroup
	prewarmMu     sync.Mutex
	prewarmDone   map[string]bool
	prewarmMax    int
}

// Short range requests often finish before the next background idle check.
func (s *VideoService) finishForeground() {
	s.lastPlayback.Store(time.Now().UnixMilli())
	s.foreground.Add(-1)
}

func (s *VideoService) idleForDuplicates() bool {
	return s == nil || (s.foreground.Load() == 0 && time.Since(time.UnixMilli(s.lastPlayback.Load())) >= 5*time.Second && s.stream.isIdle())
}

type resolvedVideo struct {
	source  *VideoSource
	absPath string
	relPath string
}

// NewVideoService opens the read-only media root and creates a playback
// pipeline whose asset state lives in the V2 database. Optional
// VideoServiceOptions configure adaptive streaming, caches and idle prewarm.
func NewVideoService(store *Store, mediaRoot, assetDir, ffmpegPath, ffprobePath string, options ...VideoServiceOptions) (*VideoService, error) {
	if store == nil {
		return nil, errors.New("v2 video service: store is required")
	}
	mediaRoot = strings.TrimSpace(mediaRoot)
	if mediaRoot == "" {
		return nil, errors.New("v2 video service: media root is required")
	}
	info, err := os.Stat(mediaRoot)
	if err != nil {
		return nil, fmt.Errorf("stat v2 media root: %w", err)
	}
	if !info.IsDir() {
		return nil, errors.New("v2 video service: media root is not a directory")
	}
	rootPath, err := filepath.Abs(mediaRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve v2 media root: %w", err)
	}
	// Canonicalize the root once so containment checks compare equal paths on
	// systems where temporary directories are symlinked (for example /var).
	rootPath, err = filepath.EvalSymlinks(rootPath)
	if err != nil {
		return nil, fmt.Errorf("canonicalize v2 media root: %w", err)
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, fmt.Errorf("open v2 media root: %w", err)
	}
	pipe, err := playback.New(playback.Config{
		Assets:      store,
		AssetDir:    assetDir,
		FFmpegPath:  ffmpegPath,
		FFprobePath: ffprobePath,
	})
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	var opts VideoServiceOptions
	if len(options) > 0 {
		opts = options[0]
	}
	stream, err := newStreamManager(opts.Stream, assetDir, ffmpegPath, ffprobePath, nil)
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	stream.startReaper()
	service := &VideoService{
		store:       store,
		root:        root,
		rootPath:    rootPath,
		playback:    pipe,
		stream:      stream,
		opts:        opts,
		prewarmDone: make(map[string]bool),
	}
	if opts.Stream.IdlePrewarm {
		service.startPrewarm()
	}
	return service, nil
}

func (s *VideoService) Close() error {
	if s == nil {
		return nil
	}
	if s.prewarmCancel != nil {
		s.prewarmCancel()
		s.prewarmWg.Wait()
	}
	if s.stream != nil {
		s.stream.Close()
	}
	if s.root == nil {
		return nil
	}
	return s.root.Close()
}

// StreamStatus exposes bounded cache and job counters for tests and reports.
func (s *VideoService) StreamStatus() StreamStats {
	if s == nil || s.stream == nil {
		return StreamStats{}
	}
	return s.stream.stats()
}

func (s *VideoService) resolve(ctx context.Context, workID, itemID string) (*resolvedVideo, error) {
	if s == nil || s.root == nil {
		return nil, errors.New("v2 video service is not configured")
	}
	source, err := s.store.GetVisibleVideoSource(ctx, workID, itemID)
	if err != nil {
		return nil, err
	}
	if err := ValidateRelPath(source.Path); err != nil {
		return nil, ErrNotFound
	}
	rel := filepath.FromSlash(source.Path)
	file, err := openMediaSource(s.root, source.Path, source.phase, source.SizeBytes, source.MtimeNS, source.dev, source.Inode)
	if err != nil {
		return nil, ErrVideoUnavailable
	}
	info, statErr := file.Stat()
	closeErr := file.Close()
	if statErr != nil || closeErr != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return nil, ErrVideoUnavailable
	}
	abs, err := filepath.EvalSymlinks(filepath.Join(s.rootPath, rel))
	if err != nil {
		return nil, ErrVideoUnavailable
	}
	cleanAbs, ok := localpath.Within(s.rootPath, abs)
	if !ok || (source.phase == ingestPhase && cleanAbs != filepath.Join(s.rootPath, rel)) {
		return nil, ErrVideoUnavailable
	}
	if info, err := os.Stat(cleanAbs); err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return nil, ErrVideoUnavailable
	}
	return &resolvedVideo{source: source, absPath: cleanAbs, relPath: source.Path}, nil
}

// CheckVisibleVideo reports whether a visible video item resolves to a real,
// non-empty file inside the read-only media root. It reuses the playback
// resolution so association checks and playback enforce the same rules.
func (s *VideoService) CheckVisibleVideo(ctx context.Context, workID, itemID string) error {
	_, err := s.resolve(ctx, workID, itemID)
	return err
}

func (s *VideoService) assetSignatureParts(v *resolvedVideo) []string {
	return []string{strconv.FormatInt(v.source.Inode, 10)}
}

// PlaybackManifestRequest carries the per-request playback parameters. Caps is
// the browser capability list produced by the player; an empty Caps keeps the
// exact legacy manifest/compat behavior for older clients and API tests.
type PlaybackManifestRequest struct {
	UserID       int64
	Selected     string
	Prepare      bool
	Prefetch     bool
	PreferCached bool
	Refresh      bool
	Caps         string
	StartSeconds float64
}

// Manifest lists original and compatibility sources for one visible video
// item. With browser capabilities it returns a strategy (direct, remux, audio
// or transcode) and, for non-direct media, an adaptive HLS session; without
// capabilities it preserves the legacy whole-file compatibility pipeline.
func (s *VideoService) Manifest(ctx context.Context, workID, itemID string, req PlaybackManifestRequest) (*VideoPlaybackManifestDTO, error) {
	s.foreground.Add(1)
	defer s.finishForeground()
	resolved, err := s.resolve(ctx, workID, itemID)
	if err != nil {
		return nil, err
	}
	selected := strings.TrimSpace(req.Selected)
	if selected == "" && req.Prepare {
		selected = "compat"
	}
	if selected != "" && selected != "original" && selected != "compat" {
		return nil, fmt.Errorf("%w: unknown playback source", ErrInvalidParam)
	}
	if req.Prepare && selected == "original" {
		return nil, fmt.Errorf("%w: original playback does not need preparation", ErrInvalidParam)
	}
	workID = resolved.source.WorkID
	itemID = resolved.source.ItemID
	originalURL := "/p/v2/" + workID + "/" + itemID
	resolveURL := "/api/works/" + workID + "/items/" + itemID + "/playback?source=compat"
	prepareURL := "/api/works/" + workID + "/items/" + itemID + "/playback/prepare?source=compat"
	manifest := &VideoPlaybackManifestDTO{
		WorkID:    workID,
		ItemID:    itemID,
		WorkTitle: resolved.source.WorkTitle,
		FileName:  resolved.source.FileName,
		MediaType: "video",
		Sources: []VideoPlaybackSourceDTO{
			{
				ID:        "original",
				Label:     "原画播放",
				Kind:      "original",
				Protocol:  "file",
				Status:    "ready",
				URL:       originalURL,
				MediaType: videoContentType(resolved.source.FileName),
			},
			{
				ID:         "compat",
				Label:      "兼容播放",
				Kind:       "transcoded",
				Protocol:   "file",
				Status:     "unknown",
				ResolveURL: resolveURL,
				PrepareURL: prepareURL,
				MediaType:  "video/mp4",
			},
		},
	}
	caps := parsePlaybackCapabilities(req.Caps)
	adaptive := caps.explicit && caps.supportsHLS()
	if !adaptive {
		if selected == "" || selected == "original" {
			return manifest, nil
		}
		return s.prepareLegacyCompat(ctx, manifest, resolved, req.Refresh)
	}

	sig := sourceSignature(resolved)
	wait := 700 * time.Millisecond
	if selected == "compat" || req.Prepare {
		wait = 4 * time.Second
	}
	demand := probePlayback
	if req.Prefetch && selected == "" {
		demand = probePrefetch
	}
	probe, ready, probeErr := s.stream.probes.Get(ctx, sig, itemID, resolved.absPath, wait, demand)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if ready && probeErr != nil {
		manifest.ProbeState = "failed"
		if selected == "compat" || req.Prepare {
			return s.prepareLegacyCompat(ctx, manifest, resolved, req.Refresh)
		}
		return manifest, nil
	}
	if !ready {
		manifest.ProbeState = "pending"
		if selected == "compat" || req.Prepare {
			compat := &manifest.Sources[1]
			compat.Status = "processing"
			compat.Message = "正在分析媒体信息"
		}
		return manifest, nil
	}
	manifest.ProbeState = "ready"
	manifest.DurationMs = probe.DurationMs
	strategy := classifyPlayback(probe, caps)
	manifest.Strategy = string(strategy)
	manifest.Sources[0].MediaType = originalMediaTypeForProbe(&probe, resolved.source.FileName)
	s.stream.cache.InvalidateItemExcept(itemID, sig)

	if strategy == PlaybackDirect {
		manifest.Preferred = "original"
		if selected == "compat" {
			compat := &manifest.Sources[1]
			compat.Label = playbackStrategyLabel(strategy)
			compat.Strategy = string(strategy)
			compat.Protocol = "file"
			compat.Status = "ready"
			compat.URL = originalURL
			compat.MediaType = manifest.Sources[0].MediaType
		}
		return manifest, nil
	}

	manifest.Preferred = "compat"
	compat := &manifest.Sources[1]
	compat.Label = playbackStrategyLabel(strategy)
	compat.Strategy = string(strategy)
	compat.Protocol = "hls"
	compat.MediaType = "application/vnd.apple.mpegurl"
	compat.SegmentSeconds = s.stream.cfg.SegmentSeconds
	compat.DurationMs = probe.DurationMs
	if selected == "" || selected == "original" {
		// A plain manifest stays side-effect free: the player posts prepare to
		// create the session and receive a playlist URL.
		return manifest, nil
	}

	startMs := int64(0)
	if req.StartSeconds > 0 && !math.IsNaN(req.StartSeconds) && !math.IsInf(req.StartSeconds, 0) {
		startMs = int64(math.Round(req.StartSeconds * 1000))
	}
	startMs = clampStartMs(startMs, probe.DurationMs)
	// Only players that can seek within a complete playlist may use a zero
	// base for resume. Pin it until the new session owns its protection.
	var validated *cacheEntry
	if req.Prepare && req.PreferCached && !req.Refresh && startMs > 0 {
		key := s.stream.hlsKey(itemID, sig, strategy, 0)
		if entry, ok := s.stream.cache.lookup(key, cacheKindHLS, true); ok {
			defer s.stream.cache.Protect(key, -1)
			if playableHLS(entry.Path, startMs) {
				validated = entry
				startMs = 0
			}
		}
	}
	if req.Refresh {
		s.stream.resetFailedJob(resolved, sig, strategy, startMs, probe.DurationMs)
	}
	var job *streamJob
	var session *hlsSession
	// The last viewer can leave between job lookup and session registration.
	for attempt := 0; session == nil && attempt < 2; attempt++ {
		job, err = s.stream.ensureJobWithCache(resolved, sig, probe, strategy, startMs, validated)
		if err != nil {
			return s.prepareLegacyCompat(ctx, manifest, resolved, req.Refresh)
		}
		session = s.stream.ensureSession(req.UserID, workID, itemID, job, startMs, req.Prepare)
	}
	if session == nil {
		return nil, ErrVideoUnavailable
	}
	compat.URL = "/p/v2/" + workID + "/" + itemID + "/hls/" + session.ID + "/index.m3u8"
	compat.CancelURL = "/api/works/" + workID + "/items/" + itemID + "/playback/session/" + session.ID
	compat.StartSeconds = float64(startMs) / 1000

	snap := s.stream.jobState(job)
	if snap.state == jobStateFailed || snap.state == jobStateCanceled {
		_ = s.stream.cancelSession(req.UserID, session.ID, workID, itemID)
		return s.prepareLegacyCompat(ctx, manifest, resolved, req.Refresh)
	}
	if req.Prepare {
		timeout := time.Duration(s.stream.cfg.StartupTimeoutSeconds)*time.Second*2 + 2*time.Second
		state, _, _ := s.stream.waitJob(ctx, job, timeout)
		if ctx.Err() != nil {
			if !s.stream.sessionServed(session.ID) {
				_ = s.stream.cancelSession(req.UserID, session.ID, workID, itemID)
			}
			return nil, ctx.Err()
		}
		if state == jobStateFailed || state == jobStateCanceled {
			_ = s.stream.cancelSession(req.UserID, session.ID, workID, itemID)
			return s.prepareLegacyCompat(ctx, manifest, resolved, req.Refresh)
		}
		snap.state = state
	}
	if snap.state == jobStateReady || snap.state == jobStateDone {
		compat.Status = "ready"
		compat.Message = ""
		return manifest, nil
	}
	compat.Status = "processing"
	compat.Message = "正在准备自适应播放，完成后自动播放"
	return manifest, nil
}

// prepareLegacyCompat runs the original whole-file compatibility pipeline. It
// keeps old API clients working and is also the reliable fallback when the
// adaptive HLS job fails (for example an unsupported/corrupt source).
func (s *VideoService) prepareLegacyCompat(ctx context.Context, manifest *VideoPlaybackManifestDTO, resolved *resolvedVideo, refresh bool) (*VideoPlaybackManifestDTO, error) {
	originalURL := manifest.Sources[0].URL
	itemID := manifest.ItemID
	result, err := s.playback.PrepareLocal(ctx, itemID, resolved.absPath, s.assetSignatureParts(resolved), refresh)
	if err != nil {
		return nil, err
	}
	compat := &manifest.Sources[1]
	compat.Protocol = "file"
	compat.MediaType = "video/mp4"
	compat.Label = "兼容播放"
	compat.Strategy = ""
	compat.URL = ""
	compat.CancelURL = ""
	compat.StartSeconds = 0
	compat.SegmentSeconds = 0
	compat.Message = ""
	switch result.Status {
	case playback.StatusDirect:
		compat.Status = "ready"
		compat.URL = originalURL
	case playback.StatusReady:
		compat.Status = "ready"
		compat.URL = originalURL + "?source=compat"
	case playback.StatusProcessing:
		compat.Status = "processing"
		compat.Message = "正在准备兼容副本，完成后自动播放"
	case playback.StatusFailed:
		compat.Status = "unavailable"
		compat.Message = "播放兼容副本生成失败，请重试"
	default:
		compat.Status = "unavailable"
		compat.Message = "播放兼容副本暂不可用"
	}
	return manifest, nil
}

// ServeHLS serves one playlist/init/segment request after re-checking current
// visibility and session ownership.
func (s *VideoService) ServeHLS(w http.ResponseWriter, r *http.Request, userID int64, workID, itemID, sessionID, resource string) error {
	s.foreground.Add(1)
	defer s.finishForeground()
	if s == nil || s.stream == nil {
		return ErrVideoUnavailable
	}
	resolved, err := s.resolve(r.Context(), workID, itemID)
	if err != nil {
		return err
	}
	sig := sourceSignature(resolved)
	return s.stream.serveResource(w, r, userID, resolved.source.WorkID, resolved.source.ItemID, sig, sessionID, resource)
}

// CancelSession stops an adaptive session owned by userID; when it was the
// last viewer of an unfinished job the ffmpeg process and temporary files are
// cleaned up immediately.
func (s *VideoService) CancelSession(ctx context.Context, userID int64, workID, itemID, sessionID string) error {
	if s == nil || s.stream == nil {
		return ErrNotFound
	}
	resolved, err := s.resolve(ctx, workID, itemID)
	if err != nil {
		return err
	}
	return s.stream.cancelSession(userID, sessionID, resolved.source.WorkID, resolved.source.ItemID)
}

// Hover returns the bounded low-resolution hover preview for one visible item.
func (s *VideoService) Hover(ctx context.Context, workID, itemID string) (*VideoHoverDTO, error) {
	if s == nil || s.stream == nil {
		return nil, ErrVideoUnavailable
	}
	resolved, err := s.resolve(ctx, workID, itemID)
	if err != nil {
		return nil, err
	}
	sig := sourceSignature(resolved)
	var probePtr *mediaProbeInfo
	if info, ready, probeErr := s.stream.probes.Get(ctx, sig, itemID, resolved.absPath, 500*time.Millisecond, probePlayback); ready && probeErr == nil {
		probePtr = &info
	}
	return s.stream.Hover(ctx, resolved, sig, probePtr, 1200*time.Millisecond), nil
}

// ServeHover serves a completed hover clip after re-checking visibility.
func (s *VideoService) ServeHover(w http.ResponseWriter, r *http.Request, workID, itemID, version string) error {
	if s == nil || s.stream == nil {
		return ErrVideoUnavailable
	}
	resolved, err := s.resolve(r.Context(), workID, itemID)
	if err != nil {
		return err
	}
	sig := sourceSignature(resolved)
	return s.stream.ServeHover(w, r, resolved, sig, version)
}

// Serve streams one visible video item. Original and generated compatibility
// copies both re-resolve visibility and use http.ServeContent/http.ServeFile
// for Range and HEAD semantics. Cache-Control is private, no-store so a later
// hidden or removed item cannot be replayed from browser cache.
func (s *VideoService) Serve(w http.ResponseWriter, r *http.Request, workID, itemID string) error {
	s.foreground.Add(1)
	defer s.finishForeground()
	resolved, err := s.resolve(r.Context(), workID, itemID)
	if err != nil {
		return err
	}
	source := strings.TrimSpace(r.URL.Query().Get("source"))
	switch source {
	case "", "original":
		return s.serveOriginal(w, r, resolved)
	case "compat", "cloud-local":
		result, err := s.playback.PrepareLocal(r.Context(), resolved.source.ItemID, resolved.absPath, s.assetSignatureParts(resolved), false)
		if err != nil {
			return err
		}
		switch result.Status {
		case playback.StatusDirect:
			return s.serveOriginal(w, r, resolved)
		case playback.StatusReady:
			return s.playback.ServeAssetWithCache(w, r, result.LocalPath, "private, no-store")
		case playback.StatusProcessing:
			return ErrVideoProcessing
		default:
			return ErrVideoUnavailable
		}
	default:
		return ErrNotFound
	}
}

func (s *VideoService) serveOriginal(w http.ResponseWriter, r *http.Request, resolved *resolvedVideo) error {
	src := resolved.source
	file, err := openMediaSource(s.root, src.Path, src.phase, src.SizeBytes, src.MtimeNS, src.dev, src.Inode)
	if err != nil {
		return ErrVideoUnavailable
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return ErrVideoUnavailable
	}
	w.Header().Set("Content-Type", videoContentType(resolved.source.FileName))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, resolved.source.FileName, info.ModTime(), file)
	return nil
}

func videoContentType(fileName string) string {
	switch strings.ToLower(filepath.Ext(fileName)) {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	case ".mkv":
		return "video/x-matroska"
	case ".avi":
		return "video/x-msvideo"
	case ".ogv", ".ogg":
		return "video/ogg"
	case ".mpeg", ".mpg":
		return "video/mpeg"
	default:
		return "application/octet-stream"
	}
}

// ---------------------------------------------------------------------------
// Optional conservative idle prewarm: only runs when explicitly enabled, only
// while no playback/hover work is active, and only produces probe records and
// bounded short hover clips (never full transcodes or library-wide jobs).

func (s *VideoService) startPrewarm() {
	maxItems := s.opts.Stream.IdlePrewarmMaxItems
	if maxItems <= 0 {
		maxItems = 10
	}
	s.prewarmMax = maxItems
	ctx, cancel := context.WithCancel(context.Background())
	s.prewarmCancel = cancel
	s.prewarmWg.Add(1)
	go func() {
		defer s.prewarmWg.Done()
		s.runPrewarm(ctx)
	}()
}

func (s *VideoService) prewarmRemaining() int {
	s.prewarmMu.Lock()
	defer s.prewarmMu.Unlock()
	return s.prewarmMax - len(s.prewarmDone)
}

func (s *VideoService) markPrewarm(workID, itemID string) bool {
	s.prewarmMu.Lock()
	defer s.prewarmMu.Unlock()
	key := workID + "\x00" + itemID
	if s.prewarmDone[key] || len(s.prewarmDone) >= s.prewarmMax {
		return false
	}
	s.prewarmDone[key] = true
	return true
}

func (s *VideoService) runPrewarm(ctx context.Context) {
	interval := time.Duration(s.stream.cfg.IdlePrewarmIntervalSeconds) * time.Second
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	offset := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if s.prewarmRemaining() <= 0 {
			return
		}
		if !s.stream.isIdle() {
			continue
		}
		items, err := s.store.ListVisibleVideoPaths(ctx, s.prewarmMax, offset)
		if err != nil {
			return
		}
		if len(items) == 0 {
			return
		}
		offset += len(items)
		for _, item := range items {
			if ctx.Err() != nil || s.prewarmRemaining() <= 0 {
				return
			}
			if !s.stream.isIdle() {
				return
			}
			if !s.markPrewarm(item.WorkID, item.ItemID) {
				continue
			}
			resolved, err := s.resolve(ctx, item.WorkID, item.ItemID)
			if err != nil {
				continue
			}
			sig := sourceSignature(resolved)
			info, ready, probeErr := s.stream.probes.Get(ctx, sig, item.ItemID, resolved.absPath, 5*time.Second, probePrefetch)
			if ctx.Err() != nil || !ready || !s.stream.isIdle() {
				return
			}
			if probeErr == nil {
				s.stream.HoverReady(resolved, sig, &info)
			}
		}
	}
}
