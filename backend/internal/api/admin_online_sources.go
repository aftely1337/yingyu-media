package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/nianzhibai/91/backend/internal/config"
	"github.com/nianzhibai/91/backend/internal/onlinesource"
	"github.com/nianzhibai/91/backend/internal/persistence"
)

const maxOnlineSourceScriptBytes = 2 * 1024 * 1024

type adminOnlineSourceDTO struct {
	ID             string                     `json:"id"`
	Name           string                     `json:"name"`
	Script         string                     `json:"script"`
	SourceURL      string                     `json:"sourceUrl,omitempty"`
	Enabled        bool                       `json:"enabled"`
	PythonPath     string                     `json:"pythonPath,omitempty"`
	ProxyURL       string                     `json:"proxyUrl,omitempty"`
	TimeoutSeconds int                        `json:"timeoutSeconds"`
	Config         map[string]any             `json:"config"`
	Status         string                     `json:"status"`
	StatusText     string                     `json:"statusText"`
	LastError      string                     `json:"lastError,omitempty"`
	Cookie         *onlinesource.CookieStatus `json:"cookie,omitempty"`
}

type adminOnlineSourceListDTO struct {
	Version string                 `json:"version"`
	Sources []adminOnlineSourceDTO `json:"sources"`
}

type upsertOnlineSourceReq struct {
	Version        string         `json:"version"`
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Script         string         `json:"script"`
	SourceURL      string         `json:"sourceUrl"`
	Enabled        *bool          `json:"enabled"`
	PythonPath     string         `json:"pythonPath"`
	ProxyURL       string         `json:"proxyUrl"`
	TimeoutSeconds int            `json:"timeoutSeconds"`
	Config         map[string]any `json:"config"`
}

type setOnlineSourceEnabledReq struct {
	Version string `json:"version"`
	Enabled bool   `json:"enabled"`
}

type deleteOnlineSourceReq struct {
	Version      string `json:"version"`
	DeleteScript bool   `json:"deleteScript"`
}

type importOnlineSourceURLReq struct {
	URL      string `json:"url"`
	FileName string `json:"fileName"`
}

type onlineSourceTestResult struct {
	OK         bool                   `json:"ok"`
	Error      string                 `json:"error,omitempty"`
	DurationMS int64                  `json:"durationMs"`
	Name       string                 `json:"name,omitempty"`
	Protocol   string                 `json:"protocol,omitempty"`
	Categories []onlineSourceCategory `json:"categories"`
	Raw        string                 `json:"raw,omitempty"`
}

type onlineSourceCategory struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (a *AdminServer) handleAdminListOnlineSources(w http.ResponseWriter, r *http.Request) {
	_, version, cfg, err := a.readOnlineSourceConfig()
	if err != nil {
		writeErr(w, r, http.StatusServiceUnavailable, err)
		return
	}
	sources := make([]adminOnlineSourceDTO, 0, len(cfg.OnlineSources))
	for _, source := range cfg.OnlineSources {
		dto, err := a.onlineSourceDTO(source)
		if err != nil {
			writeErr(w, r, http.StatusServiceUnavailable, errors.New("读取在线源 Cookie 状态失败"))
			return
		}
		sources = append(sources, dto)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, adminOnlineSourceListDTO{
		Version: version,
		Sources: sources,
	})
}

func (a *AdminServer) handleUpsertOnlineSource(w http.ResponseWriter, r *http.Request) {
	var body upsertOnlineSourceReq
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	item, _, err := a.validateOnlineSourceDraft(config.OnlineSource{
		ID:             strings.TrimSpace(body.ID),
		Name:           strings.TrimSpace(body.Name),
		Script:         strings.TrimSpace(body.Script),
		SourceURL:      strings.TrimSpace(body.SourceURL),
		Enabled:        body.Enabled,
		PythonPath:     strings.TrimSpace(body.PythonPath),
		ProxyURL:       strings.TrimSpace(body.ProxyURL),
		TimeoutSeconds: body.TimeoutSeconds,
		Config:         body.Config,
	})
	if err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	result, err := a.writeOnlineSourceConfig(item, body.Version)
	if err != nil {
		a.writeOnlineSourceWriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"version":         result.Version,
		"restartRequired": true,
	})
}

