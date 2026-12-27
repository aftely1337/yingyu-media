package v2

import (
	"sync"
	"time"

	"github.com/nianzhibai/91/backend/internal/monitor"
)

// Timing stores only lifetime totals for a fixed operation.
type Timing struct {
	mu     sync.Mutex
	totals TimingStats
}

type TimingStats struct {
	Count uint64 `json:"count"`
	Slow  uint64 `json:"slow"`
	MaxMs int64  `json:"maxMs"`
}

func (t *Timing) Start(op monitor.Operation) func() {
	start := time.Now()
	return func() { t.observe(op, time.Since(start)) }
}

func (t *Timing) observe(op monitor.Operation, elapsed time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.totals.Count++
	if elapsed >= 500*time.Millisecond {
		t.totals.Slow++
		monitor.Slow(op, elapsed)
	}
	t.totals.MaxMs = max(t.totals.MaxMs, elapsed.Milliseconds())
}

func (t *Timing) Stats() TimingStats {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.totals
}

type StreamActivity struct {
	Sessions   int            `json:"sessions"`
	CacheBytes int64          `json:"cacheBytes"` // Registered HLS and hover clip bytes, not live file sizes.
	Hardware   HardwareStatus `json:"hardware"`
	Waiting    int64          `json:"waiting"`
	Active     int            `json:"active"`
	EncodingHW int64          `json:"encodingHW"`
	EncodingSW int64          `json:"encodingSW"`
	Copying    int64          `json:"copying"`
}

// Read the detector's cached result without probing or enumerating jobs.
func (s *VideoService) Activity() *StreamActivity {
	if s == nil || s.stream == nil {
		return nil
	}
	m := s.stream
	hw := m.hw.Status()
	hw.Reason = ""
	switch hw.Backend {
	case "vaapi", "nvenc", "rkmpp":
	default:
		hw.Backend = ""
	}
	m.mu.Lock()
	sessions := len(m.sessions)
	m.mu.Unlock()
	_, cacheBytes := m.cache.Stats()
	return &StreamActivity{
		Sessions:   sessions,
		CacheBytes: cacheBytes,
		Hardware:   hw,
		Waiting:    m.waiting.Load(),
		Active:     len(m.sem),
		EncodingHW: m.hardwareRunning.Load(),
		EncodingSW: m.softwareRunning.Load(),
		Copying:    m.copying.Load(),
	}
}

type CoverReads struct {
	Hits   int64 `json:"hits"`
	Misses int64 `json:"misses"`
}

func (s *VideoCardService) CoverReads() *CoverReads {
	if s == nil {
		return nil
	}
	return &CoverReads{Hits: s.coverHits.Load(), Misses: s.coverMisses.Load()}
}
