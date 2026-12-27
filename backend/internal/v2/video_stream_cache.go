package v2

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// StreamOptions controls adaptive HLS playback, hover clips, cache limits and
// optional idle prewarming. The zero value is conservative: hardware encoding
// and idle prewarming are off, concurrency is one, and caches are bounded.
type StreamOptions struct {
	HardwareAcceleration       bool
	MaxConcurrentTranscodes    int
	CacheMaxBytes              int64
	CacheMaxEntries            int
	SegmentSeconds             int
	StartupTimeoutSeconds      int
	SessionIdleSeconds         int
	CacheDir                   string
	HoverWidth                 int
	HoverSeconds               int
	IdlePrewarm                bool
	IdlePrewarmMaxItems        int
	IdlePrewarmIntervalSeconds int
}

// VideoServiceOptions is the optional configuration accepted by
// NewVideoService. It is a struct so future phases can add fields without
// changing the constructor signature used by existing tests.
type VideoServiceOptions struct {
	Stream StreamOptions
}

func (o StreamOptions) withDefaults(assetDir string) StreamOptions {
	if o.MaxConcurrentTranscodes <= 0 {
		o.MaxConcurrentTranscodes = 1
	}
	if o.MaxConcurrentTranscodes > 8 {
		o.MaxConcurrentTranscodes = 8
	}
	if o.CacheMaxBytes <= 0 {
		o.CacheMaxBytes = 2 << 30
	}
	if o.CacheMaxEntries <= 0 {
		o.CacheMaxEntries = 2000
	}
	if o.SegmentSeconds <= 0 {
		o.SegmentSeconds = 4
	}
	if o.SegmentSeconds < 1 {
		o.SegmentSeconds = 1
	}
	if o.SegmentSeconds > 10 {
		o.SegmentSeconds = 10
	}
	if o.StartupTimeoutSeconds <= 0 {
		o.StartupTimeoutSeconds = 8
	}
	if o.SessionIdleSeconds <= 0 {
		o.SessionIdleSeconds = 60
	}
	if strings.TrimSpace(o.CacheDir) == "" {
		o.CacheDir = filepath.Join(assetDir, "stream-cache")
	}
	if o.HoverWidth <= 0 {
		o.HoverWidth = 480
	}
	if o.HoverWidth < 160 {
		o.HoverWidth = 160
	}
	if o.HoverWidth > 960 {
		o.HoverWidth = 960
	}
	if o.HoverSeconds <= 0 {
		o.HoverSeconds = 8
	}
	if o.HoverSeconds > 30 {
		o.HoverSeconds = 30
	}
	if o.IdlePrewarmMaxItems < 0 {
		o.IdlePrewarmMaxItems = 0
	}
	if o.IdlePrewarmIntervalSeconds <= 0 {
		o.IdlePrewarmIntervalSeconds = 60
	}
	if o.IdlePrewarmIntervalSeconds < 1 {
		o.IdlePrewarmIntervalSeconds = 1
	}
	return o
}

// sourceSignature uniquely identifies the current contents of a resolved
// source: relative path, size, modification time and inode. Any source change
// yields a new signature, automatically invalidating probe results, cache
// entries and active HLS sessions created for an older file.
func sourceSignature(v *resolvedVideo) string {
	if v == nil {
		return ""
	}
	parts := []string{
		v.relPath,
		strconv.FormatInt(v.source.SizeBytes, 10),
		strconv.FormatInt(v.source.MtimeNS, 10),
		strconv.FormatInt(v.source.Inode, 10),
	}
	if info, err := os.Stat(v.absPath); err == nil {
		parts = append(parts, strconv.FormatInt(info.Size(), 10), strconv.FormatInt(info.ModTime().UnixNano(), 10))
	}
	return hashParts(parts...)
}

func hashParts(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}

func shortKey(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:12])
}

// probeCache stores ffprobe results per source signature in memory and on
// disk. Concurrent requests for the same source share one probe (single
// flight) and a cached probe is returned without spawning a process.
type probeCache struct {
	dir         string
	ffprobePath string

	mu          sync.Mutex
	entries     map[string]*probeEntry
	running     int
	background  bool
	cardWaiting bool
	available   chan struct{}
}

