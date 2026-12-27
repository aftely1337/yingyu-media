package v2

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nianzhibai/91/backend/internal/monitor"
)

const (
	jobStateStarting = "starting"
	jobStateReady    = "ready"
	jobStateDone     = "done"
	jobStateFailed   = "failed"
	jobStateCanceled = "canceled"

	hlsFailureRetention = 45 * time.Second
)

var hlsResourcePattern = regexp.MustCompile(`^(index\.m3u8|init\.mp4|seg-[0-9]{6}\.m4s)$`)

type hlsSession struct {
	ID         string
	UserID     int64
	WorkID     string
	ItemID     string
	JobKey     string
	StartMs    int64
	CreatedAt  time.Time
	LastAccess time.Time
	inFlight   int
	served     bool
	prepared   bool
}

type jobAttempt struct {
	strategy PlaybackStrategy
	profile  string
	hardware *HardwareBackend
	hwDecode bool
}

type streamJob struct {
	Key         string
	ID          string
	CacheKey    string
	Cacheable   bool
	Dir         string
	WorkID      string
	ItemID      string
	Sig         string
	Strategy    PlaybackStrategy
	StartMs     int64
	RemainingMs int64
	SegSeconds  int
	SourcePath  string
	VideoCodec  string
	HasVideo    bool
	HasAudio    bool
	Width       int
	Height      int
	CreatedAt   time.Time

	state            string
	degraded         bool
	hwUsed           bool
	attempts         int
	failReason       string
	failedAt         time.Time
	finishedAt       time.Time
	playlistDuration float64
	playlistComplete bool
	lastAccess       time.Time
	sessionCount     int
	attempt          jobAttempt
	cmd              *exec.Cmd
	cancel           context.CancelFunc
	firstReady       chan struct{}
	done             chan struct{}
	firstOnce        sync.Once
	doneOnce         sync.Once
}

func (j *streamJob) closeFirstReady() {
	j.firstOnce.Do(func() { close(j.firstReady) })
}

func (j *streamJob) closeDone() {
	j.doneOnce.Do(func() { close(j.done) })
}

type streamManager struct {
	waiting         atomic.Int64
	hardwareRunning atomic.Int64
	softwareRunning atomic.Int64
	copying         atomic.Int64

	mu       sync.Mutex
	cfg      StreamOptions
	ffmpeg   string
	ffprobe  string
	cache    *artifactCache
	probes   *probeCache
	hw       *hardwareDetector
	root     string
	jobs     map[string]*streamJob
	sessions map[string]*hlsSession
	sessIdx  map[string]string
	sem      chan struct{}
	hoverSem chan struct{}
	hoverMu  sync.Mutex
	hover    map[string]*hoverClipJob

	ctx        context.Context
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	closeOnce  sync.Once
	reaperOnce sync.Once

	prewarmMu      sync.Mutex
	prewarmRunning bool
	prewarmDone    map[string]bool
	prewarmStop    chan struct{}
}

func newStreamManager(cfg StreamOptions, assetDir, ffmpegPath, ffprobePath string, forcedHW *HardwareBackend) (*streamManager, error) {
	cfg = cfg.withDefaults(assetDir)
	cache, err := newArtifactCache(cfg.CacheDir, cfg.CacheMaxBytes, cfg.CacheMaxEntries)
	if err != nil {
		return nil, err
	}
	root := cfg.CacheDir
	_ = os.MkdirAll(filepath.Join(root, "sessions"), 0o755)
	ctx, cancel := context.WithCancel(context.Background())
	m := &streamManager{
		cfg:      cfg,
		ffmpeg:   ffmpegPath,
		ffprobe:  ffprobePath,
		cache:    cache,
		probes:   newProbeCache(filepath.Join(root, "probes"), ffprobePath),
		hw:       newHardwareDetector(ffmpegPath, ffprobePath, cfg.HardwareAcceleration, forcedHW),
		root:     root,
		jobs:     make(map[string]*streamJob),
		sessions: make(map[string]*hlsSession),
		sessIdx:  make(map[string]string),
		sem:      make(chan struct{}, cfg.MaxConcurrentTranscodes),
		hoverSem: make(chan struct{}, 1),
		hover:    make(map[string]*hoverClipJob),
		ctx:      ctx,
		cancel:   cancel,
	}
	// Remove abandoned ephemeral session directories from a previous run.
	if entries, err := os.ReadDir(filepath.Join(root, "sessions")); err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				_ = os.RemoveAll(filepath.Join(root, "sessions", entry.Name()))
			}
		}
	}
	return m, nil
}

func (m *streamManager) startReaper() {
	m.reaperOnce.Do(func() {
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			interval := time.Duration(m.cfg.SessionIdleSeconds) * time.Second / 4
			if interval < 500*time.Millisecond {
				interval = 500 * time.Millisecond
			}
			if interval > 5*time.Second {
				interval = 5 * time.Second
			}
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-m.ctx.Done():
					return
				case <-ticker.C:
					m.reap()
				}
			}
		}()
	})
}

