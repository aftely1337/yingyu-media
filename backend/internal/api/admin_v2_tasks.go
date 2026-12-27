package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/nianzhibai/91/backend/internal/auth"
	"github.com/nianzhibai/91/backend/internal/catalog"
	"github.com/nianzhibai/91/backend/internal/mediaimport"
)

type adminV2OnlineTaskInput struct {
	SourceID  string           `json:"sourceId"`
	ID        string           `json:"id"`
	ItemID    string           `json:"itemId"`
	Title     string           `json:"title"`
	Tags      []string         `json:"tags"`
	OriginURL string           `json:"originUrl"`
	Author    *OnlineAuthorDTO `json:"author,omitempty"`
}

// v2TaskAvailable keeps the V2 task center and destination management closed in
// isolated preview even though the whole /admin/api/v2 prefix is allowlisted.
// Normal mode uses the same admin-gated queue as the legacy upload page.
func (a *AdminServer) v2TaskAvailable(w http.ResponseWriter, r *http.Request) bool {
	if a == nil || a.GetIsolatedPreview == nil {
		return true
	}
	if a.GetIsolatedPreview() {
		writeErr(w, r, http.StatusForbidden, errors.New("download tasks are disabled in isolated preview"))
		return false
	}
	return true
}

func (a *AdminServer) v2TaskService(w http.ResponseWriter, r *http.Request) bool {
	if !a.v2TaskAvailable(w, r) {
		return false
	}
	if a.RemoteUploads == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("remote upload is not configured"))
		return false
	}
	return true
}

func (a *AdminServer) mapV2Task(ctx context.Context, job *catalog.RemoteUploadJob) RemoteUploadJobDTO {
	dto := mapRemoteUploadJob(job)
	if job != nil && job.MediaActor > 0 && !job.MediaPublish && job.State == catalog.RemoteUploadCompleted {
		dto.Stage = "library_local"
	}
	if actor, ok := auth.UserIDFromContext(ctx); ok && job != nil && job.MediaActor == actor && job.MediaPublish && job.Stage == "library_pending" {
		dto.CanIngest = true
	}
	if job == nil || (job.SourceKind != "online" && !job.MediaPublish) || job.State != catalog.RemoteUploadCompleted {
		return dto
	}
	if job.MediaPublish && job.Stage == "library_ready" {
		service, ok := a.RemoteUploads.(interface {
			DownloadReady(context.Context, *catalog.RemoteUploadJob) bool
		})
		if !ok || !service.DownloadReady(ctx, job) {
			dto.Stage = "library_reauthorize"
		}
	}
	if dto.Stage == "library_reauthorize" {
		actor, ok := auth.UserIDFromContext(ctx)
		dto.CanReauthorize = ok && actor > 0 && actor == job.MediaActor && strings.Count(job.MediaIdentity, ":") == 2
	}
	// Completed online and shared copies are only linked when the same visibility and file
	// admission checks used by the storefront accept the local target.
	if a.ResolveTaskHref == nil {
		dto.CompletedVideoID = ""
		dto.VideoHref = ""
		return dto
	}
	href, ok := a.ResolveTaskHref(ctx, job.CompletedVideoID)
	if !ok {
		dto.CompletedVideoID = ""
		dto.VideoHref = ""
		return dto
	}
	dto.VideoHref = href
	return dto
}

