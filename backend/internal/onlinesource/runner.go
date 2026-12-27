package onlinesource

import (
	"bytes"
	"context"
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
	"unicode/utf16"
)

const (
	maxStdoutBytes          = 8 << 20
	maxStderrBytes          = 64 << 10
	maxPlaybackContextBytes = 32 << 10
)

// request is the job document handed to a source script. It deliberately
// mirrors the crawler protocol shape so a script author only learns one
// convention: declare actions, read a JSON job, print one JSON result.
type request struct {
	Protocol string          `json:"protocol"`
	Action   string          `json:"action"`
	Params   map[string]any  `json:"params"`
	Config   json.RawMessage `json:"config"`
	Network  requestNetwork  `json:"network"`
	SourceID string          `json:"source_id"`
}

type requestNetwork struct {
	ProxyURL string `json:"proxy_url"`
}

// response is what a script prints. Exactly one of Data/Error must be set.
type response struct {
	Data  json.RawMessage `json:"data"`
	Error string          `json:"error"`
}

// Source is a runnable online source: a definition plus the process plumbing
// needed to answer one browse request at a time.
type Source struct {
	def Definition

	mu          sync.Mutex
	workDir     string
	callCount   uint64
	cookieStore *CookieStore
}

// NewSource prepares a source for use. tempRoot is where per-call job files are
// written; it must be writable by the service account.
func NewSource(def Definition, tempRoot string) (*Source, error) {
	if strings.TrimSpace(def.ScriptPath) == "" {
		return nil, errors.New("在线源缺少脚本路径")
	}
	if _, err := os.Stat(def.ScriptPath); err != nil {
		return nil, fmt.Errorf("在线源脚本不可用: %w", err)
	}
	if strings.TrimSpace(def.PythonPath) == "" {
		def.PythonPath = defaultPythonPath
	}
	if def.Timeout <= 0 {
		def.Timeout = DefaultTimeout
	}
	if def.Timeout > MaxTimeout {
		def.Timeout = MaxTimeout
	}
	if strings.TrimSpace(def.Config) == "" {
		def.Config = "{}"
	}

	dir := filepath.Join(tempRoot, "onlinesources", def.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("创建在线源工作目录失败: %w", err)
	}
	return &Source{def: def, workDir: dir}, nil
}

// ID returns the stable identifier used by HTTP routes.
func (s *Source) ID() string { return s.def.ID }

// Name returns the administrator-visible display name.
func (s *Source) Name() string { return s.def.Name }

// ScriptPath returns the backing script, for diagnostics only.
func (s *Source) ScriptPath() string { return s.def.ScriptPath }

// Definition returns the normalized runtime definition.
func (s *Source) Definition() Definition {
	if s == nil {
		return Definition{}
	}
	return s.def
}

// SetCookieStore connects both mounted sources and temporary admin tests to
// the same live credential store before they are called.
func (s *Source) SetCookieStore(store *CookieStore) {
	s.cookieStore = store
}

// Call runs one action against the script and returns the raw data payload.
func (s *Source) Call(ctx context.Context, action string, params map[string]any) (json.RawMessage, error) {
	return s.call(ctx, action, params, nil)
}

// ResolvePlay binds private renewal context to this source and episode.
func (s *Source) ResolvePlay(ctx context.Context, episodeID string) (PlayResult, error) {
	return s.resolvePlay(ctx, episodeID, nil)
}

func (s *Source) resolvePlay(ctx context.Context, episodeID string, playbackContext json.RawMessage) (PlayResult, error) {
	raw, err := s.call(ctx, "play", map[string]any{"id": episodeID}, playbackContext)
	if err != nil {
		return PlayResult{}, err
	}
	result, err := DecodePlayResult(raw)
	if err != nil {
		return PlayResult{}, err
	}
	if len(result.refreshContext) > 0 {
		if result.Kind != "hls" || result.MediaAuth == nil || result.ExpiresAt <= 0 {
			return PlayResult{}, errors.New("在线源媒体续期数据无效")
		}
		nextContext := bytes.Clone(result.refreshContext)
		owner, _ := ctx.Value(ownerContextKey{}).(int64)
		result.Refresh = func(nextCtx context.Context) (PlayResult, error) {
			return s.resolvePlay(WithOwner(nextCtx, owner), episodeID, nextContext)
		}
	}
	return result, nil
}