func (m *streamManager) reap() {
	now := time.Now()
	idle := time.Duration(m.cfg.SessionIdleSeconds) * time.Second
	type staleSession struct {
		id     string
		userID int64
	}
	var stale []staleSession
	m.mu.Lock()
	for _, session := range m.sessions {
		if session.inFlight == 0 && now.Sub(session.LastAccess) > idle {
			stale = append(stale, staleSession{id: session.ID, userID: session.UserID})
		}
	}

	for _, job := range m.jobs {
		if job.state == jobStateCanceled {
			continue
		}
		if job.state == jobStateFailed {
			if job.sessionCount == 0 && now.Sub(job.failedAt) > hlsFailureRetention {
				delete(m.jobs, job.Key)
			}
			continue
		}
		if job.state == jobStateDone {
			if job.sessionCount == 0 {
				if job.Cacheable {
					delete(m.jobs, job.Key)
				} else {
					dir := job.Dir
					delete(m.jobs, job.Key)
					_ = dir
					go os.RemoveAll(dir)
				}
			}
			continue
		}
		if job.sessionCount == 0 && now.Sub(job.lastAccess) > idle {
			m.cancelJobLocked(job, "idle timeout")
		}
	}
	m.mu.Unlock()
	for _, s := range stale {
		_ = m.cancelSession(s.userID, s.id, "", "")
	}
	m.reapHover(now)
	m.cache.Evict()
}

func (m *streamManager) sessionServed(sessionID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	session := m.sessions[sessionID]
	return session != nil && session.served
}

func (m *streamManager) isIdle() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sessions) > 0 {
		return false
	}
	for _, job := range m.jobs {
		if job.state == jobStateStarting || job.state == jobStateReady {
			return false
		}
	}
	m.hoverMu.Lock()
	defer m.hoverMu.Unlock()
	for _, job := range m.hover {
		if job.State == "processing" {
			return false
		}
	}
	return true
}