func (a *AdminServer) handleAdminV2TaskHistory(w http.ResponseWriter, r *http.Request) {
	if !a.v2TaskAvailable(w, r) {
		return
	}
	if a.Catalog == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("download history is not configured"))
		return
	}
	values := r.URL.Query()
	query := catalog.RemoteUploadQuery{
		Limit:  20,
		State:  strings.TrimSpace(values.Get("state")),
		Search: strings.TrimSpace(values.Get("q")),
	}
	if raw := values.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 100 {
			writeErr(w, r, http.StatusBadRequest, errors.New("invalid download history limit"))
			return
		}
		query.Limit = limit
	}
	if raw := values.Get("before"); raw != "" {
		before, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || before <= 0 {
			writeErr(w, r, http.StatusBadRequest, errors.New("invalid download history cursor"))
			return
		}
		query.Before = before
	}
	switch query.State {
	case "", "active", "completed", "failed", "canceled", "retryable", "retry_wait":
	default:
		writeErr(w, r, http.StatusBadRequest, errors.New("invalid download history state"))
		return
	}
	if len(query.Search) > 512 {
		writeErr(w, r, http.StatusBadRequest, errors.New("download history search is too long"))
		return
	}
	page, err := a.Catalog.QueryRemoteUploadJobs(r.Context(), query)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, errors.New("failed to query download history"))
		return
	}
	out := RemoteUploadHistoryDTO{
		Items:   make([]RemoteUploadJobDTO, 0, len(page.Jobs)),
		Total:   page.Total,
		Summary: page.Summary,
	}
	for _, job := range page.Jobs {
		out.Items = append(out.Items, a.mapV2Task(r.Context(), job))
	}
	if page.NextCursor != 0 {
		out.NextCursor = strconv.FormatInt(page.NextCursor, 10)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func (a *AdminServer) handleAdminV2Task(w http.ResponseWriter, r *http.Request) {
	if !a.v2TaskService(w, r) {
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "jobId"))
	if id == "" {
		writeErr(w, r, http.StatusBadRequest, errors.New("remote upload job id is required"))
		return
	}
	job, err := a.RemoteUploads.Get(r.Context(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, r, http.StatusNotFound, errors.New("remote upload job not found"))
		} else {
			writeErr(w, r, http.StatusInternalServerError, errors.New("failed to load remote upload job"))
		}
		return
	}
	if job == nil || (job.SourceKind != "http" && job.SourceKind != "online") {
		writeErr(w, r, http.StatusNotFound, errors.New("remote upload job not found"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, a.mapV2Task(r.Context(), job))
}

func (a *AdminServer) handleAdminV2CancelTask(w http.ResponseWriter, r *http.Request) {
	if !a.v2TaskService(w, r) {
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "jobId"))
	if id == "" {
		writeErr(w, r, http.StatusBadRequest, errors.New("remote upload job id is required"))
		return
	}
	if a.Catalog != nil {
		existing, err := a.Catalog.GetRemoteUploadJob(r.Context(), id)
		if err != nil || existing == nil || (existing.SourceKind != "http" && existing.SourceKind != "online") {
			writeErr(w, r, http.StatusNotFound, errors.New("remote upload job not found"))
			return
		}
	}
	job, err := a.RemoteUploads.Cancel(r.Context(), id)
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeErr(w, r, http.StatusNotFound, errors.New("remote upload job not found"))
		case errors.Is(err, catalog.ErrRemoteUploadTerminal):
			writeErr(w, r, http.StatusConflict, err)
		default:
			writeErr(w, r, http.StatusInternalServerError, errors.New("failed to cancel remote upload job"))
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, a.mapV2Task(r.Context(), job))
}

func (a *AdminServer) handleAdminV2RetryTask(w http.ResponseWriter, r *http.Request) {
	if !a.v2TaskService(w, r) {
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "jobId"))
	if id == "" {
		writeErr(w, r, http.StatusBadRequest, errors.New("remote upload job id is required"))
		return
	}
	if a.Catalog != nil {
		existing, err := a.Catalog.GetRemoteUploadJob(r.Context(), id)
		if err != nil || existing == nil || existing.SourceKind != "online" {
			writeErr(w, r, http.StatusNotFound, errors.New("remote upload job not found"))
			return
		}
	}
	job, err := a.RemoteUploads.Retry(r.Context(), id)
	if err != nil {
		status := http.StatusInternalServerError
		switch {
		case errors.Is(err, sql.ErrNoRows):
			status = http.StatusNotFound
		case errors.Is(err, catalog.ErrRemoteUploadRetryUnavailable),
			errors.Is(err, catalog.ErrRemoteUploadInvalidTransition),
			errors.Is(err, catalog.ErrRemoteUploadTerminal),
			errors.Is(err, catalog.ErrOnlineDownloadExists),
			mediaimport.IsValidationError(err):
			status = http.StatusConflict
		}
		writeErr(w, r, status, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusAccepted, a.mapV2Task(r.Context(), job))
}

