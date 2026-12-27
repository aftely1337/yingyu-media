package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/nianzhibai/91/backend/internal/auth"
	"github.com/nianzhibai/91/backend/internal/catalog"
	"github.com/nianzhibai/91/backend/internal/httpapi"
	"github.com/nianzhibai/91/backend/internal/updatechannel"
)

type updateCheckDTO struct {
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	HasUpdate      bool   `json:"hasUpdate"`
	ReleaseURL     string `json:"releaseUrl,omitempty"`
	ReleaseNotes   string `json:"releaseNotes,omitempty"`
	CheckedAt      string `json:"checkedAt"`
}

type loginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type setupReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (a *AdminServer) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	required, err := a.Catalog.AdminSetupRequired(r.Context())
	if err != nil {
		writeServiceUnavailable(w, r, "check administrator setup", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"required": required})
}

func (a *AdminServer) handleSetup(w http.ResponseWriter, r *http.Request) {
	required, err := a.Catalog.AdminSetupRequired(r.Context())
	if err != nil {
		writeServiceUnavailable(w, r, "check administrator setup", err)
		return
	}
	if !required {
		httpapi.Error(w, "setup already completed", http.StatusConflict)
		return
	}
	if a.Auth == nil {
		httpapi.Error(w, "setup is not available", http.StatusInternalServerError)
		return
	}
	var body setupReq
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	username := strings.TrimSpace(body.Username)
	password := body.Password
	if username == "" {
		httpapi.Error(w, "username is required", http.StatusBadRequest)
		return
	}
	if err := auth.ValidateNewPassword(password); err != nil {
		httpapi.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	hashed, err := auth.HashPassword(password)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err)
		return
	}
	if err := a.Catalog.InitializeAdmin(r.Context(), username, hashed); err != nil {
		if writeOwnerError(w, err) {
			return
		}
		if errors.Is(err, catalog.ErrAdminAlreadyInitialized) {
			httpapi.Error(w, "setup already completed", http.StatusConflict)
			return
		}
		writeServiceUnavailable(w, r, "initialize administrator", err)
		return
	}
	role, err := a.Auth.UserLogin(w, r, username, password)
	if err != nil {
		if errors.Is(err, auth.ErrLoginIPBanned) {
			httpapi.Error(w, "ip banned", http.StatusForbidden)
			return
		}
		writeServiceUnavailable(w, r, "login after administrator setup", err)
		return
	}
	if role != "admin" {
		httpapi.Error(w, "setup completed but login failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *AdminServer) handleLogin(w http.ResponseWriter, r *http.Request) {
	required, err := a.Catalog.AdminSetupRequired(r.Context())
	if err != nil {
		writeServiceUnavailable(w, r, "check administrator setup", err)
		return
	}
	if required {
		httpapi.Error(w, "请先完成管理员初始化", http.StatusPreconditionRequired)
		return
	}
	var body loginReq
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}

	role, err := a.Auth.UserLogin(w, r, body.Username, body.Password)
	if err != nil {
		if errors.Is(err, auth.ErrLoginIPBanned) {
			httpapi.Error(w, "登录尝试次数过多，请稍后再试", http.StatusForbidden)
			return
		}
		if errors.Is(err, auth.ErrUserBanned) {
			httpapi.Error(w, "用户名或密码错误", http.StatusBadRequest)
			return
		}
		writeServiceUnavailable(w, r, "login", err)
		return
	}
	if role == "" {
		httpapi.Error(w, "用户名或密码错误", http.StatusBadRequest)
		return
	}
	response := map[string]any{"ok": true, "role": role}
	if u, err := a.Catalog.GetUserByUsername(r.Context(), body.Username); err == nil {
		response["userId"] = u.ID
		response["username"] = u.Username
	}
	if role == "admin" && a.ConfigManager != nil {
		response["telegramEnabled"] = a.ConfigManager.LiveSettings().TelegramEnabled
	}
	writeJSON(w, http.StatusOK, response)
}

func (a *AdminServer) handleLogout(w http.ResponseWriter, r *http.Request) {
	a.Auth.Logout(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *AdminServer) handleMe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if a.Auth == nil {
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
		return
	}
	ok, userID, err := a.Auth.ValidateRequest(w, r)
	if err != nil {
		writeServiceUnavailable(w, r, "validate current session", err)
		return
	}
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
		return
	}

	u, err := a.Catalog.GetUserByID(r.Context(), userID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && u.Banned) {
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
		return
	}
	if err != nil {
		writeServiceUnavailable(w, r, "load current user", err)
		return
	}
	response := map[string]any{"authenticated": true, "role": u.Role, "userId": u.ID, "username": u.Username}
	if u.Role == "admin" && a.ConfigManager != nil {
		response["telegramEnabled"] = a.ConfigManager.LiveSettings().TelegramEnabled
	}
	writeJSON(w, http.StatusOK, response)
}

func (a *AdminServer) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	info, err := a.checkUpdate(r.Context())
	if err != nil {
		writeErr(w, r, http.StatusBadGateway, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, info)
}

func (a *AdminServer) checkUpdate(ctx context.Context) (updateCheckDTO, error) {
	current := a.installedVersion()
	if current == "" {
		current = "unknown"
	}
	release, err := updatechannel.Check(ctx)
	return updateCheckDTO{
		CurrentVersion: current,
		LatestVersion:  release.Version,
		HasUpdate:      release.Newer(current),
		ReleaseNotes:   release.Notes,
		CheckedAt:      time.Now().Format(time.RFC3339),
	}, err
}

func (a *AdminServer) installedVersion() string {
	if version := strings.TrimSpace(a.ImageVersion); version != "" {
		return version
	}
	path := strings.TrimSpace(a.VersionFilePath)
	if path == "" {
		path = ".version"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if len(lines) == 0 {
		return ""
	}
	return strings.TrimSpace(lines[0])
}
