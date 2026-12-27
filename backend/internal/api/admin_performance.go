package api

import (
	"io/fs"
	"net/http"
	"os"
	"runtime"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nianzhibai/91/backend/internal/monitor"
)

type processSampler struct {
	mu           sync.Mutex
	at           time.Time
	cpu          time.Duration
	lastPercent  *float64
	lastWindowMs int64
}

type processStats struct {
	CPU      *float64 `json:"cpu"`
	WindowMs int64    `json:"windowMs"`
	PeakRSS  int64    `json:"peakRSS"`
	RSS      int64    `json:"rss"`
	Heap     uint64   `json:"heap"`
}

func (s *processSampler) sample() processStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(sample)
	out := processStats{Heap: sample[0].Value.Uint64()}
	cpu, ok := processUsage(&out)
	if !ok {
		return out
	}
	now := time.Now()
	if !s.at.IsZero() {
		elapsed := now.Sub(s.at)
		if elapsed < time.Second {
			out.CPU, out.WindowMs = s.lastPercent, s.lastWindowMs
			return out
		}
		percent := 100 * float64(cpu-s.cpu) / float64(elapsed)
		s.lastPercent, s.lastWindowMs = &percent, elapsed.Milliseconds()
		out.CPU, out.WindowMs = s.lastPercent, s.lastWindowMs
	}
	s.at, s.cpu = now, cpu
	return out
}

func (a *AdminServer) handlePerformance(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if a.GetIsolatedPreview == nil || a.GetIsolatedPreview() {
		http.NotFound(w, r)
		return
	}
	s := a.PerformanceSource
	if s == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	snapshot := map[string]any{
		"sampledAt": time.Now().UnixMilli(),
		"process":   a.process.sample(),
		"stream":    s.V2Video.Activity(),
		"covers":    s.V2VideoCards.CoverReads(),
		"list":      s.listTime.Stats(),
		"cover":     s.coverTime.Stats(),
		"prepare":   s.prepareTime.Stats(),
	}
	if r.URL.Query().Get("live") == "1" {
		snapshot["events"] = monitor.Recent()
		if runtime.GOOS == "linux" {
			snapshot["intelGraphicsMHz"] = intelGraphicsMHz(os.DirFS("/sys/bus/pci/devices/0000:00:02.0"))
		}
		if s.V2Video != nil {
			snapshot["directStreams"] = s.directStreams.Load()
		}
		if a.Imports != nil {
			snapshot["download"] = a.Imports.DownloadProgress()
		}
	}
	if s.V2 != nil {
		snapshot["query"] = s.V2.VideoListTime.Stats()
	}
	if s.V2Images != nil {
		stats := s.V2Images.CacheStats()
		snapshot["thumbs"] = map[string]int64{"hits": stats.Hits, "misses": stats.Misses, "bytes": stats.Bytes}
	}
	writeJSON(w, http.StatusOK, snapshot)
}

func (a *AdminServer) handleClearPerformance(w http.ResponseWriter, r *http.Request) {
	if a.GetIsolatedPreview == nil || a.GetIsolatedPreview() || a.PerformanceSource == nil {
		http.NotFound(w, r)
		return
	}
	target := routeParam(r, "target")
	if r.Header.Get("X-Confirm-Clear") != target {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	switch target {
	case "events":
		monitor.Clear()
	case "thumbnails":
		images := a.PerformanceSource.V2Images
		if images == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		images.ClearThumbnails()
	default:
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"success": true})
}

// Only sample the integrated Intel display controller at its conventional PCI
// address. A VAAPI backend alone cannot identify a GPU or its utilization.
func intelGraphicsMHz(device fs.FS) *int {
	vendor, err := fs.ReadFile(device, "vendor")
	if err != nil || strings.TrimSpace(string(vendor)) != "0x8086" {
		return nil
	}
	class, err := fs.ReadFile(device, "class")
	if err != nil || !strings.HasPrefix(string(class), "0x03") {
		return nil
	}
	files, err := fs.Glob(device, "drm/card[0-9]*/gt_act_freq_mhz")
	if err != nil || len(files) != 1 {
		return nil
	}
	raw, err := fs.ReadFile(device, files[0])
	if err != nil {
		return nil
	}
	mhz, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || mhz < 0 || mhz > 10000 {
		return nil
	}
	return &mhz
}
