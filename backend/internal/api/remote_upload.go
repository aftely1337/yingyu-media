package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/nianzhibai/91/backend/internal/catalog"
	"github.com/nianzhibai/91/backend/internal/mediaimport"
)

const maxRemoteUploadRequestBytes = 64 << 10

type RemoteUploadService interface {
	Create(context.Context, mediaimport.CreateInput) (*catalog.RemoteUploadJob, error)
	CreateOnline(context.Context, string, mediaimport.CreateInput) (*catalog.RemoteUploadJob, error)
	List(context.Context, int) ([]*catalog.RemoteUploadJob, error)
	Get(context.Context, string) (*catalog.RemoteUploadJob, error)
	Cancel(context.Context, string) (*catalog.RemoteUploadJob, error)
	Retry(context.Context, string) (*catalog.RemoteUploadJob, error)
}

type remoteUploadRequest struct {
	URL   string   `json:"url"`
	Title string   `json:"title"`
	Tags  []string `json:"tags"`
}

type onlineSourceDownloadRequest struct {
	ID        string           `json:"id"`
	ItemID    string           `json:"itemId"`
	Title     string           `json:"title"`
	Tags      []string         `json:"tags"`
	OriginURL string           `json:"originUrl"`
	Author    *OnlineAuthorDTO `json:"author,omitempty"`
}

type RemoteUploadJobDTO struct {
	ID               string   `json:"id"`
	State            string   `json:"state"`
	SourceLabel      string   `json:"sourceLabel"`
	TargetDriveID    string   `json:"targetDriveId,omitempty"`
	TargetDirID      string   `json:"targetDirId,omitempty"`
	Title            string   `json:"title,omitempty"`
	Tags             []string `json:"tags"`
	BytesDownloaded  int64    `json:"bytesDownloaded"`
	TotalBytes       int64    `json:"totalBytes"`
	CanReauthorize   bool     `json:"canReauthorize,omitempty"`
	CanIngest        bool     `json:"canIngest,omitempty"`
	CanPause         bool     `json:"canPause,omitempty"`
	CanCancel        bool     `json:"canCancel"`
	CanRetry         bool     `json:"canRetry"`
	CancelRequested  bool     `json:"cancelRequested,omitempty"`
	Error            string   `json:"error,omitempty"`
	CompletedVideoID string   `json:"completedVideoId,omitempty"`
	VideoHref        string   `json:"videoHref,omitempty"`
	CreatedAt        string   `json:"createdAt"`
	StartedAt        string   `json:"startedAt,omitempty"`
	UpdatedAt        string   `json:"updatedAt"`
	FinishedAt       string   `json:"finishedAt,omitempty"`
	Stage            string   `json:"stage,omitempty"`
	RetryCount       int      `json:"retryCount"`
	ManualRetryCount int      `json:"manualRetryCount"`
	NextAttempt      string   `json:"nextAttempt,omitempty"`
}

type RemoteUploadHistoryDTO struct {
	Items      []RemoteUploadJobDTO        `json:"items"`
	Total      int                         `json:"total"`
	NextCursor string                      `json:"nextCursor"`
	Summary    catalog.RemoteUploadSummary `json:"summary"`
}