type probeEntry struct {
	// A foreground timeout leaves the probe running for the next status poll.
	cancel   context.CancelFunc
	waiters  int
	canceled bool
	done     chan struct{}
	info     mediaProbeInfo
	err      error
	failedAt time.Time
	started  time.Time
}

type probeDiskRecord struct {
	Signature string         `json:"signature"`
	ItemID    string         `json:"itemId,omitempty"`
	Info      mediaProbeInfo `json:"info"`
	ProbedAt  int64          `json:"probedAt"`
}

func newProbeCache(dir, ffprobePath string) *probeCache {
	c := &probeCache{
		dir:         dir,
		ffprobePath: ffprobePath,
		entries:     make(map[string]*probeEntry),
		available:   make(chan struct{}),
	}
	_ = os.MkdirAll(c.dir, 0o755)
	return c
}

func (c *probeCache) diskPath(sig string) string {
	return filepath.Join(c.dir, sig+".json")
}

func (c *probeCache) loadDisk(sig string) (mediaProbeInfo, bool) {
	raw, err := os.ReadFile(c.diskPath(sig))
	if err != nil {
		return mediaProbeInfo{}, false
	}
	var record probeDiskRecord
	if json.Unmarshal(raw, &record) != nil || record.Signature != sig || !record.Info.HasVideo {
		return mediaProbeInfo{}, false
	}
	if record.Info.DurationMs <= 0 {
		// Older/stub probe records without duration are still usable for codec
		// classification; keep them so a compatible stub stays cheap.
	}
	return record.Info, true
}

func (c *probeCache) saveDisk(sig, itemID string, info mediaProbeInfo) {
	if sig == "" {
		return
	}
	record := probeDiskRecord{
		Signature: sig,
		ItemID:    itemID,
		Info:      info,
		ProbedAt:  time.Now().Unix(),
	}
	data, err := json.Marshal(record)
	if err != nil {
		return
	}
	tmp := c.diskPath(sig) + ".tmp-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	if err := os.Rename(tmp, c.diskPath(sig)); err != nil {
		_ = os.Remove(tmp)
	}
}

type probeDemand int

const (
	probePlayback probeDemand = iota
	probePrefetch
	probeCard
)

// Caller holds c.mu. Wake viewers waiting for a slot reserved by a card.
func (c *probeCache) releaseCardReservation() {
	c.cardWaiting = false
	close(c.available)
	c.available = make(chan struct{})
}

// Get shares probes by signature. A pending result can also mean that no
// slot was available before the deadline or speculative work was skipped.
func (c *probeCache) Get(ctx context.Context, sig, itemID, absPath string, wait time.Duration, demand probeDemand) (mediaProbeInfo, bool, error) {
	if c == nil || sig == "" {
		return mediaProbeInfo{}, false, errors.New("probe cache is not configured")
	}
	if info, ok := c.lookupReady(sig); ok {
		return info, true, nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		c.mu.Lock()
		if demand == probeCard && c.cardWaiting {
			c.releaseCardReservation()
		}
		if err := ctx.Err(); err != nil {
			c.mu.Unlock()
			return mediaProbeInfo{}, false, err
		}
		entry := c.entries[sig]
		now := time.Now()
		if entry != nil {
			select {
			case <-entry.done:
				if entry.err == nil {
					c.mu.Unlock()
					return entry.info, true, nil
				}
				if now.Sub(entry.failedAt) < 3*time.Second {
					err := entry.err
					c.mu.Unlock()
					return entry.info, true, err
				}
				entry = nil
			default:
			}
		}
		if entry == nil {
			// A speculative miss may use one idle slot. Keep the other for playback.
			if demand == probePrefetch && (c.running > 0 || c.cardWaiting) {
				c.mu.Unlock()
				return mediaProbeInfo{}, false, nil
			}
			// The card service admits one caller at a time. Reserve one
			// slot for playback and let a waiting card take the other.
			if c.running >= 2 || (demand == probeCard && c.background) ||
				(demand == probePlayback && c.running == 1 && !c.background && c.cardWaiting) {
				available := c.available
				if demand == probeCard {
					c.cardWaiting = true
				}
				c.mu.Unlock()
				select {
				case <-available:
					continue
				case <-timer.C:
				case <-ctx.Done():
				}
				if demand == probeCard {
					c.mu.Lock()
					c.releaseCardReservation()
					c.mu.Unlock()
				}
				return mediaProbeInfo{}, false, ctx.Err()
			}
			c.running++
			if demand != probePlayback {
				c.background = true
			}
			entry = &probeEntry{done: make(chan struct{}), started: now}
			c.remember(sig, entry)
			probeCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			entry.cancel = cancel
			go func() {
				defer cancel()
				c.run(probeCtx, sig, itemID, absPath, entry, demand)
			}()
		}
		entry.waiters++
		c.mu.Unlock()
		select {
		case <-entry.done:
			if entry.canceled {
				continue
			}
			return entry.info, true, entry.err
		case <-timer.C:
		case <-ctx.Done():
		}
		c.mu.Lock()
		entry.waiters--
		pendingPoll := demand == probePlayback && ctx.Err() == nil
		if !pendingPoll && entry.waiters == 0 && entry.cancel != nil {
			entry.canceled = true
			entry.cancel()
		}
		c.mu.Unlock()
		return mediaProbeInfo{}, false, ctx.Err()
	}
}