func (m *streamManager) Close() {
	if m == nil {
		return
	}
	m.closeOnce.Do(func() {
		m.cancel()
		m.mu.Lock()
		for _, job := range m.jobs {
			m.cancelJobLocked(job, "server shutdown")
		}
		m.mu.Unlock()
		done := make(chan struct{})
		go func() { m.wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	})
}

func (m *streamManager) hlsKey(itemID, sig string, strategy PlaybackStrategy, startMs int64) string {
	return shortKey("hls-v1", itemID, sig, string(strategy), strconv.Itoa(m.cfg.SegmentSeconds), strconv.FormatInt(startMs, 10))
}

// Only accept the local fMP4 dialect emitted by hlsArgs. Bound
// playlist work and open a constant number of resources, independent of
// library size. Remux segments can have different lengths between keyframes.
func playableHLS(dir string, startMs int64) bool {
	return playablePlaylist(dir, startMs, false)
}

// A growing EVENT playlist is only usable through its existing authorized
// session. Require a successor to buffer beyond the target while it grows.
func playablePlaylist(dir string, startMs int64, growing bool) bool {
	const maxPlaylist = 2 << 20
	const initMap = `#EXT-X-MAP:URI="init.mp4"`
	nonempty := func(name string) bool {
		info, err := os.Lstat(filepath.Join(dir, name))
		return err == nil && info.Mode().IsRegular() && info.Size() > 0
	}
	if !nonempty("index.m3u8") || !nonempty("init.mp4") {
		return false
	}
	f, err := os.Open(filepath.Join(dir, "index.m3u8"))
	if err != nil {
		return false
	}
	defer f.Close()
	reader := &io.LimitedReader{R: f, N: maxPlaylist + 1}
	scan := bufio.NewScanner(reader)
	next := func(want string) bool { return scan.Scan() && scan.Text() == want }
	if !next("#EXTM3U") || !next("#EXT-X-VERSION:7") || !scan.Scan() {
		return false
	}
	duration, found := strings.CutPrefix(scan.Text(), "#EXT-X-TARGETDURATION:")
	maxSeconds, err := strconv.Atoi(duration)
	if !found || err != nil || maxSeconds <= 0 || !next("#EXT-X-MEDIA-SEQUENCE:0") || !next("#EXT-X-PLAYLIST-TYPE:EVENT") || !scan.Scan() {
		return false
	}
	if scan.Text() == "#EXT-X-INDEPENDENT-SEGMENTS" && !scan.Scan() {
		return false
	}
	if scan.Text() != initMap {
		return false
	}
	count, target := 0, -1
	var elapsed float64
	for scan.Scan() {
		if scan.Text() == "#EXT-X-ENDLIST" {
			break
		}
		line, ok := strings.CutPrefix(scan.Text(), "#EXTINF:")
		if !ok || !strings.HasSuffix(line, ",") {
			return false
		}
		seconds, err := strconv.ParseFloat(strings.TrimSuffix(line, ","), 64)
		if err != nil || !(seconds > 0) || math.Round(seconds) > float64(maxSeconds) {
			return false
		}
		if !next(fmt.Sprintf("seg-%06d.m4s", count)) {
			return false
		}
		elapsed += seconds
		if target < 0 && math.Round(elapsed*1e6) > float64(startMs)*1000 {
			target = count
		}
		count++
	}
	complete := scan.Text() == "#EXT-X-ENDLIST"
	if !complete && (!growing || target+1 >= count) {
		return false
	}
	if scan.Scan() || scan.Err() != nil || reader.N == 0 || target < 0 || !nonempty("seg-000000.m4s") {
		return false
	}
	// A player may start decoding one fragment before the seek point or
	// immediately buffer its successor.
	for i := max(1, target-1); i <= min(count-1, target+1); i++ {
		if !nonempty(fmt.Sprintf("seg-%06d.m4s", i)) {
			return false
		}
	}
	return true
}

// ensureJob returns an active HLS job for the requested strategy/position,
// reusing a completed cached directory when available.
func (m *streamManager) ensureJob(resolved *resolvedVideo, sig string, probe mediaProbeInfo, strategy PlaybackStrategy, startMs int64) (*streamJob, error) {
	return m.ensureJobWithCache(resolved, sig, probe, strategy, startMs, nil)
}

func (m *streamManager) ensureJobWithCache(resolved *resolvedVideo, sig string, probe mediaProbeInfo, strategy PlaybackStrategy, startMs int64, validated *cacheEntry) (*streamJob, error) {
	itemID := resolved.source.ItemID
	workID := resolved.source.WorkID
	startMs = clampStartMs(startMs, probe.DurationMs)
	remaining := probe.DurationMs - startMs
	if remaining < 0 {
		remaining = 0
	}
	key := m.hlsKey(itemID, sig, strategy, startMs)
	cacheable := startMs == 0

	// Reserve the key through cache registration. Two builders for a key
	// would clear and write the same directory.
	m.mu.Lock()
	defer m.mu.Unlock()
	for {
		existing := m.jobs[key]
		if existing != nil && existing.state == jobStateCanceled {
			m.mu.Unlock()
			<-existing.done
			m.mu.Lock()
			continue
		}
		if existing != nil && existing.state != jobStateDone {
			existing.lastAccess = time.Now()
			return existing, nil
		}
		var entry *cacheEntry
		if cacheable {
			entry, _ = m.cache.lookup(key, cacheKindHLS, true)
		}
		if entry == nil && existing == nil {
			break
		}
		var dir string
		if entry != nil {
			dir = entry.Path
		} else if !cacheable {
			dir = existing.Dir
		}
		m.mu.Unlock()
		valid := (entry != nil && entry == validated) || (dir != "" && playableHLS(dir, 0))
		m.mu.Lock()
		if entry != nil {
			m.cache.Protect(key, -1)
		}
		if m.jobs[key] != existing {
			continue
		}
		if !valid {
			if entry == nil && cacheable && existing.sessionCount == 0 {
				delete(m.jobs, key)
				break
			}
			// A previous viewer may still read this directory. Rebuild in
			// a shared session directory without replacing that viewer's job.
			key = shortKey("repair", key)
			cacheable = false
			continue
		}
		if existing != nil {
			existing.lastAccess = time.Now()
			return existing, nil
		}
		if entry != nil {
			now := time.Now()
			job := &streamJob{
				Key: key, ID: randomHex(8), CacheKey: key, Cacheable: true, Dir: entry.Path,
				WorkID: workID, ItemID: itemID, Sig: sig, Strategy: strategy,
				StartMs: 0, RemainingMs: remaining, SegSeconds: m.cfg.SegmentSeconds,
				SourcePath: resolved.absPath, VideoCodec: probe.VideoCodec,
				HasVideo: probe.HasVideo, HasAudio: probe.HasAudio, Width: probe.Width, Height: probe.Height,
				CreatedAt: now, state: jobStateDone, playlistComplete: true, finishedAt: now,
				lastAccess: now, playlistDuration: float64(remaining) / 1000,
				firstReady: make(chan struct{}), done: make(chan struct{}),
			}
			job.closeFirstReady()
			job.closeDone()
			m.jobs[key] = job
			return job, nil
		}
	}

	now := time.Now()
	job := &streamJob{
		Key: key, ID: randomHex(8), CacheKey: key, Cacheable: cacheable,
		WorkID: workID, ItemID: itemID, Sig: sig, Strategy: strategy,
		StartMs: startMs, RemainingMs: remaining, SegSeconds: m.cfg.SegmentSeconds,
		SourcePath: resolved.absPath, VideoCodec: probe.VideoCodec,
		HasVideo: probe.HasVideo, HasAudio: probe.HasAudio, Width: probe.Width, Height: probe.Height,
		CreatedAt: now, state: jobStateStarting, lastAccess: now,
		firstReady: make(chan struct{}), done: make(chan struct{}),
	}
	if cacheable {
		entry := m.cache.RegisterBuilding(key, cacheKindHLS, itemID, sig, string(strategy), 0)
		job.Dir = entry.Path
	} else {
		job.CacheKey = ""
		job.Dir = filepath.Join(m.root, "sessions", job.ID)
		if err := os.MkdirAll(job.Dir, 0o755); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(m.ctx, 12*time.Hour)
	job.cancel = cancel
	m.jobs[key] = job
	m.wg.Add(1)
	go m.runJob(ctx, job)
	return job, nil
}

func (m *streamManager) resetFailedJob(resolved *resolvedVideo, sig string, strategy PlaybackStrategy, startMs, durationMs int64) {
	startMs = clampStartMs(startMs, durationMs)
	key := m.hlsKey(resolved.source.ItemID, sig, strategy, startMs)
	m.mu.Lock()
	if job := m.jobs[key]; job != nil && job.state == jobStateFailed && job.sessionCount == 0 {
		delete(m.jobs, key)
	}
	m.mu.Unlock()
}

func (m *streamManager) ensureSession(userID int64, workID, itemID string, job *streamJob, startMs int64, prepare bool) *hlsSession {
	idx := strconv.FormatInt(userID, 10) + "|" + job.Key
	now := time.Now()
	m.mu.Lock()
	if m.jobs[job.Key] != job || job.state == jobStateCanceled {
		m.mu.Unlock()
		return nil
	}
	// A new prepare owns its cancellation independently of a previous player.
	// Status polls reuse the current session without creating another viewer.
	if id, ok := m.sessIdx[idx]; ok {
		if session := m.sessions[id]; session != nil && (!prepare || (!session.prepared && !session.served)) {
			session.prepared = session.prepared || prepare
			session.LastAccess = now
			job.lastAccess = now
			m.mu.Unlock()
			if job.Cacheable {
				m.cache.touch(job.CacheKey)
			}
			return session
		}
	}
	session := &hlsSession{
		ID: randomHex(8), UserID: userID, WorkID: workID, ItemID: itemID,
		JobKey: job.Key, StartMs: startMs, CreatedAt: now, LastAccess: now, prepared: prepare,
	}
	m.sessions[session.ID] = session
	m.sessIdx[idx] = session.ID
	job.sessionCount++
	job.lastAccess = now
	if job.Cacheable {
		m.cache.Protect(job.CacheKey, 1)
	}
	m.mu.Unlock()
	return session
}

// sessionSnapshot returns a copy of session/job state for manifest rendering.
type sessionSnapshot struct {
	sessionID   string
	state       string
	failReason  string
	startMs     int64
	degraded    bool
	hwUsed      bool
	playlistDur float64
	playerCount int
}

func (m *streamManager) jobState(job *streamJob) sessionSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	state := job.state
	reason := job.failReason
	return sessionSnapshot{
		sessionID: "", state: state, failReason: reason, startMs: job.StartMs,
		degraded: job.degraded, hwUsed: job.hwUsed, playlistDur: job.playlistDuration,
		playerCount: job.sessionCount,
	}
}

func (m *streamManager) sessionJob(sessionID string, userID int64, workID, itemID, sig string) (*hlsSession, *streamJob, string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	session := m.sessions[sessionID]
	if session == nil || session.UserID != userID || session.WorkID != workID || session.ItemID != itemID {
		return nil, nil, "", false
	}
	job := m.jobs[session.JobKey]
	if job == nil || job.Sig != sig {
		return nil, nil, "", false
	}
	return session, job, job.Dir, true
}

// waitJob waits up to timeout for the first playable segment, returning the
// job state when ready, failed or still starting.
func (m *streamManager) waitJob(ctx context.Context, job *streamJob, timeout time.Duration) (string, string, float64) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-job.firstReady:
	case <-timer.C:
	case <-ctx.Done():
	}
	snap := m.jobState(job)
	return snap.state, snap.failReason, snap.playlistDur
}

