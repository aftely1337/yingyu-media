package onlinesource

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nianzhibai/91/backend/internal/streamhttp"
)

// PlayResult is the `play` payload a source script returns.
type PlayResult struct {
	Kind           string                                    `json:"kind"`
	URL            string                                    `json:"url"`
	Headers        map[string]string                         `json:"headers"`
	ExpiresAt      int64                                     `json:"expires_at"`
	Title          string                                    `json:"title"`
	MediaAuth      *MediaAuth                                `json:"media_auth,omitempty"`
	Refresh        func(context.Context) (PlayResult, error) `json:"-"`
	refreshContext json.RawMessage
}

// Session is one resolved play target. Upstream credentials stay in this
// process: the client only ever receives the session id and signed media URLs.
type Session struct {
	ID          string
	SourceID    string
	Owner       int64
	Kind        string
	Upstream    string
	Headers     http.Header
	Secret      []byte
	CreatedAt   time.Time
	ExpiresAt   time.Time
	mediaAuth   *MediaAuth
	playMu      sync.Mutex
	current     playbackState
	refreshDone chan struct{}
	retryAt     time.Time
	lastAccess  time.Time
	now         func() time.Time
}

// SessionStore keeps resolved play sessions for a bounded time.
type SessionStore struct {
	mu        sync.Mutex
	items     map[string]*Session
	seq       uint64
	now       func() time.Time
	lastSweep time.Time
}

// NewSessionStore returns an empty store.
func NewSessionStore() *SessionStore {
	return &SessionStore{items: map[string]*Session{}, now: time.Now}
}

// Put registers a play result for an unowned caller. API handlers use
// PutForOwner so relay sessions remain bound to the authenticated user.
func (s *SessionStore) Put(sourceID string, result PlayResult) (*Session, error) {
	return s.PutForOwner(sourceID, 0, result)
}

// PutForOwner registers a play result bound to one authenticated user id.
func (s *SessionStore) PutForOwner(sourceID string, owner int64, result PlayResult) (*Session, error) {
	target := strings.TrimSpace(result.URL)
	parsed, err := url.Parse(target)
	if err != nil || validateRelayURL(parsed) != nil {
		return nil, errors.New("在线源返回的播放地址无效")
	}
	kind := strings.ToLower(strings.TrimSpace(result.Kind))
	if result.MediaAuth != nil && kind != "hls" {
		return nil, errors.New("在线源媒体鉴权只支持显式 HLS 类型")
	}
	if kind == "" {
		kind = detectKind(target)
	}
	auth, err := validateMediaAuth(result.MediaAuth, parsed, kind)
	if err != nil {
		return nil, err
	}
	target = auth.strip(target)

	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, fmt.Errorf("生成会话密钥失败: %w", err)
	}

	now := s.now()
	expiry := now.Add(sessionTTL)
	if result.Refresh != nil {
		if auth == nil || result.ExpiresAt <= now.Unix() {
			return nil, errors.New("在线源媒体续期数据无效")
		}
		expiry = now.Add(renewableSessionTTL)
	} else if result.ExpiresAt > 0 {
		if upstream := time.Unix(result.ExpiresAt, 0); upstream.After(now) && upstream.Before(expiry) {
			expiry = upstream
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
	if len(s.items) >= maxPlaySessions {
		s.evictOldestLocked()
	}
	s.seq++
	session := &Session{
		ID:        sessionKey(sourceID, s.seq),
		SourceID:  sourceID,
		Owner:     owner,
		Kind:      kind,
		Upstream:  target,
		Headers:   toHeader(result.Headers),
		Secret:    secret,
		CreatedAt: now,
		ExpiresAt: expiry,
		mediaAuth: auth,
		current: playbackState{
			auth: auth, headers: toHeader(result.Headers),
			expires: time.Unix(result.ExpiresAt, 0), refresh: result.Refresh,
		},
		lastAccess: now,
		now:        s.now,
	}
	s.items[session.ID] = session
	return session, nil
}

// Get returns a live session by id.
func (s *SessionStore) Get(id string) (*Session, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.items[id]
	if !ok {
		return nil, false
	}
	if !session.touch(s.now()) {
		delete(s.items, id)
		return nil, false
	}
	return session, true
}

func (s *SessionStore) sweepLocked(now time.Time) {
	if now.Sub(s.lastSweep) < sessionSweepPeriod {
		return
	}
	s.lastSweep = now
	for id, session := range s.items {
		if session.expired(now) {
			delete(s.items, id)
		}
	}
}

func (s *SessionStore) evictOldestLocked() {
	var oldestID string
	var oldest time.Time
	for id, session := range s.items {
		if oldestID == "" || session.CreatedAt.Before(oldest) {
			oldestID, oldest = id, session.CreatedAt
		}
	}
	if oldestID != "" {
		delete(s.items, oldestID)
	}
}

// Sign returns a URL-safe signature binding one media URL to one session.
func (s *Session) Sign(target string) string {
	mac := hmac.New(sha256.New, s.Secret)
	mac.Write([]byte(target))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:12])
}