func (s *Source) call(ctx context.Context, action string, params map[string]any, playbackContext json.RawMessage) (json.RawMessage, error) {
	action = strings.TrimSpace(action)
	if !validAction(action) {
		return nil, fmt.Errorf("不支持的在线源动作 %q", action)
	}
	callCtx, cancel := context.WithTimeout(ctx, s.def.Timeout)
	defer cancel()

	if params == nil {
		params = map[string]any{}
	}
	cookie := ""
	if s.def.Credentials == CookieCredential && cookieAction(action) && s.cookieStore != nil {
		value, configured, err := s.cookieStore.Cookie(s.def.ID)
		if err != nil {
			return nil, errors.New("在线源凭据读取失败")
		}
		if configured {
			cookie = value
		}
	}

	payload, err := json.Marshal(request{
		Protocol: ProtocolV1,
		Action:   action,
		Params:   params,
		Config:   json.RawMessage(s.def.Config),
		Network:  requestNetwork{ProxyURL: s.def.ProxyURL},
		SourceID: s.def.ID,
	})
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %w", err)
	}

	jobPath, err := s.writeJob(payload)
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(jobPath) }()

	cmd := exec.CommandContext(callCtx, s.def.PythonPath, s.def.ScriptPath, "--job", jobPath)
	cmd.Dir = s.workDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &stdout, limit: maxStdoutBytes}
	cmd.Stderr = &limitedWriter{buf: &stderr, limit: maxStderrBytes}
	cmd.Env = s.commandEnv(action, cookie)
	if action != "image" {
		scope, err := s.callScope(callCtx)
		if err != nil {
			return nil, fmt.Errorf("构造在线源隔离范围失败: %w", err)
		}
		deadline, _ := callCtx.Deadline()
		budget := time.Until(deadline).Milliseconds()
		if err := callCtx.Err(); err != nil {
			return nil, err
		}
		if budget <= 0 {
			return nil, context.DeadlineExceeded
		}
		cmd.Env = append(cmd.Env, "ONLINE_SOURCE_SCOPE="+scope,
			"ONLINE_SOURCE_BUDGET_MS="+strconv.FormatInt(budget, 10),
			"ONLINE_SOURCE_DEADLINE_MS="+strconv.FormatInt(deadline.UnixMilli(), 10))
	}
	if action == "play" && len(playbackContext) > 0 {
		cmd.Env = append(cmd.Env, "ONLINE_SOURCE_PLAYBACK_CONTEXT="+string(playbackContext))
	}
	cmd.WaitDelay = 3 * 1e9 // 3s grace before a hard kill

	runErr := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if callCtx.Err() != nil && errors.Is(callCtx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("在线源 %s 执行超时（%s）", s.def.ID, s.def.Timeout)
	}
	if errors.Is(runErr, exec.ErrWaitDelay) {
		runErr = nil
	}

	stdoutText := redactCredential(stdout.String(), cookie)
	stderrText := redactCredential(stderr.String(), cookie)
	var parsed response
	trimmed := bytes.TrimSpace([]byte(stdoutText))
	var parseErr error
	if len(trimmed) > 0 {
		parseErr = json.Unmarshal(trimmed, &parsed)
	}
	if action == "play" && (parseErr != nil || parsed.Error != "" || runErr != nil) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("在线源 %s 播放解析失败，请检查站点连接后重试", s.def.ID)
	}
	// Script diagnostics may contain partial or encoded credentials; matching
	// only the full header is insufficient for credential-bearing calls.
	if cookie != "" && (parseErr != nil || parsed.Error != "" || runErr != nil) {
		return nil, fmt.Errorf("在线源 %s 登录查询失败，请检查站点连接或更新 Cookie 后重试", s.def.ID)
	}
	if parseErr != nil {
		return nil, fmt.Errorf("在线源 %s 输出不是合法 JSON: %w\n%s", s.def.ID, parseErr, tail(stderrText, 400))
	}
	if parsed.Error != "" {
		return nil, fmt.Errorf("%s", redactCredential(parsed.Error, cookie))
	}
	if runErr != nil {
		detail := tail(stderrText, 400)
		if detail == "" {
			detail = runErr.Error()
		}
		return nil, fmt.Errorf("在线源 %s 执行失败: %s", s.def.ID, redactCredential(detail, cookie))
	}
	if len(parsed.Data) == 0 {
		return nil, fmt.Errorf("在线源 %s 没有返回数据", s.def.ID)
	}
	return parsed.Data, nil
}

func (s *Source) commandEnv(action, cookie string) []string {
	env := make([]string, 0, len(os.Environ())+6)
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(name, "ONLINE_SOURCE_COOKIE") ||
			strings.EqualFold(name, "ONLINE_SOURCE_PLAYBACK_CONTEXT") ||
			strings.EqualFold(name, "ONLINE_SOURCE_SCOPE") ||
			strings.EqualFold(name, "ONLINE_SOURCE_BUDGET_MS") ||
			strings.EqualFold(name, "ONLINE_SOURCE_DEADLINE_MS") {
			continue
		}
		env = append(env, entry)
	}
	proxy := strings.TrimSpace(s.def.ProxyURL)
	if proxy != "" {
		env = append(env,
			"HTTP_PROXY="+proxy,
			"HTTPS_PROXY="+proxy,
			"http_proxy="+proxy,
			"https_proxy="+proxy,
			"NO_PROXY=",
			"no_proxy=",
		)
	}
	if s.def.Credentials == CookieCredential && cookieAction(action) && cookie != "" {
		env = append(env, "ONLINE_SOURCE_COOKIE="+cookie)
	}
	return env
}