func (a *AdminServer) canonicalV2TaskTags(ctx context.Context, values []string) ([]string, error) {
	tags := parseUploadTags(values)
	if len(tags) == 0 {
		return tags, nil
	}
	if a.Catalog == nil {
		return nil, errors.New("catalog is not configured")
	}
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		label, ok, err := a.Catalog.LookupUserSelectableTagLabel(ctx, tag)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, uploadTagValidationError{errors.New("unknown upload tag: " + tag)}
		}
		out = append(out, label)
	}
	return out, nil
}

func (a *AdminServer) handleAdminV2CreateOnlineTask(w http.ResponseWriter, r *http.Request) {
	if !a.v2TaskService(w, r) {
		return
	}
	if a.OnlineSources == nil || a.OnlineSources.Len() == 0 {
		writeErr(w, r, http.StatusNotFound, errors.New("没有配置在线源"))
		return
	}
	var body adminV2OnlineTaskInput
	if err := decodeRemoteUploadJSON(w, r, &body); err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	sourceID := strings.TrimSpace(body.SourceID)
	source, ok := a.OnlineSources.Get(sourceID)
	if !ok {
		writeErr(w, r, http.StatusNotFound, errors.New("在线源不存在"))
		return
	}
	episodeID := strings.TrimSpace(body.ID)
	itemID := strings.TrimSpace(body.ItemID)
	if !validOnlineMetadataText(episodeID, 512) || !validOnlineMetadataText(itemID, 512) {
		writeErr(w, r, http.StatusBadRequest, errors.New("在线源条目或分集 ID 无效"))
		return
	}
	originURL := strings.TrimSpace(body.OriginURL)
	if originURL != "" {
		parsed, err := url.Parse(originURL)
		if err != nil || !validOnlineMetadataText(originURL, 2048) ||
			(parsed.Scheme != "http" && parsed.Scheme != "https") ||
			parsed.Hostname() == "" || parsed.User != nil || parsed.Opaque != "" {
			writeErr(w, r, http.StatusBadRequest, errors.New("原网页地址无效"))
			return
		}
	}
	authorID, authorName := "", ""
	if body.Author != nil {
		authorID = strings.TrimSpace(body.Author.ID)
		authorName = strings.TrimSpace(body.Author.Name)
		if !validOnlineMetadataText(authorID, 512) || !validOnlineMetadataText(authorName, 160) {
			writeErr(w, r, http.StatusBadRequest, errors.New("作者信息无效"))
			return
		}
	}
	tags, err := a.canonicalV2TaskTags(r.Context(), body.Tags)
	if err != nil {
		status := http.StatusInternalServerError
		if isUploadTagValidationError(err) {
			status = http.StatusBadRequest
		}
		writeErr(w, r, status, err)
		return
	}
	job, err := a.RemoteUploads.CreateOnline(r.Context(), source.ID(), mediaimport.CreateInput{
		URL:        episodeID,
		Title:      body.Title,
		Tags:       tags,
		ItemID:     itemID,
		OriginURL:  originURL,
		AuthorID:   authorID,
		AuthorName: authorName,
	})
	if err != nil {
		if errors.Is(err, catalog.ErrOnlineDownloadExists) {
			writeErr(w, r, http.StatusConflict, err)
			return
		}
		if mediaimport.IsValidationError(err) {
			writeErr(w, r, http.StatusBadRequest, err)
			return
		}
		writeErr(w, r, http.StatusInternalServerError, errors.New("failed to create online source download job"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusAccepted, a.mapV2Task(r.Context(), job))
}

func (a *AdminServer) handleAdminV2TaskDestinations(w http.ResponseWriter, r *http.Request) {
	if !a.v2TaskAvailable(w, r) {
		return
	}
	a.handleListUploadDestinations(w, r)
}

func (a *AdminServer) handleAdminV2TaskDestinationDirs(w http.ResponseWriter, r *http.Request) {
	if !a.v2TaskAvailable(w, r) {
		return
	}
	a.handleListUploadDestinationDirs(w, r)
}

func (a *AdminServer) handleAdminV2SetTaskDestination(w http.ResponseWriter, r *http.Request) {
	if !a.v2TaskAvailable(w, r) {
		return
	}
	a.handleSetUploadDestination(w, r)
}

func (a *AdminServer) handleInspectMedia(w http.ResponseWriter, r *http.Request) {
	a.mediaTask(w, r, false)
}

func (a *AdminServer) handleQueueMedia(w http.ResponseWriter, r *http.Request) {
	a.mediaTask(w, r, true)
}

func (a *AdminServer) mediaTask(w http.ResponseWriter, r *http.Request, confirm bool) {
	if !a.v2TaskService(w, r) {
		return
	}
	service, ok := a.RemoteUploads.(interface {
		ResolveMedia(context.Context, int64, string, string, bool, bool) (mediaimport.MediaPreview, *catalog.RemoteUploadJob, error)
	})
	if !ok {
		writeErr(w, r, 503, errors.New("链接解析不可用"))
		return
	}
	var input struct {
		URL, Choice string
		Publish     bool
	}
	if err := decodeRemoteUploadJSON(w, r, &input); err != nil {
		writeErr(w, r, 400, errors.New("链接请求格式无效"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	actor, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		writeErr(w, r, 403, errors.New("管理员身份不可用"))
		return
	}
	preview, job, err := service.ResolveMedia(r.Context(), actor, input.URL, input.Choice, confirm, input.Publish)
	if err != nil {
		if mediaimport.IsValidationError(err) {
			writeErr(w, r, 400, err)
		} else {
			writeErr(w, r, 500, errors.New("创建下载任务失败"))
		}
		return
	}
	if confirm {
		writeJSON(w, 202, a.mapV2Task(r.Context(), job))
		return
	}
	writeJSON(w, 200, preview)
}

func (a *AdminServer) handlePauseHTTP(w http.ResponseWriter, r *http.Request) {
	if !a.v2TaskService(w, r) {
		return
	}
	manager, ok := a.RemoteUploads.(interface {
		SetPaused(context.Context, string, bool) error
	})
	if !ok {
		writeErr(w, r, 503, errors.New("暂停功能不可用"))
		return
	}
	var input struct{ Paused *bool }
	if err := decodeRemoteUploadJSON(w, r, &input); err != nil || input.Paused == nil {
		writeErr(w, r, 400, errors.New("请指定暂停状态"))
		return
	}
	if err := manager.SetPaused(r.Context(), chi.URLParam(r, "jobId"), *input.Paused); err != nil {
		writeErr(w, r, 409, errors.New("任务状态已变更，请刷新"))
		return
	}
	a.handleAdminV2Task(w, r)
}
func (a *AdminServer) handleIngestDownload(w http.ResponseWriter, r *http.Request) {
	if !a.v2TaskService(w, r) {
		return
	}
	actor, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		writeErr(w, r, 403, errors.New("管理员身份不可用"))
		return
	}
	service, ok := a.RemoteUploads.(interface {
		IngestCompleted(context.Context, string, int64) error
	})
	if !ok || service.IngestCompleted(r.Context(), chi.URLParam(r, "jobId"), actor) != nil {
		writeErr(w, r, 409, errors.New("新版入库未完成，请检查账号、文件和授权入库目录后重试"))
		return
	}
	a.handleAdminV2Task(w, r)
}
func (a *AdminServer) handleReauthorizeDownload(w http.ResponseWriter, r *http.Request) {
	if !a.v2TaskService(w, r) {
		return
	}
	actor, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		writeErr(w, r, 403, errors.New("管理员身份不可用"))
		return
	}
	var input struct{ Approve bool }
	if err := decodeRemoteUploadJSON(w, r, &input); err != nil || !input.Approve {
		writeErr(w, r, 400, errors.New("请明确确认重新授权此文件"))
		return
	}
	service, ok := a.RemoteUploads.(interface {
		ReauthorizeDownload(context.Context, string, int64) error
	})
	if !ok || service.ReauthorizeDownload(r.Context(), chi.URLParam(r, "jobId"), actor) != nil {
		writeErr(w, r, 409, errors.New("重新授权失败，请核对原管理员身份、发布证明、文件内容、授权目录和隐藏状态"))
		return
	}
	a.handleAdminV2Task(w, r)
}