// Verify reports whether target carries a signature this session produced.
func (s *Session) Verify(target, signature string) bool {
	expected := s.Sign(target)
	return hmac.Equal([]byte(expected), []byte(signature))
}

func detectKind(raw string) string {
	lower := strings.ToLower(raw)
	if strings.Contains(lower, ".m3u8") {
		return "hls"
	}
	return "file"
}

func toHeader(values map[string]string) http.Header {
	header := http.Header{}
	for key, value := range values {
		key = strings.TrimSpace(key)
		if key == "" || strings.TrimSpace(value) == "" {
			continue
		}
		header.Set(key, value)
	}
	return header
}

// Relay answers media requests for online sources. It owns the upstream HTTP
// client and rewrites HLS playlists so browsers never see upstream headers.
type Relay struct {
	sessions        *SessionStore
	client          *http.Client
	network         *relayNetworkPolicy
	mediaIdleWindow time.Duration
}

// NewRelay wires a relay to a session store.
func NewRelay(sessions *SessionStore) *Relay {
	network := newRelayNetworkPolicy()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = network.dialPublic
	transport.ResponseHeaderTimeout = 20 * time.Second
	return &Relay{
		sessions:        sessions,
		network:         network,
		mediaIdleWindow: 30 * time.Second,
		client: &http.Client{
			Transport: transport,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) > 5 {
					return errors.New("在线源播放重定向次数过多")
				}
				if err := network.validate(req.Context(), req.URL); err != nil {
					return err
				}
				if err := streamhttp.CheckRedirect(req, via); err != nil {
					return err
				}
				if len(via) > 0 {
					limitCrossOriginHeaders(req.Header, via[0].URL, req.URL)
				}
				if auth, ok := req.Context().Value(mediaAuthContextKey{}).(*MediaAuth); ok {
					auth.apply(req.URL)
					// net/http builds redirect Referer from the credential-bearing URL.
					if referer := req.Header.Get("Referer"); referer != "" {
						req.Header.Set("Referer", auth.strip(referer))
					}
				}
				return nil
			},
		},
	}
}

// ServeManifest fetches and rewrites an HLS playlist.
func (r *Relay) ServeManifest(w http.ResponseWriter, req *http.Request, session *Session) {
	target := session.Upstream
	if encoded := req.URL.Query().Get("u"); encoded != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(encoded)
		if err != nil || !session.Verify(string(decoded), req.URL.Query().Get("s")) {
			http.Error(w, "清单地址签名无效", http.StatusForbidden)
			return
		}
		target = string(decoded)
	}
	ctx, cancel := context.WithTimeout(req.Context(), 30*time.Second)
	defer cancel()
	body, err := r.fetch(ctx, session, target, "")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer body.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(body.Body, maxManifestBytes+1))
	if err != nil {
		http.Error(w, "读取清单失败", http.StatusBadGateway)
		return
	}
	if len(raw) > maxManifestBytes {
		http.Error(w, "上游 HLS 清单超过大小限制", http.StatusBadGateway)
		return
	}
	text := string(raw)
	if !strings.Contains(text, "#EXTM3U") {
		http.Error(w, "上游返回的不是 HLS 清单", http.StatusBadGateway)
		return
	}

	rewritten := r.rewriteManifest(text, session, body.Request.URL)
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, rewritten)
}