func (m *streamManager) cancelSession(userID int64, sessionID, workID, itemID string) error {
	m.mu.Lock()
	session := m.sessions[sessionID]
	if session == nil || session.UserID != userID ||
		(workID != "" && (session.WorkID != workID || session.ItemID != itemID)) {
		m.mu.Unlock()
		return ErrNotFound
	}
	delete(m.sessions, sessionID)
	idx := strconv.FormatInt(session.UserID, 10) + "|" + session.JobKey
	if m.sessIdx[idx] == sessionID {
		delete(m.sessIdx, idx)
	}
	job := m.jobs[session.JobKey]
	var removeDir string
	if job != nil {
		job.sessionCount--
		if job.sessionCount < 0 {
			job.sessionCount = 0
		}
		if job.sessionCount == 0 {
			job.lastAccess = time.Now()
			switch job.state {
			case jobStateDone:
				if job.Cacheable {
					// Completed artifacts stay in the bounded LRU cache.
				} else {
					delete(m.jobs, job.Key)
					removeDir = job.Dir
				}
			case jobStateFailed, jobStateCanceled:
				// Failure state is retained briefly for fallback consistency.
			default:
				m.cancelJobLocked(job, "viewer canceled")
			}
		}
	}
	if job != nil && job.Cacheable {
		m.cache.Protect(job.CacheKey, -1)
	}
	m.mu.Unlock()
	if removeDir != "" {
		_ = os.RemoveAll(removeDir)
	}
	if job != nil && job.Cacheable {
		m.cache.Evict()
	}
	return nil
}