// Card browsing can touch the whole library. Keep a bounded set in memory
// and reload evicted successes from disk. Caller holds c.mu.
func (c *probeCache) remember(sig string, entry *probeEntry) {
	if len(c.entries) >= 256 {
		for key, old := range c.entries {
			select {
			case <-old.done:
				delete(c.entries, key)
			default:
				continue
			}
			break
		}
	}
	c.entries[sig] = entry
}

func (c *probeCache) lookupReady(sig string) (mediaProbeInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry := c.entries[sig]; entry != nil {
		select {
		case <-entry.done:
			if entry.err == nil {
				return entry.info, true
			}
		default:
		}
	}
	if info, ok := c.loadDisk(sig); ok {
		entry := &probeEntry{done: make(chan struct{}), info: info, started: time.Now()}
		close(entry.done)
		c.remember(sig, entry)
		return info, true
	}
	return mediaProbeInfo{}, false
}

func (c *probeCache) run(ctx context.Context, sig, itemID, absPath string, entry *probeEntry, demand probeDemand) {
	info, err := runFFprobe(ctx, c.ffprobePath, absPath)
	if err == nil {
		info.ProbedAt = float64(time.Now().UnixNano()) / float64(time.Second)
		c.saveDisk(sig, itemID, info)
	}
	c.mu.Lock()
	entry.cancel = nil
	if entry.canceled && c.entries[sig] == entry {
		delete(c.entries, sig)
	}
	entry.info, entry.err = info, err
	if err != nil {
		entry.failedAt = time.Now()
	}
	close(entry.done)
	c.running--
	if demand != probePlayback {
		c.background = false
	}
	close(c.available)
	c.available = make(chan struct{})
	c.mu.Unlock()
}

// Peek returns an already completed probe without starting work.
func (c *probeCache) Peek(sig string) (mediaProbeInfo, bool) {
	if c == nil || sig == "" {
		return mediaProbeInfo{}, false
	}
	return c.lookupReady(sig)
}

// artifactCache is the bounded LRU for finished HLS directories and hover
// clips. Entries currently watched by a session or still being generated have
// a positive protect count and are never evicted. Entries belonging to an old
// source signature of the same item are purged lazily once inactive.
type artifactCache struct {
	root       string
	maxBytes   int64
	maxEntries int

	mu      sync.Mutex
	entries map[string]*cacheEntry
	bytes   int64
}

