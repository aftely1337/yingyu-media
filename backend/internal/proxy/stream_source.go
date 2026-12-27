package proxy

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/nianzhibai/91/backend/internal/drives"
)

const streamObservationTTL = 30 * time.Minute

type streamObservationKey struct{ driveID, fileID, playbackID string }
type observedURLSource struct {
	failure streamErrorResponse
	source  string
	used    time.Time
}

// HasOriginalPlaybackProvider lets the API attach optional source information
// without resolving a link or contacting the provider just to render a menu.
func (p *Proxy) HasOriginalPlaybackProvider(driveID string) bool {
	d, ok := p.Registry.Get(driveID)
	if !ok {
		return false
	}
	_, ok = d.(drives.OriginalPlaybackProvider)
	return ok
}

// observeStreamURLSource records the link chosen by the actual media request,
// including cache hits. A per-playback ID keeps simultaneous viewers and old
// buffered streams independent from later URL resolutions for the same file.
func (p *Proxy) observeStreamURLSource(driveID, fileID, playbackID, source string) {
	p.storeObservation(streamObservationKey{driveID, fileID, playbackID}, observedURLSource{source: source})
}

func (p *Proxy) storeObservation(key streamObservationKey, observation observedURLSource) {
	playbackID := key.playbackID
	if len(playbackID) != 36 {
		return
	}
	if _, err := uuid.Parse(playbackID); err != nil {
		return
	}
	now := time.Now()
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	for k, value := range p.observedURLSources {
		if now.Sub(value.used) >= streamObservationTTL {
			delete(p.observedURLSources, k)
		}
	}
	if _, exists := p.observedURLSources[key]; !exists && len(p.observedURLSources) >= linkCacheMaxEntries {
		var oldest streamObservationKey
		var used time.Time
		for k, value := range p.observedURLSources {
			if used.IsZero() || value.used.Before(used) {
				oldest = k
				used = value.used
			}
		}
		delete(p.observedURLSources, oldest)
	}
	observation.used = now
	p.observedURLSources[key] = observation
}

// ObservedStreamURLSource is read-only: UI information requests never resolve a
// new link, fetch video bytes, or change which interface a viewer is using.
func (p *Proxy) ObservedStreamURLSource(driveID, fileID, playbackID string) string {
	key := streamObservationKey{driveID, fileID, playbackID}
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	if value, ok := p.observedURLSources[key]; ok {
		if time.Since(value.used) < streamObservationTTL {
			return value.source
		}
		delete(p.observedURLSources, key)
	}
	return ""
}

// Only the classified response is retained. A diagnostic must never issue a
// second provider request, even on an observation miss or a CDN redirect.
func (p *Proxy) serveStreamDiagnostic(w http.ResponseWriter, key streamObservationKey) {
	w.Header().Set("Cache-Control", "no-store")
	p.cacheMu.Lock()
	observed := p.observedURLSources[key]
	p.cacheMu.Unlock()
	if observed.failure.Code == "" || time.Since(observed.used) > time.Minute {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusFailedDependency)
	_ = json.NewEncoder(w).Encode(observed.failure)
}

func (p *Proxy) TracksStreamFailure(driveID string) bool {
	d, ok := p.Registry.Get(driveID)
	return ok && (d.Kind() == "p115" || d.Kind() == "wopan")
}