// Only the worker removes its directory, after it has stopped writing.
func (m *streamManager) cancelJobLocked(job *streamJob, reason string) {
	if job.state != jobStateStarting && job.state != jobStateReady {
		return
	}
	job.state = jobStateCanceled
	job.failReason = reason
	job.failedAt = time.Now()
	job.cancel()
}

// ---------------------------------------------------------------------------
// Job execution

func (m *streamManager) buildAttempts(job *streamJob) []jobAttempt {
	var attempts []jobAttempt
	switch job.Strategy {
	case PlaybackRemux:
		attempts = append(attempts,
			jobAttempt{strategy: PlaybackRemux, profile: "normal"},
			jobAttempt{strategy: PlaybackTranscode, profile: "normal"},
		)
	case PlaybackAudio:
		attempts = append(attempts,
			jobAttempt{strategy: PlaybackAudio, profile: "normal"},
			jobAttempt{strategy: PlaybackTranscode, profile: "normal"},
		)
	default:
		if backend := m.hw.Detect(m.ctx); backend != nil {
			copied := *backend
			// Probe/route decode and encode capabilities independently: try
			// hardware decode only for known-supported codecs, otherwise use
			// software decode + hardware encode directly. A failed hardware
			// decode attempt still retries software decode + hardware encode
			// before recording an encoder fallback.
			if copied.supportsDecode(job.VideoCodec) {
				attempts = append(attempts, jobAttempt{strategy: PlaybackTranscode, profile: "normal", hardware: &copied, hwDecode: true})
			}
			attempts = append(attempts, jobAttempt{strategy: PlaybackTranscode, profile: "normal", hardware: &copied, hwDecode: false})
		}
		attempts = append(attempts,
			jobAttempt{strategy: PlaybackTranscode, profile: "normal"},
			jobAttempt{strategy: PlaybackTranscode, profile: "degraded"},
		)
	}
	return attempts
}

func (m *streamManager) runJob(ctx context.Context, job *streamJob) {
	defer m.wg.Done()
	defer func() {
		if job.cancel != nil {
			job.cancel()
		}
	}()
	m.waiting.Add(1)
	select {
	case m.sem <- struct{}{}:
		m.waiting.Add(-1)
	case <-ctx.Done():
		m.waiting.Add(-1)
		m.finishCanceled(job)
		return
	}
	defer func() { <-m.sem }()

	attempts := m.buildAttempts(job)
	lastErr := ""
	var lastAttempt jobAttempt
	for index, attempt := range attempts {
		if ctx.Err() != nil {
			m.finishCanceled(job)
			return
		}
		lastAttempt = attempt
		m.mu.Lock()
		job.attempts = index + 1
		job.degraded = attempt.profile == "degraded"
		job.hwUsed = attempt.hardware != nil
		job.attempt = attempt
		if job.state == jobStateFailed {
			job.state = jobStateStarting
		}
		m.mu.Unlock()
		_ = clearDirContents(job.Dir)
		err := m.runAttempt(ctx, job, attempt)
		if ctx.Err() != nil {
			m.finishCanceled(job)
			return
		}
		if err == nil {
			m.finishSuccess(job)
			return
		}
		lastErr = err.Error()
		// A hardware-decode failure does not prove the encoder is broken: the
		// next attempt decodes in software and encodes on the same GPU. Only a
		// failed hardware-encode attempt disables the backend and records a
		// software fallback.
		if attempt.hardware != nil && !attempt.hwDecode {
			m.hw.recordFallback()
		}
		log.Printf("[v2-playback] job attempt failed item=%s strategy=%s profile=%s hw=%v hwDecode=%v attempt=%d: %v",
			job.ItemID, attempt.strategy, attempt.profile, attempt.hardware != nil, attempt.hwDecode, index+1, err)
	}
	_ = lastAttempt
	m.finishFailed(job, lastErr)
}