func (s *Server) handleRemoteUploadHistory(w http.ResponseWriter, r *http.Request) {
	if s.Catalog == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("download history is not configured"))
		return
	}
	values := r.URL.Query()
	query := catalog.RemoteUploadQuery{Limit: 20, State: values.Get("state"), Search: strings.TrimSpace(values.Get("q"))}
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
	page, err := s.Catalog.QueryRemoteUploadJobs(r.Context(), query)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, errors.New("failed to query download history"))
		return
	}
	out := RemoteUploadHistoryDTO{Items: make([]RemoteUploadJobDTO, 0, len(page.Jobs)), Total: page.Total, Summary: page.Summary}
	for _, job := range page.Jobs {
		out.Items = append(out.Items, s.mapRemoteUploadJob(r.Context(), job))
	}
	if page.NextCursor != 0 {
		out.NextCursor = strconv.FormatInt(page.NextCursor, 10)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateRemoteUpload(w http.ResponseWriter, r *http.Request) {
	if s.RemoteUploads == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("remote upload is not configured"))
		return
	}
	var body remoteUploadRequest
	if err := decodeRemoteUploadJSON(w, r, &body); err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(body.URL) == "" {
		writeErr(w, r, http.StatusBadRequest, errors.New("video URL is required"))
		return
	}
	tags, err := s.canonicalUploadTags(r.Context(), body.Tags)
	if err != nil {
		status := http.StatusInternalServerError
		if isUploadTagValidationError(err) {
			status = http.StatusBadRequest
		}
		writeErr(w, r, status, err)
		return
	}
	job, err := s.RemoteUploads.Create(r.Context(), mediaimport.CreateInput{
		URL:   body.URL,
		Title: body.Title,
		Tags:  tags,
	})
	if err != nil {
		if mediaimport.IsValidationError(err) {
			writeErr(w, r, http.StatusBadRequest, err)
			return
		}
		writeErr(w, r, http.StatusInternalServerError, errors.New("failed to create remote upload job"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusAccepted, s.mapRemoteUploadJob(r.Context(), job))
}

func (s *Server) handleCreateOnlineSourceDownload(w http.ResponseWriter, r *http.Request) {
	if s.RemoteUploads == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("remote upload is not configured"))
		return
	}
	source, ok := s.onlineSource(w, r)
	if !ok {
		return
	}
	var body onlineSourceDownloadRequest
	if err := decodeRemoteUploadJSON(w, r, &body); err != nil {
		writeErr(w, r, http.StatusBadRequest, err)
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
	tags, err := s.canonicalUploadTags(r.Context(), body.Tags)
	if err != nil {
		status := http.StatusInternalServerError
		if isUploadTagValidationError(err) {
			status = http.StatusBadRequest
		}
		writeErr(w, r, status, err)
		return
	}
	job, err := s.RemoteUploads.CreateOnline(r.Context(), source.ID(), mediaimport.CreateInput{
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
	writeJSON(w, http.StatusAccepted, s.mapRemoteUploadJob(r.Context(), job))
}

func validOnlineMetadataText(value string, maxBytes int) bool {
	return value != "" && len(value) <= maxBytes && strings.IndexFunc(value, unicode.IsControl) < 0
}

func (s *Server) handleGetRemoteUpload(w http.ResponseWriter, r *http.Request) {
	if s.RemoteUploads == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("remote upload is not configured"))
		return
	}
	id := strings.TrimSpace(routeParam(r, "jobId"))
	if id == "" {
		writeErr(w, r, http.StatusBadRequest, errors.New("remote upload job id is required"))
		return
	}
	job, err := s.RemoteUploads.Get(r.Context(), id)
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
	writeJSON(w, http.StatusOK, s.mapRemoteUploadJob(r.Context(), job))
}

func (s *Server) handleListRemoteUploads(w http.ResponseWriter, r *http.Request) {
	if s.RemoteUploads == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("remote upload is not configured"))
		return
	}
	limit := 20
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 100 {
			writeErr(w, r, http.StatusBadRequest, errors.New("invalid remote upload limit"))
			return
		}
		limit = value
	}
	jobs, err := s.RemoteUploads.List(r.Context(), limit)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, errors.New("failed to list remote upload jobs"))
		return
	}
	out := make([]RemoteUploadJobDTO, 0, len(jobs))
	for _, job := range jobs {
		out = append(out, s.mapRemoteUploadJob(r.Context(), job))
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCancelRemoteUpload(w http.ResponseWriter, r *http.Request) {
	if s.RemoteUploads == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("remote upload is not configured"))
		return
	}
	id := strings.TrimSpace(routeParam(r, "jobId"))
	if id == "" {
		writeErr(w, r, http.StatusBadRequest, errors.New("remote upload job id is required"))
		return
	}
	if s.Catalog != nil {
		existing, err := s.Catalog.GetRemoteUploadJob(r.Context(), id)
		if err != nil || (existing.SourceKind != "http" && existing.SourceKind != "online") {
			writeErr(w, r, http.StatusNotFound, errors.New("remote upload job not found"))
			return
		}
	}
	job, err := s.RemoteUploads.Cancel(r.Context(), id)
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
	writeJSON(w, http.StatusOK, s.mapRemoteUploadJob(r.Context(), job))
}