type cacheEntry struct {
	Key        string `json:"key"`
	Kind       string `json:"kind"` // hls | hover
	ItemID     string `json:"itemId,omitempty"`
	Signature  string `json:"signature,omitempty"`
	Strategy   string `json:"strategy,omitempty"`
	Path       string `json:"path"`
	SizeBytes  int64  `json:"sizeBytes"`
	DurationMs int64  `json:"durationMs,omitempty"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	Complete   bool   `json:"complete"`
	LastAccess int64  `json:"lastAccess"`
	CreatedAt  int64  `json:"createdAt,omitempty"`

	protected int
	building  bool
}

const (
	cacheKindHLS   = "hls"
	cacheKindHover = "hover"
)

func newArtifactCache(root string, maxBytes int64, maxEntries int) (*artifactCache, error) {
	if root == "" {
		return nil, errors.New("stream cache directory is required")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("create stream cache: %w", err)
	}
	c := &artifactCache{
		root:       root,
		maxBytes:   maxBytes,
		maxEntries: maxEntries,
		entries:    make(map[string]*cacheEntry),
	}
	c.load()
	return c, nil
}

func (c *artifactCache) kindDir(kind string) string {
	return filepath.Join(c.root, kind)
}

func (c *artifactCache) load() {
	for _, kind := range []string{cacheKindHLS, cacheKindHover} {
		dir := c.kindDir(kind)
		items, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, item := range items {
			if !item.IsDir() {
				continue
			}
			entryDir := filepath.Join(dir, item.Name())
			raw, err := os.ReadFile(filepath.Join(entryDir, "meta.json"))
			if err != nil {
				_ = os.RemoveAll(entryDir)
				continue
			}
			var entry cacheEntry
			if json.Unmarshal(raw, &entry) != nil || entry.Key != item.Name() || entry.Kind != kind || !entry.Complete {
				_ = os.RemoveAll(entryDir)
				continue
			}
			if err := validateCacheEntry(kind, entryDir, &entry); err != nil {
				_ = os.RemoveAll(entryDir)
				continue
			}
			entry.Path = entryDir
			entry.protected = 0
			entry.building = false
			c.entries[entry.Key] = &entry
			c.bytes += entry.SizeBytes
		}
	}
	c.evictLocked("")
}

func validateCacheEntry(kind, entryDir string, entry *cacheEntry) error {
	if kind == cacheKindHLS {
		playlist := filepath.Join(entryDir, "index.m3u8")
		raw, err := os.ReadFile(playlist)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(string(raw), "#EXTM3U") || !strings.Contains(string(raw), "#EXT-X-ENDLIST") {
			return errors.New("incomplete playlist")
		}
		if _, err := os.Stat(filepath.Join(entryDir, "init.mp4")); err != nil {
			return err
		}
	} else if kind == cacheKindHover {
		info, err := os.Stat(filepath.Join(entryDir, "clip.mp4"))
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
			return errors.New("invalid hover clip")
		}
	} else {
		return errors.New("unknown cache kind")
	}
	size := dirSize(entryDir)
	if size <= 0 {
		return errors.New("empty cache entry")
	}
	entry.SizeBytes = size
	return nil
}

func dirSize(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, statErr := d.Info(); statErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// Lookup returns a complete cached entry and refreshes its LRU timestamp.
func (c *artifactCache) Lookup(key, kind string) (*cacheEntry, bool) {
	return c.lookup(key, kind, false)
}

func (c *artifactCache) lookup(key, kind string, protect bool) (*cacheEntry, bool) {
	if c == nil || key == "" {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[key]
	if entry == nil || entry.Kind != kind || !entry.Complete {
		return nil, false
	}
	// Pinned HLS callers validate the directory and its resources outside
	// both locks. Keep protection intact even if the directory disappears.
	if !protect || kind != cacheKindHLS {
		if _, err := os.Stat(entry.Path); err != nil {
			c.removeLocked(entry)
			return nil, false
		}
	}
	if protect {
		entry.protected++
	}
	entry.LastAccess = time.Now().UnixNano()
	return entry, true
}

// LookupInactive returns a complete cached entry even when protected; used by
// serving code that touches an entry before adding its own protection.
func (c *artifactCache) touch(key string) {
	if c == nil || key == "" {
		return
	}
	c.mu.Lock()
	if entry := c.entries[key]; entry != nil {
		entry.LastAccess = time.Now().UnixNano()
	}
	c.mu.Unlock()
}

// RegisterBuilding creates a protected cache entry directory for an artifact
// that is still being generated (HLS directory or hover clip).
func (c *artifactCache) RegisterBuilding(key, kind, itemID, sig, strategy string, width int) *cacheEntry {
	if c == nil {
		return nil
	}
	dir := filepath.Join(c.kindDir(kind), key)
	_ = os.RemoveAll(dir)
	_ = os.MkdirAll(dir, 0o755)
	c.mu.Lock()
	if old := c.entries[key]; old != nil {
		c.bytes -= old.SizeBytes
		if c.bytes < 0 {
			c.bytes = 0
		}
	}
	entry := &cacheEntry{
		Key: key, Kind: kind, ItemID: itemID, Signature: sig, Strategy: strategy,
		Path: dir, Width: width, building: true,
		CreatedAt: time.Now().Unix(), LastAccess: time.Now().UnixNano(),
	}
	c.entries[key] = entry
	c.mu.Unlock()
	return entry
}

// Discard removes an entry even when protected (used when a job fails).
func (c *artifactCache) Discard(key string) {
	if c == nil || key == "" {
		return
	}
	c.mu.Lock()
	if entry := c.entries[key]; entry != nil {
		c.removeLocked(entry)
	}
	c.mu.Unlock()
}

// Complete marks an entry complete, writes meta.json and enforces limits.
func (c *artifactCache) Complete(key string, sizeBytes, durationMs int64, width, height int) (*cacheEntry, error) {
	if c == nil {
		return nil, errors.New("cache is not configured")
	}
	c.mu.Lock()
	entry := c.entries[key]
	if entry == nil {
		c.mu.Unlock()
		return nil, errors.New("cache entry missing")
	}
	if entry.building {
		entry.building = false
	}
	if entry.SizeBytes == 0 {
		entry.SizeBytes = sizeBytes
		c.bytes += sizeBytes
	} else if sizeBytes > 0 && entry.SizeBytes != sizeBytes {
		c.bytes += sizeBytes - entry.SizeBytes
		entry.SizeBytes = sizeBytes
	}
	entry.DurationMs = durationMs
	if width > 0 {
		entry.Width = width
	}
	if height > 0 {
		entry.Height = height
	}
	entry.Complete = true
	entry.LastAccess = time.Now().UnixNano()
	meta, err := json.Marshal(entry)
	if err == nil {
		tmp := filepath.Join(entry.Path, "meta.json.tmp")
		if writeErr := os.WriteFile(tmp, meta, 0o644); writeErr == nil {
			_ = os.Rename(tmp, filepath.Join(entry.Path, "meta.json"))
		}
	}
	c.evictLocked(key)
	c.mu.Unlock()
	return entry, err
}

// Protect changes the active-user count of an existing entry. Entries not in
// the cache (for example ephemeral start>0 jobs) are ignored.
func (c *artifactCache) Protect(key string, delta int) {
	if c == nil || key == "" {
		return
	}
	c.mu.Lock()
	if entry := c.entries[key]; entry != nil {
		entry.protected += delta
		if entry.protected < 0 {
			entry.protected = 0
		}
	}
	c.mu.Unlock()
}

func (c *artifactCache) ProtectedCount(key string) int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry := c.entries[key]; entry != nil {
		return entry.protected
	}
	return 0
}

func (c *artifactCache) SetBuilding(key string, building bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if entry := c.entries[key]; entry != nil {
		entry.building = building
	}
	c.mu.Unlock()
}

// InvalidateItemExcept removes inactive cache entries of one item whose source
// signature no longer matches. Active entries (watching or building) stay until
// they are released, then are removed by InvalidateItemExcept on the next pass.
func (c *artifactCache) InvalidateItemExcept(itemID, sig string) int {
	if c == nil || itemID == "" {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	removed := 0
	for _, entry := range c.entries {
		if entry.ItemID != itemID || entry.Signature == sig {
			continue
		}
		if entry.protected > 0 || entry.building {
			continue
		}
		c.removeLocked(entry)
		removed++
	}
	return removed
}

func (c *artifactCache) evictLocked(keepKey string) {
	if c.maxBytes <= 0 && c.maxEntries <= 0 {
		return
	}
	for {
		if (c.maxBytes <= 0 || c.bytes <= c.maxBytes) && (c.maxEntries <= 0 || len(c.entries) <= c.maxEntries) {
			return
		}
		var victim *cacheEntry
		for _, entry := range c.entries {
			if entry.Key == keepKey || !entry.Complete || entry.protected > 0 || entry.building {
				continue
			}
			if victim == nil || entry.LastAccess < victim.LastAccess {
				victim = entry
			}
		}
		if victim == nil {
			return
		}
		c.removeLocked(victim)
	}
}

func (c *artifactCache) removeLocked(entry *cacheEntry) {
	if entry == nil {
		return
	}
	delete(c.entries, entry.Key)
	if entry.SizeBytes > 0 {
		c.bytes -= entry.SizeBytes
		if c.bytes < 0 {
			c.bytes = 0
		}
	}
	_ = os.RemoveAll(entry.Path)
}

func (c *artifactCache) Remove(key string) {
	if c == nil || key == "" {
		return
	}
	c.mu.Lock()
	if entry := c.entries[key]; entry != nil && entry.protected <= 0 && !entry.building {
		c.removeLocked(entry)
	}
	c.mu.Unlock()
}

func (c *artifactCache) Evict() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.evictLocked("")
	c.mu.Unlock()
}

func (c *artifactCache) Stats() (entries int, bytes int64) {
	if c == nil {
		return 0, 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries), c.bytes
}

// Snapshot returns a stable copy of cache entries for tests and reports.
func (c *artifactCache) Snapshot() []cacheEntry {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]cacheEntry, 0, len(c.entries))
	for _, entry := range c.entries {
		out = append(out, *entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastAccess < out[j].LastAccess })
	return out
}

func (c *artifactCache) Entry(key string) (cacheEntry, bool) {
	if c == nil {
		return cacheEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[key]
	if entry == nil {
		return cacheEntry{}, false
	}
	return *entry, true
}

// ---------------------------------------------------------------------------
// Hardware encoder detection. Only enabled through explicit configuration;
// a detected backend is tried first for transcode jobs and every job failure
// retries with software x264 once, so a broken driver can never block playback.

type HardwareBackend struct {
	Kind     string `json:"kind"`
	Device   string `json:"device,omitempty"`
	Name     string `json:"name,omitempty"`
	LowPower bool   `json:"lowPower,omitempty"`
}

type HardwareStatus struct {
	Enabled       bool   `json:"enabled"`
	Checked       bool   `json:"checked"`
	Available     bool   `json:"available"`
	Backend       string `json:"backend,omitempty"`
	Reason        string `json:"reason,omitempty"`
	FallbackCount uint64 `json:"fallbackCount"`
}

type hardwareDetector struct {
	ffmpegPath  string
	ffprobePath string
	enabled     bool
	candidates  []HardwareBackend

	mu            sync.Mutex
	checked       bool
	backend       *HardwareBackend
	reason        string
	fallbackCount uint64
}

func newHardwareDetector(ffmpegPath, ffprobePath string, enabled bool, forced *HardwareBackend) *hardwareDetector {
	d := &hardwareDetector{ffmpegPath: ffmpegPath, ffprobePath: ffprobePath, enabled: enabled}
	if forced != nil {
		d.candidates = []HardwareBackend{*forced}
	} else {
		d.candidates = defaultHardwareCandidates()
	}
	if !enabled {
		d.checked = true
		d.reason = "disabled by configuration"
	}
	return d
}

func defaultHardwareCandidates() []HardwareBackend {
	switch {
	case fileExists("/dev/mpp_service") || fileExists("/dev/mpp-service"):
		return []HardwareBackend{{Kind: "rkmpp", Device: "/dev/mpp_service"}}
	case hasGlob("/dev/dri/renderD*"):
		devices, _ := filepath.Glob("/dev/dri/renderD*")
		out := make([]HardwareBackend, 0, len(devices))
		for _, device := range devices {
			out = append(out, HardwareBackend{Kind: "vaapi", Device: device})
			out = append(out, HardwareBackend{Kind: "vaapi", Device: device, LowPower: true})
		}
		return out
	case fileExists("/dev/nvidia0"):
		return []HardwareBackend{{Kind: "nvenc", Device: "0"}}
	default:
		return nil
	}
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func hasGlob(pattern string) bool {
	matches, _ := filepath.Glob(pattern)
	return len(matches) > 0
}

// initOptions initializes the hardware device and filter device without
// requesting hardware decoding. Software-decoded frames can then be uploaded
// explicitly by the filter chain (e.g. VAAPI hwupload).
func (b HardwareBackend) initOptions() []string {
	switch b.Kind {
	case "vaapi":
		return []string{"-init_hw_device", "vaapi=gpu:" + b.Device, "-filter_hw_device", "gpu"}
	case "nvenc":
		return []string{"-init_hw_device", "cuda=gpu:" + b.Device, "-filter_hw_device", "gpu"}
	}
	return nil
}

// inputOptions returns decoder/device options. hwDecode=true requests hardware
// decoding; hwDecode=false keeps software decoding and only initializes the
// hardware device for encoding. Decode and encode capabilities are independent:
// codecs such as MPEG-4 Part 2 can be software decoded and still encoded by the
// GPU.
func (b HardwareBackend) inputOptions(hwDecode bool) []string {
	if !hwDecode {
		return b.initOptions()
	}
	switch b.Kind {
	case "vaapi":
		return append(b.initOptions(), "-hwaccel", "vaapi", "-hwaccel_device", "gpu", "-hwaccel_output_format", "vaapi")
	case "nvenc":
		return append(b.initOptions(), "-hwaccel", "cuda", "-hwaccel_device", "gpu", "-hwaccel_output_format", "cuda")
	case "rkmpp":
		return []string{"-hwaccel", "rkmpp", "-hwaccel_output_format", "drm_prime"}
	}
	return nil
}

// supportsDecode reports whether this backend can hardware decode the source
// codec. It only decides whether to try hardware decode first; a failed
// hardware-decode attempt is retried with software decode + hardware encode.
func (b HardwareBackend) supportsDecode(codec string) bool {
	codec = strings.ToLower(strings.TrimSpace(codec))
	if codec == "" {
		return false
	}
	switch b.Kind {
	case "vaapi":
		switch codec {
		case "h264", "hevc", "vp8", "vp9", "av1", "mpeg2video", "vc1", "wmv3", "mjpeg":
			return true
		}
	case "nvenc":
		switch codec {
		case "h264", "hevc", "vp8", "vp9", "av1", "mpeg2video", "vc1", "mpeg4", "mjpeg":
			return true
		}
	case "rkmpp":
		switch codec {
		case "h264", "hevc", "vp8", "vp9", "av1", "mpeg2video":
			return true
		}
	}
	return false
}

// videoArgs returns the encoder options and the scale filter for an HLS job.
// hwDecode selects the filter geometry that matches the input frames: hardware
// frames (scale_vaapi ... hwdownload/hwupload) or software frames explicitly
// uploaded to the hardware encoder. maxWidth/maxHeight describe the largest
// portrait/landscape box; the scale expression preserves aspect ratio and
// rounds to even dimensions.
func (b HardwareBackend) videoArgs(profile string, hwDecode bool) (encoder []string, filter string) {
	longEdge, shortEdge := 1280, 720
	quality := "26"
	if profile == "degraded" {
		longEdge, shortEdge = 854, 480
		quality = "30"
	}
	switch b.Kind {
	case "vaapi":
		encoder = []string{"-c:v", "h264_vaapi", "-qp", quality}
		if b.LowPower {
			encoder = append(encoder, "-low_power", "1")
		}
		if hwDecode {
			filter = fmt.Sprintf("scale_vaapi=w='if(gte(iw,ih),min(%d,iw),-2)':h='if(gte(iw,ih),-2,min(%d,ih))':format=nv12,hwdownload,format=nv12,format=nv12,hwupload", longEdge, shortEdge)
		} else {
			filter = fmt.Sprintf("format=nv12,hwupload,scale_vaapi=w='if(gte(iw,ih),min(%d,iw),-2)':h='if(gte(iw,ih),-2,min(%d,ih))':format=nv12", longEdge, shortEdge)
		}
	case "nvenc":
		encoder = []string{"-c:v", "h264_nvenc", "-preset", "p4", "-rc", "vbr", "-cq", quality, "-b:v", "0"}
		if hwDecode {
			filter = fmt.Sprintf("scale_cuda=w='if(gte(iw,ih),min(%d,iw),-2)':h='if(gte(iw,ih),-2,min(%d,ih))':format=nv12,hwdownload,format=nv12,format=nv12,hwupload", longEdge, shortEdge)
		} else {
			filter = fmt.Sprintf("format=nv12,scale=w='if(gte(iw,ih),min(%d,iw),-2)':h='if(gte(iw,ih),-2,min(%d,ih))'", longEdge, shortEdge)
		}
	case "rkmpp":
		encoder = []string{"-c:v", "h264_rkmpp", "-rc_mode", "CQP", "-qp_init", quality}
		if hwDecode {
			filter = fmt.Sprintf("scale_rkrga=w='if(gte(iw,ih),min(%d,iw),-2)':h='if(gte(iw,ih),-2,min(%d,ih))':format=nv12,format=nv12", longEdge, shortEdge)
		} else {
			filter = fmt.Sprintf("format=nv12,scale=w='if(gte(iw,ih),min(%d,iw),-2)':h='if(gte(iw,ih),-2,min(%d,ih))':format=nv12", longEdge, shortEdge)
		}
	case "videotoolbox":
		encoder = []string{"-c:v", "h264_videotoolbox", "-realtime", "1", "-q:v", quality}
		filter = fmt.Sprintf("format=nv12,scale=w='if(gte(iw,ih),min(%d,iw),-2)':h='if(gte(iw,ih),-2,min(%d,ih))'", longEdge, shortEdge)
	}
	return encoder, filter
}

// probeArgs builds the synthetic encoder probe. It always feeds software frames
// through an explicit upload into the hardware encoder, so it verifies encode
// capability only and never mixes in hardware-decode options for lavfi input.
func (b HardwareBackend) probeArgs() []string {
	encoder, filter := b.videoArgs("normal", false)
	args := []string{"-hide_banner", "-loglevel", "error"}
	args = append(args, b.inputOptions(false)...)
	args = append(args, "-f", "lavfi", "-i", "testsrc2=size=512x512:rate=10", "-frames:v", "5")
	if filter != "" {
		args = append(args, "-vf", filter)
	}
	args = append(args, encoder...)
	args = append(args, "-an", "-f", "null", "-")
	return args
}

func (d *hardwareDetector) Status() HardwareStatus {
	if d == nil {
		return HardwareStatus{}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	s := HardwareStatus{Enabled: d.enabled, Checked: d.checked, Reason: d.reason, FallbackCount: d.fallbackCount}
	if d.backend != nil {
		s.Available = true
		s.Backend = d.backend.Kind
	}
	return s
}

// Detect returns the cached backend, probing candidates once if needed.
func (d *hardwareDetector) Detect(ctx context.Context) *HardwareBackend {
	if d == nil || !d.enabled {
		return nil
	}
	d.mu.Lock()
	if d.checked {
		backend := d.backend
		d.mu.Unlock()
		return backend
	}
	d.mu.Unlock()

	var picked *HardwareBackend
	var reason string
	if len(d.candidates) == 0 {
		reason = "no hardware encoder device detected"
	} else {
		for i := range d.candidates {
			candidate := d.candidates[i]
			if d.probeCandidate(ctx, candidate) {
				picked = &candidate
				break
			}
		}
		if picked == nil {
			reason = "hardware encoder probe failed; using software x264"
		}
	}
	d.mu.Lock()
	if !d.checked {
		d.checked = true
		d.backend = picked
		d.reason = reason
	}
	backend := d.backend
	d.mu.Unlock()
	return backend
}

func (d *hardwareDetector) probeCandidate(ctx context.Context, candidate HardwareBackend) bool {
	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, d.ffmpegPath, candidate.probeArgs()...)
	if err := cmd.Run(); err != nil {
		return false
	}
	return true
}

func (d *hardwareDetector) recordFallback() {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.fallbackCount++
	d.backend = nil
	d.reason = "hardware encoder failed; fell back to software x264"
	d.mu.Unlock()
}