func (m *streamManager) runAttempt(ctx context.Context, job *streamJob, attempt jobAttempt) (result error) {
	running := &m.copying
	op := monitor.Copy
	if attempt.hardware != nil {
		running = &m.hardwareRunning
		op = monitor.Hardware
	} else if attempt.strategy == PlaybackTranscode {
		running = &m.softwareRunning
		op = monitor.Software
	}
	finish := monitor.Start(op)
	defer func() { finish(result == nil) }()
	playlistPath := filepath.Join(job.Dir, "index.m3u8")
	args := m.hlsArgs(job, attempt)
	cmd := exec.CommandContext(ctx, m.ffmpeg, args...)
	cmd.WaitDelay = 2 * time.Second
	cmd.Dir = job.Dir
	cmd.Stdout = io.Discard
	var stderr limitedStringWriter
	stderr.builder = &strings.Builder{}
	stderr.limit = 800
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start ffmpeg: %w", err)
	}
	startupTimeout := time.Duration(m.cfg.StartupTimeoutSeconds) * time.Second
	// A degraded retry gets a little more time because it is the last chance.
	if attempt.profile == "degraded" && attempt.hardware == nil {
		startupTimeout = startupTimeout * 3 / 2
	}
	deadline := time.Now().Add(startupTimeout)
	m.mu.Lock()
	job.cmd = cmd
	m.mu.Unlock()

	waitCh := make(chan error, 1)
	running.Add(1)
	go func() {
		err := cmd.Wait()
		running.Add(-1)
		waitCh <- err
	}()

	// Poll frequently only until the blocking prepare can return.
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	firstSegment := false
	for {
		select {
		case <-ctx.Done():
			killProcess(cmd)
			<-waitCh
			return ctx.Err()
		case waitErr := <-waitCh:
			segs, dur, complete, _ := parsePlaylist(playlistPath)
			m.updatePlaylist(job, segs, dur, complete)
			if segs > 0 && !firstSegment {
				m.markReady(job)
			}
			if waitErr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				message := strings.TrimSpace(stderr.builder.String())
				if len(message) > 300 {
					message = message[len(message)-300:]
				}
				return fmt.Errorf("ffmpeg failed: %v: %s", waitErr, message)
			}
			if segs == 0 || !complete {
				return errors.New("ffmpeg produced an incomplete HLS playlist")
			}
			if _, err := os.Stat(filepath.Join(job.Dir, "init.mp4")); err != nil {
				return errors.New("ffmpeg did not produce init.mp4")
			}
			return nil
		case <-ticker.C:
			segs, dur, complete, _ := parsePlaylist(playlistPath)
			if segs > 0 {
				m.updatePlaylist(job, segs, dur, complete)
				if !firstSegment {
					firstSegment = true
					ticker.Reset(60 * time.Millisecond)
					m.markReady(job)
				}
			}
			if !firstSegment && time.Now().After(deadline) {
				killProcess(cmd)
				select {
				case <-waitCh:
				case <-time.After(2 * time.Second):
				}
				return fmt.Errorf("first HLS segment not ready within %s", startupTimeout)
			}
		}
	}
}

func killProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}

func clearDirContents(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return os.MkdirAll(dir, 0o755)
		}
		return err
	}
	for _, entry := range entries {
		if entry.Name() == "meta.json" {
			continue
		}
		_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
	}
	return nil
}

func (m *streamManager) updatePlaylist(job *streamJob, segs int, dur float64, complete bool) {
	m.mu.Lock()
	if dur > job.playlistDuration {
		job.playlistDuration = dur
	}
	job.playlistComplete = complete
	m.mu.Unlock()
}

func (m *streamManager) markReady(job *streamJob) {
	m.mu.Lock()
	if job.state == jobStateStarting {
		job.state = jobStateReady
	}
	m.mu.Unlock()
	job.closeFirstReady()
}

func (m *streamManager) finishSuccess(job *streamJob) {
	m.mu.Lock()
	if job.state == jobStateCanceled {
		m.mu.Unlock()
		m.finishCanceled(job)
		return
	}
	job.finishedAt = time.Now()
	job.playlistComplete = true
	job.cmd = nil
	dur := job.playlistDuration
	remaining := job.RemainingMs
	cacheable := job.Cacheable
	cacheKey := job.CacheKey
	dir := job.Dir
	width, height := job.Width, job.Height
	m.mu.Unlock()
	job.closeFirstReady()
	if cacheable {
		if dur <= 0 {
			dur = float64(remaining) / 1000
		}
		size := dirSize(dir)
		if _, err := m.cache.Complete(cacheKey, size, remaining, width, height); err != nil {
			log.Printf("[v2-playback] cache register failed item=%s: %v", job.ItemID, err)
		}
	}
	m.mu.Lock()
	job.state = jobStateDone
	remove := !cacheable && job.sessionCount == 0 && m.jobs[job.Key] == job
	if remove {
		delete(m.jobs, job.Key)
	}
	m.mu.Unlock()
	if remove {
		_ = os.RemoveAll(dir)
	}
	job.closeDone()
}