// ServeMedia proxies a segment, key or whole file, passing Range through.
func (r *Relay) ServeMedia(w http.ResponseWriter, req *http.Request, session *Session, target, signature string) {
	if !session.Verify(target, signature) {
		http.Error(w, "媒体地址签名无效", http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()
	body, err := r.fetch(ctx, session, target, req.Header.Get("Range"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer body.Body.Close()

	for _, key := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "Etag"} {
		if value := body.Header.Get(key); value != "" {
			w.Header().Set(key, value)
		}
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(body.StatusCode)
	if req.Method == http.MethodHead {
		return
	}
	copyMediaWithIdle(w, body.Body, cancel, r.mediaIdleWindow)
}

func copyMediaWithIdle(dst io.Writer, source io.Reader, cancel context.CancelFunc, idle time.Duration) {
	timer := time.AfterFunc(idle, cancel)
	defer timer.Stop()
	buffer := make([]byte, 64<<10)
	for {
		timer.Reset(idle)
		n, err := source.Read(buffer)
		timer.Stop()
		if n > 0 {
			if _, writeErr := dst.Write(buffer[:n]); writeErr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// ClientURL builds a signed relay URL the player can request directly.
func (r *Relay) ClientURL(session *Session, endpoint, target string) string {
	target = session.mediaAuth.strip(target)
	values := url.Values{}
	values.Set("session", session.ID)
	values.Set("u", base64.RawURLEncoding.EncodeToString([]byte(target)))
	values.Set("s", session.Sign(target))
	return "/p/source/" + session.SourceID + "/" + endpoint + "?" + values.Encode()
}

// ManifestURL is the client-facing entry point for an HLS session.
func (r *Relay) ManifestURL(session *Session) string {
	return "/p/source/" + session.SourceID + "/manifest?session=" + url.QueryEscape(session.ID)
}

// DirectURL is the client-facing entry point for a whole-file session.
func (r *Relay) DirectURL(session *Session) string {
	return r.ClientURL(session, "direct", session.Upstream)
}

func (r *Relay) rewriteManifest(text string, session *Session, base *url.URL) string {
	var out strings.Builder
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var variantNext bool
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			out.WriteString(line)
		case strings.HasPrefix(trimmed, "#"):
			out.WriteString(rewriteTagURIs(line, base, r, session))
			if strings.HasPrefix(trimmed, "#EXT-X-STREAM-INF:") {
				variantNext = true
			}
		default:
			endpoint := "segment"
			if variantNext || isManifestPath(trimmed) {
				endpoint = "manifest"
			}
			out.WriteString(r.ClientURL(session, endpoint, resolveURL(base, trimmed)))
			variantNext = false
		}
		out.WriteString("\n")
	}
	return strings.TrimRight(out.String(), "\n") + "\n"
}

func isManifestPath(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && strings.HasSuffix(strings.ToLower(parsed.Path), ".m3u8")
}

// rewriteTagURIs rewrites URI="..." attributes (AES keys, init maps). The
// attribute name decides which relay endpoint handles the target.
func rewriteTagURIs(line string, base *url.URL, relay *Relay, session *Session) string {
	const marker = `URI="`
	endpoint := "key"
	if strings.HasPrefix(strings.TrimSpace(line), "#EXT-X-MEDIA:") ||
		strings.HasPrefix(strings.TrimSpace(line), "#EXT-X-I-FRAME-STREAM-INF:") {
		endpoint = "manifest"
	}
	var out strings.Builder
	rest := line
	for {
		index := strings.Index(rest, marker)
		if index < 0 {
			out.WriteString(rest)
			return out.String()
		}
		out.WriteString(rest[:index+len(marker)])
		rest = rest[index+len(marker):]
		end := strings.Index(rest, `"`)
		if end < 0 {
			out.WriteString(rest)
			return out.String()
		}
		target := resolveURL(base, rest[:end])
		out.WriteString(relay.ClientURL(session, endpoint, target))
		rest = rest[end:]
	}
}

func resolveURL(base *url.URL, raw string) string {
	if base == nil {
		return raw
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return base.ResolveReference(parsed).String()
}

// fetch issues one upstream request with the session headers attached.
func (r *Relay) fetch(ctx context.Context, session *Session, target, byteRange string) (*http.Response, error) {
	return r.fetchAttempt(ctx, session, target, byteRange, false)
}

func (r *Relay) fetchAttempt(ctx context.Context, session *Session, target, byteRange string, retried bool) (*http.Response, error) {
	state, err := session.playback(ctx)
	if err != nil {
		return nil, err
	}
	if state.auth != nil {
		ctx = context.WithValue(ctx, mediaAuthContextKey{}, state.auth)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, errors.New("构造上游请求失败")
	}
	if err := r.network.validate(ctx, request.URL); err != nil {
		return nil, err
	}
	state.auth.apply(request.URL)
	for key, values := range state.headers {
		for _, value := range values {
			request.Header.Add(key, value)
		}
	}
	origin, _ := url.Parse(session.Upstream)
	limitCrossOriginHeaders(request.Header, origin, request.URL)
	request.Header.Set("Accept-Encoding", "identity")
	if byteRange != "" {
		request.Header.Set("Range", byteRange)
	}
	response, err := r.client.Do(request)
	if err != nil {
		return nil, errors.New("上游请求失败")
	}
	if (response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden) &&
		state.refresh != nil && response.Request != nil && state.auth.contains(response.Request.URL) {
		session.rejectAuth(state.auth, retried)
		if !retried {
			response.Body.Close()
			return r.fetchAttempt(ctx, session, target, byteRange, true)
		}
	}
	if encoding := strings.TrimSpace(response.Header.Get("Content-Encoding")); encoding != "" &&
		!strings.EqualFold(encoding, "identity") {
		response.Body.Close()
		return nil, errors.New("上游返回不支持的内容编码")
	}
	if response.StatusCode >= http.StatusBadRequest && response.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		defer response.Body.Close()
		return nil, fmt.Errorf("上游返回 HTTP %d", response.StatusCode)
	}
	return response, nil
}

func limitCrossOriginHeaders(headers http.Header, origin, target *url.URL) {
	if origin != nil && target != nil && strings.EqualFold(origin.Scheme, target.Scheme) &&
		strings.EqualFold(origin.Host, target.Host) {
		return
	}
	for key := range headers {
		switch http.CanonicalHeaderKey(key) {
		case "User-Agent", "Accept", "Accept-Language", "Accept-Encoding", "Referer", "Origin", "Range", "If-Range":
		default:
			headers.Del(key)
		}
	}
}

// PlayPayload is the JSON handed to the frontend for one resolved play target.
type PlayPayload struct {
	SourceID  string `json:"sourceId"`
	SessionID string `json:"sessionId"`
	Kind      string `json:"kind"`
	URL       string `json:"url"`
	ExpiresAt int64  `json:"expiresAt"`
	Title     string `json:"title,omitempty"`
}

// DecodePlayResult parses a script payload into a PlayResult.
func DecodePlayResult(raw json.RawMessage) (PlayResult, error) {
	var payload struct {
		PlayResult
		RefreshContext json.RawMessage `json:"refresh_context"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return PlayResult{}, errors.New("播放数据格式错误")
	}
	result := payload.PlayResult
	if strings.TrimSpace(result.URL) == "" {
		return result, errors.New("在线源没有返回播放地址")
	}
	if len(payload.RefreshContext) > 0 && string(payload.RefreshContext) != "null" {
		var object map[string]json.RawMessage
		if len(payload.RefreshContext) > maxPlaybackContextBytes ||
			json.Unmarshal(payload.RefreshContext, &object) != nil || object == nil {
			return PlayResult{}, errors.New("在线源媒体续期数据无效")
		}
		result.refreshContext = payload.RefreshContext
	}
	return result, nil
}