func cookieAction(action string) bool {
	switch action {
	case "home", "search", "author":
		return true
	default:
		return false
	}
}

func redactCredential(value, cookie string) string {
	if cookie == "" {
		return value
	}
	for _, candidate := range []string{cookie, pythonJSONEscaped(cookie)} {
		if candidate != "" {
			value = strings.ReplaceAll(value, candidate, "[REDACTED]")
		}
	}
	return value
}

func pythonJSONEscaped(value string) string {
	var escaped strings.Builder
	for _, char := range value {
		switch char {
		case '"':
			escaped.WriteString(`\"`)
		case '\\':
			escaped.WriteString(`\\`)
		case '\b':
			escaped.WriteString(`\b`)
		case '\f':
			escaped.WriteString(`\f`)
		case '\n':
			escaped.WriteString(`\n`)
		case '\r':
			escaped.WriteString(`\r`)
		case '\t':
			escaped.WriteString(`\t`)
		default:
			switch {
			case char < 0x20:
				fmt.Fprintf(&escaped, `\u%04x`, char)
			case char <= 0x7e:
				escaped.WriteRune(char)
			default:
				for _, unit := range utf16.Encode([]rune{char}) {
					fmt.Fprintf(&escaped, `\u%04x`, unit)
				}
			}
		}
	}
	return escaped.String()
}

func (s *Source) writeJob(payload []byte) (string, error) {
	s.mu.Lock()
	s.callCount++
	seq := s.callCount
	s.mu.Unlock()

	path := filepath.Join(s.workDir, fmt.Sprintf("request-%d.json", seq))
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		return "", fmt.Errorf("写入请求文件失败: %w", err)
	}
	return path, nil
}

func validAction(action string) bool {
	switch action {
	case "home", "category", "search", "author", "detail", "play", "image":
		return true
	default:
		return false
	}
}

// Registry holds every enabled online source keyed by id.
type Registry struct {
	mu      sync.RWMutex
	sources map[string]*Source
	order   []string
}

// SetCookieStore attaches the live credential store to every mounted source.
func (r *Registry) SetCookieStore(store *CookieStore) {
	if r == nil {
		return
	}
	for _, source := range r.Sources() {
		source.SetCookieStore(store)
	}
}

// NewRegistry builds a registry from YAML definitions. Invalid definitions are
// reported through the returned error slice so one broken source cannot stop
// the server from starting.
func NewRegistry(defs []ConfigDefinition, baseDir, tempRoot string) (*Registry, []error) {
	reg := &Registry{sources: map[string]*Source{}}
	var problems []error
	for _, raw := range defs {
		def, err := raw.Normalize(baseDir)
		if err != nil {
			if !ErrDisabled(err) {
				problems = append(problems, err)
			}
			continue
		}
		src, err := NewSource(def, tempRoot)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if _, exists := reg.sources[def.ID]; exists {
			problems = append(problems, fmt.Errorf("在线源 id %q 重复", def.ID))
			continue
		}
		reg.sources[def.ID] = src
		reg.order = append(reg.order, def.ID)
	}
	sort.Strings(reg.order)
	return reg, problems
}

// Get returns a source by id.
func (r *Registry) Get(id string) (*Source, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	src, ok := r.sources[id]
	return src, ok
}

// Remove unmounts a source without deleting its script or saved media.
func (r *Registry) Remove(id string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.sources, id)
	for index, current := range r.order {
		if current == id {
			r.order = append(r.order[:index], r.order[index+1:]...)
			break
		}
	}
}

// Sources returns every configured source in stable order.
func (r *Registry) Sources() []*Source {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Source, 0, len(r.order))
	for _, id := range r.order {
		if src, ok := r.sources[id]; ok {
			out = append(out, src)
		}
	}
	return out
}

// Len reports how many sources are mounted.
func (r *Registry) Len() int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.sources)
}

// limitedWriter truncates oversized process output instead of letting a
// misbehaving script exhaust memory.
type limitedWriter struct {
	buf   *bytes.Buffer
	limit int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.buf.Len() >= w.limit {
		return len(p), nil
	}
	remaining := w.limit - w.buf.Len()
	if len(p) > remaining {
		w.buf.Write(p[:remaining])
		return len(p), nil
	}
	w.buf.Write(p)
	return len(p), nil
}

func tail(text string, limit int) string {
	text = strings.TrimSpace(text)
	if len(text) <= limit {
		return text
	}
	return text[len(text)-limit:]
}