func (s *Server) handleRetryRemoteUpload(w http.ResponseWriter, r *http.Request) {
	if s.RemoteUploads == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("remote upload is not configured"))
		return
	}
	id := strings.TrimSpace(routeParam(r, "jobId"))
	if id == "" {
		writeErr(w, r, http.StatusBadRequest, errors.New("remote upload job id is required"))
		return
	}
	if s.Catalog != nil {
		existing, err := s.Catalog.GetRemoteUploadJob(r.Context(), id)
		if err != nil || existing.SourceKind != "online" {
			writeErr(w, r, http.StatusNotFound, errors.New("remote upload job not found"))
			return
		}
	}
	job, err := s.RemoteUploads.Retry(r.Context(), id)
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
	writeJSON(w, http.StatusAccepted, s.mapRemoteUploadJob(r.Context(), job))
}

func decodeRemoteUploadJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxRemoteUploadRequestBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("request body must contain one JSON object")
		}
		return err
	}
	return nil
}

func mapRemoteUploadJob(job *catalog.RemoteUploadJob) RemoteUploadJobDTO {
	if job == nil {
		return RemoteUploadJobDTO{Tags: []string{}}
	}
	title := strings.TrimSpace(job.ResolvedTitle)
	if title == "" {
		title = strings.TrimSpace(job.RequestedTitle)
	}
	tags := append([]string{}, job.Tags...)
	if tags == nil {
		tags = []string{}
	}
	dto := RemoteUploadJobDTO{
		ID:               job.ID,
		State:            job.State,
		SourceLabel:      job.SourceLabel,
		TargetDriveID:    job.TargetDriveID,
		TargetDirID:      job.TargetDirID,
		Title:            title,
		Tags:             tags,
		BytesDownloaded:  job.BytesDownloaded,
		TotalBytes:       job.TotalBytes,
		CanPause:         job.SourceKind == "http" && job.SourcePayload != "hls" && !job.CancelRequested && (job.State == catalog.RemoteUploadQueued || (job.State == catalog.RemoteUploadDownloading && job.Stage != "paused")),
		CanCancel:        job.CanCancel(),
		CanRetry:         job.CanRetry(),
		Stage:            job.Stage,
		RetryCount:       job.RetryCount,
		ManualRetryCount: job.ManualRetryCount,
		CancelRequested:  job.CancelRequested,
		Error:            job.ErrorMessage,
		CreatedAt:        formatRemoteUploadTime(job.CreatedAt),
		UpdatedAt:        formatRemoteUploadTime(job.UpdatedAt),
	}
	if job.State == catalog.RemoteUploadCompleted && job.CompletedVideoID != "" {
		dto.CompletedVideoID = job.CompletedVideoID
		dto.VideoHref = "/video/" + pathSegment(job.CompletedVideoID)
	}
	if job.NextAttempt > 0 && job.State == catalog.RemoteUploadQueued && job.Stage == "retry_wait" {
		dto.NextAttempt = formatRemoteUploadTime(time.UnixMilli(job.NextAttempt))
	}
	dto.StartedAt = formatRemoteUploadTime(job.StartedAt)
	dto.FinishedAt = formatRemoteUploadTime(job.FinishedAt)
	return dto
}

func (s *Server) mapRemoteUploadJob(ctx context.Context, job *catalog.RemoteUploadJob) RemoteUploadJobDTO {
	dto := mapRemoteUploadJob(job)
	if job == nil || job.SourceKind != "online" || job.State != catalog.RemoteUploadCompleted {
		return dto
	}
	association, ok := s.resolveOnlineLocalAssociation(ctx, job.CompletedVideoID)
	if !ok {
		dto.CompletedVideoID = ""
		dto.VideoHref = ""
		return dto
	}
	dto.CompletedVideoID = job.CompletedVideoID
	dto.VideoHref = association.Href
	return dto
}

func formatRemoteUploadTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339Nano)
}