func (m *streamManager) finishFailed(job *streamJob, message string) {
	m.mu.Lock()
	if job.state == jobStateCanceled {
		m.mu.Unlock()
		m.finishCanceled(job)
		return
	}
	job.state = jobStateFailed
	job.failReason = "转码失败，请重试"
	job.failedAt = time.Now()
	job.cmd = nil
	if job.Cacheable && m.jobs[job.Key] == job {
		m.cache.Discard(job.CacheKey)
	}
	m.mu.Unlock()
	if !job.Cacheable {
		_ = os.RemoveAll(job.Dir)
	}
	job.closeFirstReady()
	job.closeDone()
	log.Printf("[v2-playback] job failed item=%s strategy=%s: %s", job.ItemID, job.Strategy, truncateLog(message, 300))
}

func (m *streamManager) finishCanceled(job *streamJob) {
	m.mu.Lock()
	job.state = jobStateCanceled
	job.failedAt = time.Now()
	job.cmd = nil
	if m.jobs[job.Key] == job {
		if job.Cacheable {
			m.cache.Discard(job.CacheKey)
		}
		delete(m.jobs, job.Key)
	}
	m.mu.Unlock()
	if !job.Cacheable {
		_ = os.RemoveAll(job.Dir)
	}
	job.closeFirstReady()
	job.closeDone()
}

func truncateLog(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) > limit {
		value = value[len(value)-limit:]
	}
	return value
}

func parsePlaylist(path string) (segments int, duration float64, complete bool, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, false, err
	}
	if !bytes.HasPrefix(raw, []byte("#EXTM3U")) {
		return 0, 0, false, errors.New("playlist is not complete")
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#EXTINF:") {
			value := strings.TrimSuffix(strings.TrimPrefix(line, "#EXTINF:"), ",")
			value = strings.TrimSuffix(value, ",")
			if parsed, parseErr := strconv.ParseFloat(strings.TrimSpace(value), 64); parseErr == nil && parsed > 0 {
				duration += parsed
			}
			continue
		}
		if line == "#EXT-X-ENDLIST" {
			complete = true
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasSuffix(line, ".m4s") {
			segments++
		}
	}
	return segments, duration, complete, nil
}

func (m *streamManager) hlsArgs(job *streamJob, attempt jobAttempt) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y"}
	if attempt.hardware != nil {
		args = append(args, attempt.hardware.inputOptions(attempt.hwDecode)...)
	}
	if job.StartMs > 0 {
		args = append(args, "-ss", strconv.FormatFloat(float64(job.StartMs)/1000, 'f', 3, 64))
	}
	args = append(args, "-i", job.SourcePath)
	args = append(args, "-map", "0:v:0", "-map", "0:a:0?", "-sn", "-dn")

	seg := job.SegSeconds
	keyframeExpr := "expr:gte(t,n_forced*" + strconv.Itoa(seg) + ")"
	switch {
	case attempt.hardware != nil:
		encoder, filter := attempt.hardware.videoArgs(attempt.profile, attempt.hwDecode)
		args = append(args, encoder...)
		if filter != "" {
			args = append(args, "-vf", filter)
		}
		args = append(args, "-force_key_frames", keyframeExpr)
		args = append(args, "-c:a", "aac", "-profile:a", "aac_low", "-b:a", "128k", "-ac", "2")
	case attempt.strategy == PlaybackRemux:
		args = append(args, "-c:v", "copy", "-c:a", "copy")
		if strings.EqualFold(job.VideoCodec, "hevc") {
			args = append(args, "-tag:v", "hvc1")
		}
	case attempt.strategy == PlaybackAudio:
		args = append(args, "-c:v", "copy", "-c:a", "aac", "-profile:a", "aac_low", "-b:a", "128k", "-ac", "2")
		if strings.EqualFold(job.VideoCodec, "hevc") {
			args = append(args, "-tag:v", "hvc1")
		}
	default:
		preset, crf := "veryfast", "24"
		maxW, maxH := 1280, 720
		if attempt.profile == "degraded" {
			preset, crf = "ultrafast", "28"
			maxW, maxH = 854, 480
		}
		filter := fmt.Sprintf("scale=w='if(gte(iw,ih),min(%d,iw),-2)':h='if(gte(iw,ih),-2,min(%d,ih))'", maxW, maxH)
		args = append(args,
			"-c:v", "libx264", "-preset", preset, "-crf", crf, "-pix_fmt", "yuv420p",
			"-vf", filter, "-force_key_frames", keyframeExpr,
			"-c:a", "aac", "-profile:a", "aac_low", "-b:a", "128k", "-ac", "2",
		)
	}
	args = append(args,
		"-hls_time", strconv.Itoa(seg),
		"-hls_list_size", "0",
		"-hls_playlist_type", "event",
		"-hls_segment_type", "fmp4",
		"-hls_fmp4_init_filename", "init.mp4",
		"-hls_segment_filename", "seg-%06d.m4s",
		"-start_number", "0",
		"-hls_flags", "independent_segments+temp_file",
		"-max_muxing_queue_size", "2048",
		"index.m3u8",
	)
	return args
}

