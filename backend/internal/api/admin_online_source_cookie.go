package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/nianzhibai/91/backend/internal/config"
	"github.com/nianzhibai/91/backend/internal/onlinesource"
)

const maxOnlineSourceCookieRequestBytes = onlinesource.MaxCookieBytes + 1024

type setOnlineSourceCookieReq struct {
	Cookie string `json:"cookie"`
}

type onlineSourceCookieValidationDTO struct {
	OK     bool                      `json:"ok"`
	Error  string                    `json:"error,omitempty"`
	Status onlinesource.CookieStatus `json:"status"`
}

func (a *AdminServer) handleGetOnlineSourceCookie(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if !a.requireCookieSource(w, r, id) {
		return
	}
	status, err := a.CookieStore.Status(id)
	if err != nil {
		http.Error(w, "在线源 Cookie 状态不可用", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (a *AdminServer) handleSetOnlineSourceCookie(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if !a.requireCookieSource(w, r, id) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxOnlineSourceCookieRequestBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var body setOnlineSourceCookieReq
	if err := decoder.Decode(&body); err != nil {
		http.Error(w, "Cookie 请求格式无效或超过大小限制", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		http.Error(w, "Cookie 请求必须只包含一个 JSON 对象", http.StatusBadRequest)
		return
	}
	status, err := a.CookieStore.Set(id, body.Cookie)
	if err != nil {
		http.Error(w, "在线源 Cookie 保存失败", http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (a *AdminServer) handleClearOnlineSourceCookie(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if !a.requireCookieSource(w, r, id) {
		return
	}
	status, err := a.CookieStore.Clear(id)
	if err != nil {
		http.Error(w, "在线源 Cookie 清除失败", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (a *AdminServer) handleValidateOnlineSourceCookie(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if !a.requireCookieSource(w, r, id) {
		return
	}
	_, revision, status, err := a.CookieStore.BeginValidation(id)
	if err != nil {
		http.Error(w, "在线源 Cookie 状态不可用", http.StatusInternalServerError)
		return
	}
	if !status.Configured {
		writeJSON(w, http.StatusOK, onlineSourceCookieValidationDTO{
			Error:  "请先保存 Cookie 后再验证",
			Status: status,
		})
		return
	}
	source, mounted := a.OnlineSources.Get(id)
	if !mounted || source.Definition().Credentials != onlinesource.CookieCredential {
		writeJSON(w, http.StatusOK, onlineSourceCookieValidationDTO{
			Error:  "在线源未加载，请启用并重启后再验证",
			Status: status,
		})
		return
	}

	raw, callErr := source.Call(r.Context(), "search", map[string]any{
		"wd":   "__91_login_check__",
		"page": 1,
	})
	valid := callErr == nil && validOnlineSourceListResponse(raw)
	updatedStatus, applied, err := a.CookieStore.CompleteValidation(id, revision, valid)
	if err != nil {
		http.Error(w, "在线源 Cookie 验证状态保存失败", http.StatusInternalServerError)
		return
	}
	if !applied {
		writeJSON(w, http.StatusOK, onlineSourceCookieValidationDTO{
			Error:  "Cookie 已变更，本次验证结果已丢弃",
			Status: updatedStatus,
		})
		return
	}
	result := onlineSourceCookieValidationDTO{OK: valid, Status: updatedStatus}
	if !valid {
		result.Error = "验证未通过，请检查站点可用性或 Cookie"
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) requireCookieSource(w http.ResponseWriter, r *http.Request, id string) bool {
	if a == nil || a.CookieStore == nil || a.ConfigManager == nil {
		http.Error(w, "在线源 Cookie 管理不可用", http.StatusServiceUnavailable)
		return false
	}
	capable, err := a.configuredSourceSupportsCookie(id)
	if err != nil {
		http.Error(w, "在线源 Cookie 管理不可用", http.StatusServiceUnavailable)
		return false
	}
	if !capable {
		http.NotFound(w, r)
		return false
	}
	return true
}

func (a *AdminServer) configuredSourceSupportsCookie(id string) (bool, error) {
	_, _, cfg, err := a.readOnlineSourceConfig()
	if err != nil {
		return false, err
	}
	for _, raw := range cfg.OnlineSources {
		if strings.TrimSpace(raw.ID) != id {
			continue
		}
		metadata, err := a.onlineSourceMetadata(raw)
		if err != nil {
			return false, nil
		}
		if metadata.Credentials != onlinesource.CookieCredential {
			return false, nil
		}
		_, err = a.CookieStore.Status(id)
		return err == nil, err
	}
	return false, nil
}

func (a *AdminServer) onlineSourceCookieStatus(raw config.OnlineSource) (*onlinesource.CookieStatus, error) {
	metadata, err := a.onlineSourceMetadata(raw)
	if err != nil || metadata.Credentials != onlinesource.CookieCredential {
		return nil, nil
	}
	if a.CookieStore == nil {
		return nil, errors.New("在线源凭据存储不可用")
	}
	status, err := a.CookieStore.Status(strings.TrimSpace(raw.ID))
	if err != nil {
		return nil, err
	}
	return &status, nil
}

func (a *AdminServer) onlineSourceMetadata(raw config.OnlineSource) (onlinesource.Metadata, error) {
	if a == nil || a.ConfigManager == nil {
		return onlinesource.Metadata{}, errors.New("configuration manager is unavailable")
	}
	script := strings.TrimSpace(raw.Script)
	if script == "" {
		return onlinesource.Metadata{}, errors.New("在线源脚本路径为空")
	}
	if !filepath.IsAbs(script) {
		script = filepath.Join(a.ConfigManager.BaseDir(), script)
	}
	return onlinesource.ReadMetadata(script)
}

func validOnlineSourceListResponse(raw json.RawMessage) bool {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return false
	}
	itemsRaw, ok := object["items"]
	if !ok || strings.TrimSpace(string(itemsRaw)) == "null" {
		return false
	}
	var items []json.RawMessage
	if json.Unmarshal(itemsRaw, &items) != nil || items == nil {
		return false
	}
	for _, rawItem := range items {
		var item map[string]json.RawMessage
		if json.Unmarshal(rawItem, &item) != nil || item == nil {
			return false
		}
		var id, title string
		if json.Unmarshal(item["id"], &id) != nil || json.Unmarshal(item["title"], &title) != nil {
			return false
		}
	}
	var list OnlineListDTO
	return json.Unmarshal(raw, &list) == nil
}

func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
}