func (a *AdminServer) handleSetOnlineSourceEnabled(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	var body setOnlineSourceEnabledReq
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	data, _, cfg, err := a.readOnlineSourceConfig()
	if err != nil {
		writeErr(w, r, http.StatusServiceUnavailable, err)
		return
	}
	var current *config.OnlineSource
	for index := range cfg.OnlineSources {
		if strings.TrimSpace(cfg.OnlineSources[index].ID) == id {
			value := cfg.OnlineSources[index]
			current = &value
			break
		}
	}
	if current == nil {
		http.Error(w, "在线源不存在", http.StatusNotFound)
		return
	}
	current.Enabled = &body.Enabled
	if body.Enabled {
		if _, _, err := a.validateOnlineSourceDraft(*current); err != nil {
			writeErr(w, r, http.StatusBadRequest, err)
			return
		}
	}
	next, err := config.UpsertOnlineSourceYAML(data, *current)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err)
		return
	}
	result, err := a.ConfigManager.ReplaceYAML(next, body.Version)
	if err != nil {
		a.writeOnlineSourceWriteError(w, r, err)
		return
	}
	if !body.Enabled {
		a.OnlineSources.Remove(id)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"version":         result.Version,
		"restartRequired": body.Enabled,
	})
}

func (a *AdminServer) handleDeleteOnlineSource(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	var body deleteOnlineSourceReq
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	data, _, cfg, err := a.readOnlineSourceConfig()
	if err != nil {
		writeErr(w, r, http.StatusServiceUnavailable, err)
		return
	}
	var target *config.OnlineSource
	for index := range cfg.OnlineSources {
		if strings.TrimSpace(cfg.OnlineSources[index].ID) == id {
			value := cfg.OnlineSources[index]
			target = &value
			break
		}
	}
	if target == nil {
		http.Error(w, "在线源不存在", http.StatusNotFound)
		return
	}
	next, found, err := config.DeleteOnlineSourceYAML(data, id)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err)
		return
	}
	if !found {
		http.Error(w, "在线源不存在", http.StatusNotFound)
		return
	}
	result, err := a.ConfigManager.ReplaceYAML(next, body.Version)
	if err != nil {
		a.writeOnlineSourceWriteError(w, r, err)
		return
	}
	a.OnlineSources.Remove(id)
	response := map[string]any{
		"ok":              true,
		"version":         result.Version,
		"restartRequired": false,
	}
	if body.DeleteScript {
		if err := a.removeImportedOnlineSourceScript(target.Script); err != nil {
			response["warning"] = err.Error()
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (a *AdminServer) handleTestOnlineSource(w http.ResponseWriter, r *http.Request) {
	var body upsertOnlineSourceReq
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	enabled := true
	item := config.OnlineSource{
		ID:             strings.TrimSpace(body.ID),
		Name:           strings.TrimSpace(body.Name),
		Script:         strings.TrimSpace(body.Script),
		SourceURL:      strings.TrimSpace(body.SourceURL),
		Enabled:        &enabled,
		PythonPath:     strings.TrimSpace(body.PythonPath),
		ProxyURL:       strings.TrimSpace(body.ProxyURL),
		TimeoutSeconds: body.TimeoutSeconds,
		Config:         body.Config,
	}
	_, def, err := a.validateOnlineSourceDraft(item)
	start := time.Now()
	result := onlineSourceTestResult{Categories: []onlineSourceCategory{}}
	if err != nil {
		result.Error = err.Error()
		result.DurationMS = time.Since(start).Milliseconds()
		writeJSON(w, http.StatusOK, result)
		return
	}
	source, err := onlinesource.NewSource(def, a.onlineSourceTempRoot())
	if err != nil {
		result.Error = err.Error()
		result.DurationMS = time.Since(start).Milliseconds()
		writeJSON(w, http.StatusOK, result)
		return
	}
	source.SetCookieStore(a.CookieStore)
	raw, err := source.Call(r.Context(), "home", nil)
	result.DurationMS = time.Since(start).Milliseconds()
	if err != nil {
		result.Error = err.Error()
		writeJSON(w, http.StatusOK, result)
		return
	}
	var payload struct {
		Categories []onlineSourceCategory `json:"categories"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		result.Error = "home 返回格式异常: " + err.Error()
		writeJSON(w, http.StatusOK, result)
		return
	}
	result.OK = true
	result.Name = def.Name
	result.Protocol = onlinesource.ProtocolV1
	result.Categories = payload.Categories
	if result.Categories == nil {
		result.Categories = []onlineSourceCategory{}
	}
	result.Raw = truncateText(string(raw), 4000)
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleImportOnlineSourceFile(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxOnlineSourceScriptBytes+1024*1024)
	if err := r.ParseMultipartForm(maxOnlineSourceScriptBytes + 1024*1024); err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, r, http.StatusBadRequest, errors.New("file is required"))
		return
	}
	defer file.Close()
	name := "source.py"
	if header != nil && strings.TrimSpace(header.Filename) != "" {
		name = header.Filename
	}
	if _, err := safeOnlineSourceScriptFileName(name); err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	data, meta, err := readOnlineSourceScript(file, maxOnlineSourceScriptBytes)
	if err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	absolute, err := a.saveOnlineSourceScript(r.Context(), name, bytes.NewReader(data), maxOnlineSourceScriptBytes)
	if err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"scriptPath":   a.onlineSourceScriptReference(absolute),
		"absolutePath": absolute,
		"name":         meta.Name,
		"protocol":     meta.Protocol,
	})
}

func (a *AdminServer) handleImportOnlineSourceURL(w http.ResponseWriter, r *http.Request) {
	var body importOnlineSourceURLReq
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	rawURL := strings.TrimSpace(body.URL)
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		writeErr(w, r, http.StatusBadRequest, errors.New("脚本链接格式无效"))
		return
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		writeErr(w, r, http.StatusBadRequest, errors.New("脚本链接仅支持 http:// 或 https://"))
		return
	}
	downloadURL := crawlerScriptDownloadURL(u)
	client := a.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, downloadURL.String(), nil)
	if err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	req.Header.Set("User-Agent", "video-site-online-source-import/1.0")
	resp, err := client.Do(req)
	if err != nil {
		writeErr(w, r, http.StatusBadGateway, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		writeErr(w, r, http.StatusBadGateway, fmt.Errorf("下载脚本失败: HTTP %d", resp.StatusCode))
		return
	}
	if resp.ContentLength > maxOnlineSourceScriptBytes {
		writeErr(w, r, http.StatusBadRequest, fmt.Errorf("脚本文件不能超过 %d KiB", maxOnlineSourceScriptBytes/1024))
		return
	}
	name := strings.TrimSpace(body.FileName)
	if name == "" {
		name = path.Base(downloadURL.Path)
	}
	if name == "." || name == "/" || name == "" {
		name = "source.py"
	}
	if _, err := safeOnlineSourceScriptFileName(name); err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	data, meta, err := readOnlineSourceScript(resp.Body, maxOnlineSourceScriptBytes)
	if err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	absolute, err := a.saveOnlineSourceScript(r.Context(), name, bytes.NewReader(data), maxOnlineSourceScriptBytes)
	if err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"scriptPath":   a.onlineSourceScriptReference(absolute),
		"absolutePath": absolute,
		"sourceUrl":    rawURL,
		"name":         meta.Name,
		"protocol":     meta.Protocol,
	})
}

func (a *AdminServer) readOnlineSourceConfig() ([]byte, string, *config.Config, error) {
	if a == nil || a.ConfigManager == nil {
		return nil, "", nil, errors.New("configuration manager is unavailable")
	}
	data, version, err := a.ConfigManager.ReadYAML()
	if err != nil {
		return nil, "", nil, err
	}
	cfg, err := config.Parse(data)
	if err != nil {
		return nil, "", nil, err
	}
	return data, version, cfg, nil
}

func (a *AdminServer) validateOnlineSourceDraft(raw config.OnlineSource) (config.OnlineSource, onlinesource.Definition, error) {
	raw.ID = strings.TrimSpace(raw.ID)
	raw.Name = strings.TrimSpace(raw.Name)
	raw.Script = strings.TrimSpace(raw.Script)
	raw.SourceURL = strings.TrimSpace(raw.SourceURL)
	raw.PythonPath = strings.TrimSpace(raw.PythonPath)
	raw.ProxyURL = strings.TrimSpace(raw.ProxyURL)
	if raw.TimeoutSeconds < 0 || raw.TimeoutSeconds > int(onlinesource.MaxTimeout/time.Second) {
		return raw, onlinesource.Definition{}, fmt.Errorf("超时时间必须在 1-%d 秒之间", int(onlinesource.MaxTimeout/time.Second))
	}
	validation := raw
	enabled := true
	validation.Enabled = &enabled
	def, err := validation.Normalize(a.ConfigManager.BaseDir())
	if err != nil {
		return raw, onlinesource.Definition{}, err
	}
	return raw, def, nil
}

func (a *AdminServer) writeOnlineSourceConfig(item config.OnlineSource, expectedVersion string) (config.SaveResult, error) {
	data, _, cfg, err := a.readOnlineSourceConfig()
	if err != nil {
		return config.SaveResult{}, err
	}
	if item.Enabled == nil {
		item.Enabled = new(bool)
		for _, current := range cfg.OnlineSources {
			if strings.TrimSpace(current.ID) == item.ID {
				// Preserve omitted enabled on legacy sources as well.
				item.Enabled = current.Enabled
				break
			}
		}
	}
	next, err := config.UpsertOnlineSourceYAML(data, item)
	if err != nil {
		return config.SaveResult{}, err
	}
	return a.ConfigManager.ReplaceYAML(next, expectedVersion)
}

func (a *AdminServer) writeOnlineSourceWriteError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, config.ErrVersionConflict):
		writeErr(w, r, http.StatusConflict, err)
	default:
		writeErr(w, r, http.StatusBadRequest, err)
	}
}

func (a *AdminServer) onlineSourceDTO(raw config.OnlineSource) (adminOnlineSourceDTO, error) {
	enabled := raw.Enabled == nil || *raw.Enabled
	dto := adminOnlineSourceDTO{
		ID:             strings.TrimSpace(raw.ID),
		Name:           strings.TrimSpace(raw.Name),
		Script:         strings.TrimSpace(raw.Script),
		SourceURL:      strings.TrimSpace(raw.SourceURL),
		Enabled:        enabled,
		PythonPath:     strings.TrimSpace(raw.PythonPath),
		ProxyURL:       strings.TrimSpace(raw.ProxyURL),
		TimeoutSeconds: raw.TimeoutSeconds,
		Config:         raw.Config,
		Status:         "configured",
		StatusText:     "已配置",
	}
	if dto.Config == nil {
		dto.Config = map[string]any{}
	}
	if dto.TimeoutSeconds <= 0 {
		dto.TimeoutSeconds = int(onlinesource.DefaultTimeout / time.Second)
	}
	def, normalizeErr := raw.Normalize(a.ConfigManager.BaseDir())
	if normalizeErr != nil && !onlinesource.ErrDisabled(normalizeErr) {
		dto.Status = "error"
		dto.StatusText = "配置错误"
		dto.LastError = normalizeErr.Error()
		return dto, nil
	}
	cookieStatus, err := a.onlineSourceCookieStatus(raw)
	if err != nil {
		return adminOnlineSourceDTO{}, err
	}
	dto.Cookie = cookieStatus
	if !enabled {
		dto.Status = "disabled"
		dto.StatusText = "已停用"
		return dto, nil
	}
	if dto.Name == "" {
		dto.Name = def.Name
	}
	if a.OnlineSources == nil {
		return dto, nil
	}
	source, ok := a.OnlineSources.Get(dto.ID)
	if !ok || !onlineSourceDefinitionMatches(def, source.Definition()) {
		dto.Status = "pending_restart"
		dto.StatusText = "待重启"
		return dto, nil
	}
	dto.Status = "loaded"
	dto.StatusText = "已加载"
	return dto, nil
}

func onlineSourceDefinitionMatches(want, got onlinesource.Definition) bool {
	return want.Name == got.Name &&
		want.ScriptPath == got.ScriptPath &&
		want.ProxyURL == got.ProxyURL &&
		want.Config == got.Config &&
		want.Credentials == got.Credentials &&
		want.Timeout == got.Timeout &&
		normalizePythonPath(want.PythonPath) == normalizePythonPath(got.PythonPath)
}

func normalizePythonPath(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "python3"
	}
	return value
}

func readOnlineSourceScript(r io.Reader, maxBytes int64) ([]byte, onlinesource.Metadata, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, onlinesource.Metadata{}, err
	}
	if len(data) == 0 {
		return nil, onlinesource.Metadata{}, errors.New("脚本文件为空")
	}
	if int64(len(data)) > maxBytes {
		return nil, onlinesource.Metadata{}, fmt.Errorf("脚本文件不能超过 %d KiB", maxBytes/1024)
	}
	meta, err := onlinesource.ExtractMetadata(string(data))
	if err != nil {
		return nil, onlinesource.Metadata{}, fmt.Errorf("脚本元信息无效: %w", err)
	}
	return data, meta, nil
}

func (a *AdminServer) saveOnlineSourceScript(ctx context.Context, name string, r io.Reader, maxBytes int64) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	fileName, err := safeOnlineSourceScriptFileName(name)
	if err != nil {
		return "", err
	}
	root, err := a.onlineSourceScriptImportDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	dst := filepath.Join(root, fileName)
	dstAbs, err := filepath.Abs(dst)
	if err != nil {
		return "", err
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if dstAbs != rootAbs && !strings.HasPrefix(dstAbs, rootAbs+string(os.PathSeparator)) {
		return "", errors.New("invalid online source script path")
	}
	tmp := dstAbs + ".part"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "", err
	}
	written, copyErr := io.Copy(out, io.LimitReader(r, maxBytes+1))
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return "", closeErr
	}
	if written <= 0 {
		_ = os.Remove(tmp)
		return "", errors.New("脚本文件为空")
	}
	if written > maxBytes {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("脚本文件不能超过 %d KiB", maxBytes/1024)
	}
	persistence.RLock()
	defer persistence.RUnlock()
	if err := os.Rename(tmp, dstAbs); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return dstAbs, nil
}

func (a *AdminServer) removeImportedOnlineSourceScript(script string) error {
	absolute, err := a.resolveOnlineSourceScriptPath(script)
	if err != nil {
		return err
	}
	root, err := a.onlineSourceScriptImportDir()
	if err != nil {
		return err
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	if absolute != rootAbs && !strings.HasPrefix(absolute, rootAbs+string(os.PathSeparator)) {
		return errors.New("脚本不在导入目录中，未删除")
	}
	if err := os.Remove(absolute); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (a *AdminServer) resolveOnlineSourceScriptPath(script string) (string, error) {
	script = strings.TrimSpace(script)
	if script == "" {
		return "", errors.New("脚本路径为空")
	}
	if !filepath.IsAbs(script) {
		baseDir := ""
		if a.ConfigManager != nil {
			baseDir = a.ConfigManager.BaseDir()
		}
		script = filepath.Join(baseDir, script)
	}
	return filepath.Abs(filepath.Clean(script))
}

func (a *AdminServer) onlineSourceScriptReference(absolute string) string {
	baseDir := ""
	if a.ConfigManager != nil {
		baseDir = a.ConfigManager.BaseDir()
	}
	if baseDir != "" {
		if relative, err := filepath.Rel(baseDir, absolute); err == nil && relative != "." && !strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
			return filepath.ToSlash(relative)
		}
	}
	return absolute
}

func (a *AdminServer) onlineSourceScriptImportDir() (string, error) {
	root := strings.TrimSpace(a.OnlineSourceDir)
	if root == "" {
		base := strings.TrimSpace(a.LocalPreviewDir)
		if base == "" {
			base = filepath.Join(".", "data", "previews")
		}
		root = filepath.Join(filepath.Dir(base), "online-sources")
	}
	return filepath.Abs(root)
}

func (a *AdminServer) onlineSourceTempRoot() string {
	if strings.TrimSpace(a.OnlineSourceTempRoot) != "" {
		return strings.TrimSpace(a.OnlineSourceTempRoot)
	}
	if a.ConfigManager != nil && a.ConfigManager.BaseDir() != "" {
		return a.ConfigManager.BaseDir()
	}
	return os.TempDir()
}

func safeOnlineSourceScriptFileName(raw string) (string, error) {
	name := strings.TrimSpace(filepath.Base(raw))
	if name == "" || name == "." || name == string(os.PathSeparator) {
		name = "source.py"
	}
	if strings.ToLower(filepath.Ext(name)) != ".py" {
		return "", errors.New("目前只支持导入 .py 在线源脚本")
	}
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	var b strings.Builder
	for _, r := range stem {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	cleanStem := strings.Trim(b.String(), "._-")
	if cleanStem == "" {
		cleanStem = "source"
	}
	return cleanStem + ".py", nil
}

func truncateText(value string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max]) + "..."
}