// serveResource validates one HLS playlist/init/segment request against the
// caller's session, current work/item visibility and current source signature.
func (m *streamManager) serveResource(w http.ResponseWriter, r *http.Request, userID int64, workID, itemID, sig, sessionID, resource string) error {
	if !hlsResourcePattern.MatchString(resource) {
		return ErrNotFound
	}
	session, job, dir, ok := m.sessionJob(sessionID, userID, workID, itemID, sig)
	if !ok {
		return ErrNotFound
	}
	m.mu.Lock()
	session.inFlight++
	session.LastAccess = time.Now()
	session.served = true
	job.lastAccess = time.Now()
	state := job.state
	firstReady := job.firstReady
	done := job.done
	jobDone := job.state == jobStateDone
	cacheable := job.Cacheable
	cacheKey := job.CacheKey
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		session.inFlight--
		session.LastAccess = time.Now()
		m.mu.Unlock()
	}()
	if cacheable {
		m.cache.touch(cacheKey)
	}

	if resource == "index.m3u8" && state != jobStateReady && state != jobStateDone {
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-firstReady:
		case <-done:
		case <-timer.C:
		case <-r.Context().Done():
			timer.Stop()
			return r.Context().Err()
		}
		timer.Stop()
		m.mu.Lock()
		state = job.state
		m.mu.Unlock()
		if state == jobStateFailed || state == jobStateCanceled {
			return ErrVideoUnavailable
		}
		if state == jobStateStarting {
			return ErrVideoProcessing
		}
	}
	if state == jobStateFailed || state == jobStateCanceled {
		return ErrVideoUnavailable
	}

	if resource == "index.m3u8" {
		if r.Method == http.MethodHead && r.URL.Query().Has("seekMs") {
			offset, err := strconv.ParseInt(r.URL.Query().Get("seekMs"), 10, 64)
			if err == nil && offset >= 0 && playablePlaylist(dir, offset, state == jobStateReady) {
				w.Header().Set("X-HLS-Seekable", "1")
			}
			w.Header().Set("Cache-Control", "private, no-store")
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
		raw, err := os.ReadFile(filepath.Join(dir, "index.m3u8"))
		if err != nil {
			if state == jobStateStarting || state == jobStateReady {
				return ErrVideoProcessing
			}
			return ErrVideoUnavailable
		}
		if !bytes.HasPrefix(raw, []byte("#EXTM3U")) {
			return ErrVideoProcessing
		}
		info, statErr := os.Stat(filepath.Join(dir, "index.m3u8"))
		modTime := time.Now()
		if statErr == nil {
			modTime = info.ModTime()
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, "index.m3u8", modTime, bytes.NewReader(raw))
		return nil
	}

	// Container safety: resource is one of two regex-constrained names and dir
	// is server-owned; never join unchecked input.
	var target string
	switch resource {
	case "init.mp4":
		target = filepath.Join(dir, "init.mp4")
	default:
		target = filepath.Join(dir, resource)
	}
	file, err := os.Open(target)
	if err != nil {
		if state == jobStateDone || jobDone {
			return ErrVideoUnavailable
		}
		return ErrNotFound
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return ErrVideoUnavailable
	}
	if resource == "init.mp4" {
		w.Header().Set("Content-Type", "video/mp4")
	} else {
		w.Header().Set("Content-Type", "video/iso.segment")
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Accept-Ranges", "bytes")
	http.ServeContent(w, r, resource, info.ModTime(), file)
	_ = state
	return nil
}

func clampStartMs(startMs, durationMs int64) int64 {
	if startMs < 500 {
		return 0
	}
	if durationMs > 0 {
		maxStart := durationMs - 500
		if maxStart < 0 {
			maxStart = 0
		}
		if startMs > maxStart {
			startMs = maxStart
		}
	}
	if startMs < 500 {
		return 0
	}
	return startMs
}

func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err == nil {
		return hex.EncodeToString(buf)
	}
	return strconv.FormatInt(time.Now().UnixNano(), 16)
}

// StreamStats exposes runtime counters for tests and offline reports.
type StreamStats struct {
	Jobs          int            `json:"jobs"`
	Sessions      int            `json:"sessions"`
	ActiveJobs    int            `json:"activeJobs"`
	CacheEntries  int            `json:"cacheEntries"`
	CacheBytes    int64          `json:"cacheBytes"`
	Hardware      HardwareStatus `json:"hardware"`
	RunningFFmpeg int            `json:"runningFfmpeg"`
}

func (m *streamManager) stats() StreamStats {
	if m == nil {
		return StreamStats{}
	}
	m.mu.Lock()
	stats := StreamStats{Jobs: len(m.jobs), Sessions: len(m.sessions)}
	for _, job := range m.jobs {
		if job.state == jobStateStarting || job.state == jobStateReady {
			stats.ActiveJobs++
		}
		if job.cmd != nil && job.cmd.Process != nil {
			stats.RunningFFmpeg++
		}
	}
	m.mu.Unlock()
	stats.CacheEntries, stats.CacheBytes = m.cache.Stats()
	stats.Hardware = m.hw.Status()
	return stats
}
