package mediaimport

import (
	"context"
	"crypto/cipher"
	crand "crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nianzhibai/91/backend/internal/applog"
	"github.com/nianzhibai/91/backend/internal/catalog"
	"github.com/nianzhibai/91/backend/internal/drives"
	"github.com/nianzhibai/91/backend/internal/drives/localupload"
	"github.com/nianzhibai/91/backend/internal/drives/telegramstorage"
	"github.com/nianzhibai/91/backend/internal/monitor"
	"github.com/nianzhibai/91/backend/internal/onlinesource"
	"github.com/nianzhibai/91/backend/internal/persistence"
	"github.com/nianzhibai/91/backend/internal/videoname"
)

const (
	defaultDiskReserve    = int64(1 << 30)
	defaultIdleTimeout    = 120 * time.Second
	telegramHistoryPeriod = 30 * 24 * time.Hour
)

type ValidationError struct {
	message string
}

func (e *ValidationError) Error() string { return e.message }

func validationError(message string) error {
	return &ValidationError{message: message}
}

func IsValidationError(err error) bool {
	var target *ValidationError
	return errors.As(err, &target)
}

type CreateInput struct {
	URL        string
	Title      string
	Tags       []string
	ItemID     string
	OriginURL  string
	AuthorID   string
	AuthorName string
}

type PublishedFile struct {
	FileID   string
	FileName string
}

type UploadDestination struct {
	DriveID     string
	DirID       string
	Label       string
	Publish     func(context.Context, string, string) (PublishedFile, error)
	Remove      func(context.Context, string) error
	localTarget func(context.Context, string) (path, fileID string, err error)
}

type UploadDestinationResolver func(context.Context, string, string) (UploadDestination, error)
type DefaultUploadDestinationResolver func(context.Context) (UploadDestination, error)

type OnlinePlayResolver func(context.Context, string, string) (onlinesource.PlayResult, error)
type OnlineSourceLabeler func(string) (string, bool)

type Config struct {
	IngestRoot               string
	CheckBinding             func(context.Context, string, string) (bool, error)
	CheckDownloadDir         func(context.Context, string) bool
	IngestDownload           DownloadIngest
	Catalog                  *catalog.Catalog
	UploadDir                string
	FFmpegPath               string
	FFprobePath              string
	DiskReserve              int64
	IdleTimeout              time.Duration
	ResolveOnlinePlay        OnlinePlayResolver
	OnlineSourceLabel        OnlineSourceLabeler
	ResolveUploadDestination UploadDestinationResolver
	DefaultUploadDestination DefaultUploadDestinationResolver
	OnVideoUploaded          func(*catalog.Video)
	TelegramSource           FileSource
}

type Manager struct {
	ingestRoot               string
	checkBinding             func(context.Context, string, string) (bool, error)
	checkDownloadDir         func(context.Context, string) bool
	ingestDownload           DownloadIngest
	mediaCipher              cipher.AEAD
	telegramSource           FileSource
	catalog                  *catalog.Catalog
	uploadDir                string
	ffmpegPath               string
	ffprobePath              string
	diskReserve              int64
	writeMu                  sync.Mutex
	idleTimeout              time.Duration
	resolveOnlinePlay        OnlinePlayResolver
	onlineSourceLabel        OnlineSourceLabeler
	resolveUploadDestination UploadDestinationResolver
	defaultUploadDestination DefaultUploadDestinationResolver
	onVideoUploaded          func(*catalog.Video)

	policy            *urlPolicy
	client            *http.Client
	validateURL       func(context.Context, string) (*url.URL, error)
	validateOnlineURL func(context.Context, *url.URL) error
	availableBytes    func(string) (int64, error)
	probeFile         func(context.Context, string, string) (mediaInfo, error)
	hlsCapsOnce       sync.Once
	hlsCaps           ffmpegHLSCapabilities

	startMu sync.Mutex
	started bool
	runCtx  context.Context
	cancel  context.CancelFunc
	wake    chan struct{}
	done    chan struct{}

	currentMu     sync.Mutex
	downloadStart time.Time
	progress      DownloadProgress
	currentID     string
	currentCancel context.CancelFunc
}

type failedImport struct {
	job   *catalog.RemoteUploadJob
	cause error
}

func New(cfg Config) (*Manager, error) {
	if cfg.Catalog == nil {
		return nil, errors.New("remote upload: catalog is required")
	}
	cfg.UploadDir = strings.TrimSpace(cfg.UploadDir)
	if cfg.UploadDir == "" {
		return nil, errors.New("remote upload: upload directory is required")
	}
	if err := os.MkdirAll(cfg.UploadDir, 0o755); err != nil {
		return nil, fmt.Errorf("remote upload: create upload directory: %w", err)
	}
	if cfg.FFprobePath == "" {
		cfg.FFprobePath = "ffprobe"
	}
	if cfg.FFmpegPath == "" {
		cfg.FFmpegPath = "ffmpeg"
	}
	if cfg.DiskReserve <= 0 {
		cfg.DiskReserve = defaultDiskReserve
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = defaultIdleTimeout
	}

	box, err := mediaCipher(cfg.Catalog.MediaKeyPath())
	if err != nil {
		return nil, fmt.Errorf("media import key: %w", err)
	}
	policy := newURLPolicy()
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           policy.dialContext,
		DisableKeepAlives:     true,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   1,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   30 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	m := &Manager{
		ingestRoot:               cfg.IngestRoot,
		checkBinding:             cfg.CheckBinding,
		mediaCipher:              box,
		ingestDownload:           cfg.IngestDownload,
		checkDownloadDir:         cfg.CheckDownloadDir,
		catalog:                  cfg.Catalog,
		telegramSource:           cfg.TelegramSource,
		uploadDir:                cfg.UploadDir,
		ffmpegPath:               cfg.FFmpegPath,
		ffprobePath:              cfg.FFprobePath,
		diskReserve:              cfg.DiskReserve,
		idleTimeout:              cfg.IdleTimeout,
		resolveOnlinePlay:        cfg.ResolveOnlinePlay,
		onlineSourceLabel:        cfg.OnlineSourceLabel,
		resolveUploadDestination: cfg.ResolveUploadDestination,
		defaultUploadDestination: cfg.DefaultUploadDestination,
		onVideoUploaded:          cfg.OnVideoUploaded,
		policy:                   policy,
		wake:                     make(chan struct{}, 1),
		done:                     make(chan struct{}),
		availableBytes:           diskAvailableBytes,
		probeFile:                probeMediaFile,
	}
	m.validateURL = policy.validate
	m.validateOnlineURL = policy.validateOnline
	m.client = &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return validationError("视频直链重定向次数过多")
			}
			if len(via) > 0 && !sameOrigin(via[0].URL, req.URL) {
				safeHeaders := make(http.Header)
				for _, key := range []string{
					"User-Agent",
					"Accept",
					"Accept-Language",
					"Accept-Encoding",
					"Range",
					"If-Range",
				} {
					if values := req.Header.Values(key); len(values) > 0 {
						safeHeaders[key] = append([]string(nil), values...)
					}
				}
				req.Header = safeHeaders
			}
			req.Header.Del("Authorization")
			req.Header.Del("Cookie")
			req.Header.Del("Referer")
			return policy.validateParsed(req.Context(), req.URL)
		},
	}
	return m, nil
}

func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil ||
		!strings.EqualFold(a.Scheme, b.Scheme) ||
		!strings.EqualFold(a.Hostname(), b.Hostname()) {
		return false
	}
	return originPort(a) == originPort(b)
}

func originPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "http":
			return "80"
		case "https":
			return "443"
		default:
			return ""
		}
	}
	if number, err := strconv.Atoi(port); err == nil {
		return strconv.Itoa(number)
	}
	return port
}

func (m *Manager) Start(parent context.Context) error {
	m.startMu.Lock()
	defer m.startMu.Unlock()
	if m.started {
		return nil
	}

	if err := m.catalog.ProtectHTTPJobs(parent, m.protectLegacy); err != nil {
		return err
	}
	if m.checkBinding != nil {
		if err := m.reconcileDownloads(parent); err != nil {
			return err
		}
	}
	if err := m.cleanupAbandonedTelegram(parent); err != nil {
		return err
	}
	// Resolve published files before sweeping the staging links that identify them.
	if err := m.recoverPublications(parent); err != nil {
		return fmt.Errorf("remote upload: recover publication: %w", err)
	}
	if err := m.cleanupStrayParts(parent); err != nil {
		return fmt.Errorf("remote upload: clean stale part files: %w", err)
	}
	if _, err := m.catalog.RecoverRemoteUploadJobs(parent); err != nil {
		return fmt.Errorf("remote upload: recover jobs: %w", err)
	}
	if err := m.catalog.CompactTelegramHistory(parent, time.Now().Add(-telegramHistoryPeriod)); err != nil {
		return fmt.Errorf("remote upload: compact Telegram history: %w", err)
	}

	m.runCtx, m.cancel = context.WithCancel(parent)
	m.started = true
	go m.run()
	m.signal()
	return nil
}

func (m *Manager) Shutdown(ctx context.Context) error {
	m.startMu.Lock()
	if !m.started {
		m.startMu.Unlock()
		return nil
	}
	cancel := m.cancel
	done := m.done
	m.startMu.Unlock()

	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *Manager) Create(ctx context.Context, input CreateInput) (*catalog.RemoteUploadJob, error) {
	u, err := m.validateURL(ctx, input.URL)
	if err != nil {
		return nil, err
	}
	return m.queueURL(ctx, input, u, "", mediaTicket{})
}

func (m *Manager) queueURL(ctx context.Context, input CreateInput, u *url.URL, payload string, ticket mediaTicket) (*catalog.RemoteUploadJob, error) {
	destination, err := m.defaultDestination(ctx)
	if err != nil {
		return nil, validationError("下载保存位置不可用")
	}
	title := strings.TrimSpace(input.Title)
	id := ticket.ID
	if id == "" {
		id, err = randomID("remote")
		if err != nil {
			return nil, err
		}
	}
	if title == "" {
		title = "授权视频-" + id[len(id)-10:]
	}
	job, err := m.catalog.CreateMediaURLJob(
		ctx,
		id,
		m.seal("url:"+id, u.String()),
		sourceLabel(u),
		title,
		input.Tags,
		catalog.RemoteUploadDestination{DriveID: destination.DriveID, DirID: destination.DirID}, payload, ticket.Actor, ticket.Choice, ticket.Publish,
	)
	if err != nil {
		return nil, err
	}
	m.signal()
	return job, nil
}

func (m *Manager) CreateOnline(
	ctx context.Context,
	sourceID string,
	input CreateInput,
) (*catalog.RemoteUploadJob, error) {
	sourceID = strings.TrimSpace(sourceID)
	episodeID := strings.TrimSpace(input.URL)
	if sourceID == "" || episodeID == "" {
		return nil, validationError("在线源和视频集数不能为空")
	}
	if m.resolveOnlinePlay == nil || m.onlineSourceLabel == nil {
		return nil, validationError("在线源下载未配置")
	}
	destination, err := m.defaultDestination(ctx)
	if err != nil {
		return nil, validationError("下载保存位置不可用: " + err.Error())
	}
	sourceLabel, ok := m.onlineSourceLabel(sourceID)
	if !ok {
		return nil, validationError("在线源不存在")
	}
	title := strings.TrimSpace(input.Title)
	id, err := randomID("remote")
	if err != nil {
		return nil, err
	}
	job, err := m.catalog.CreateOnlineSourceUploadJobWithOrigin(
		ctx,
		id,
		sourceID,
		episodeID,
		sourceLabel,
		title,
		input.Tags,
		catalog.OnlineUploadMetadata{
			ItemID:     input.ItemID,
			OriginURL:  input.OriginURL,
			AuthorID:   input.AuthorID,
			AuthorName: input.AuthorName,
		},
		catalog.RemoteUploadDestination{DriveID: destination.DriveID, DirID: destination.DirID},
	)
	if err != nil {
		return nil, err
	}
	m.signal()
	return job, nil
}

func (m *Manager) defaultDestination(ctx context.Context) (UploadDestination, error) {
	if m.defaultUploadDestination != nil {
		destination, err := m.defaultUploadDestination(ctx)
		if err != nil {
			return UploadDestination{}, err
		}
		return validateDestination(destination)
	}
	return m.localUploadDestination(), nil
}

func (m *Manager) destinationForJob(ctx context.Context, job *catalog.RemoteUploadJob) (UploadDestination, error) {
	destinationRef := catalog.RemoteUploadDestination{DriveID: job.TargetDriveID, DirID: job.TargetDirID}
	if strings.TrimSpace(destinationRef.DriveID) == "" {
		destinationRef.DriveID = localupload.DriveID
	}
	if strings.TrimSpace(destinationRef.DirID) == "" {
		destinationRef.DirID = "/"
	}
	if m.resolveUploadDestination != nil {
		destination, err := m.resolveUploadDestination(ctx, destinationRef.DriveID, destinationRef.DirID)
		if err != nil {
			return UploadDestination{}, err
		}
		return validateDestination(destination)
	}
	if destinationRef.DriveID != localupload.DriveID {
		return UploadDestination{}, errors.New("下载保存位置未配置")
	}
	return m.localUploadDestination(), nil
}

func validateDestination(destination UploadDestination) (UploadDestination, error) {
	destination.DriveID = strings.TrimSpace(destination.DriveID)
	if destination.DriveID == "" {
		return UploadDestination{}, errors.New("下载目标盘不能为空")
	}
	destination.DirID = strings.TrimSpace(destination.DirID)
	if destination.DirID == "" {
		destination.DirID = "/"
	}
	if destination.Publish == nil || destination.Remove == nil {
		return UploadDestination{}, errors.New("下载目标目录未配置写入能力")
	}
	return destination, nil
}

func (m *Manager) localUploadDestination() UploadDestination {
	publisher := localupload.New(m.uploadDir)
	return NewUploadDestination(publisher, localupload.DriveID, "/", "应用上传目录")
}

func NewUploadDestination(
	publisher drives.LocalFilePublisher,
	driveID, dirID, label string,
) UploadDestination {
	driveID = strings.TrimSpace(driveID)
	dirID = strings.TrimSpace(dirID)
	if dirID == "" {
		dirID = "/"
	}
	return UploadDestination{
		localTarget: func(ctx context.Context, name string) (string, string, error) {
			return publisher.PublicationTarget(ctx, dirID, name)
		},
		DriveID: driveID,
		DirID:   dirID,
		Label:   strings.TrimSpace(label),
		Publish: func(ctx context.Context, name, sourcePath string) (PublishedFile, error) {
			fileID, err := publisher.PublishFile(ctx, dirID, name, sourcePath)
			if err != nil {
				return PublishedFile{}, err
			}
			return PublishedFile{FileID: fileID, FileName: name}, nil
		},
		Remove: func(ctx context.Context, name string) error {
			return publisher.RemovePublishedFile(ctx, dirID, name)
		},
	}
}

func (m *Manager) List(ctx context.Context, limit int) ([]*catalog.RemoteUploadJob, error) {
	return m.catalog.ListRemoteUploadJobs(ctx, limit)
}

func (m *Manager) Get(ctx context.Context, id string) (*catalog.RemoteUploadJob, error) {
	return m.catalog.GetRemoteUploadJob(ctx, id)
}

func (m *Manager) Cancel(ctx context.Context, id string) (*catalog.RemoteUploadJob, error) {
	before, err := m.catalog.GetRemoteUploadJob(ctx, id)
	if err != nil {
		return nil, err
	}
	job, err := m.catalog.CancelRemoteUploadJob(ctx, id)
	if err != nil {
		return nil, err
	}
	if job.State == catalog.RemoteUploadCanceled {
		if job.SourceKind == "http" {
			m.removeCheckpoint(before)
		}
		if err := m.discardTelegram(ctx, job); err != nil {
			return nil, err
		}
	}
	if job.CancelRequested {
		m.currentMu.Lock()
		if m.currentID == job.ID && m.currentCancel != nil {
			m.currentCancel()
		}
		m.currentMu.Unlock()
	}
	m.signal()
	return job, nil
}

func (m *Manager) Retry(ctx context.Context, id string) (*catalog.RemoteUploadJob, error) {
	job, err := m.catalog.GetRemoteUploadJob(ctx, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	if job.SourceKind != "online" || !job.CanRetry() || m.resolveOnlinePlay == nil || m.onlineSourceLabel == nil {
		return nil, catalog.ErrRemoteUploadRetryUnavailable
	}
	if _, ok := m.onlineSourceLabel(job.SourceID); !ok {
		return nil, validationError("在线源不存在")
	}
	retried, err := m.catalog.RetryRemoteUploadJob(ctx, job.ID)
	if err != nil {
		return nil, err
	}
	m.signal()
	return retried, nil
}

func (m *Manager) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) run() {
	defer close(m.done)
	cleanupTicker := time.NewTicker(24 * time.Hour)
	defer cleanupTicker.Stop()
	retryTicker := time.NewTicker(30 * time.Second)
	defer retryTicker.Stop()
	pending := make(map[string]failedImport)
	retryPending := func() {
		for id, failed := range pending {
			if m.completeFailedJob(failed.job, failed.cause) {
				delete(pending, id)
			}
		}
	}

	for {
		if err := m.runCtx.Err(); err != nil {
			return
		}
		select {
		case <-cleanupTicker.C:
			_ = m.cleanupAbandonedTelegram(m.runCtx)
			_ = m.catalog.CompactTelegramHistory(
				context.Background(),
				time.Now().Add(-telegramHistoryPeriod),
			)
		case <-retryTicker.C:
			retryPending()
		default:
		}
		job, err := m.catalog.ClaimNextImportJob(m.runCtx, m.telegramSource != nil && m.telegramSource.Available())
		if err == nil {
			if cause := m.process(job); cause != nil {
				pending[job.ID] = failedImport{job: job, cause: cause}
			}
			continue
		}
		retryDelay := 30 * time.Second
		if !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, context.Canceled) {
			applog.Error(m.runCtx, "Remote upload queue lookup failed", err, applog.Fields{Component: "remote-upload", Stage: "queue"})
			retryDelay = time.Second
		}
		retryTimer := time.NewTimer(retryDelay)
		select {
		case <-m.runCtx.Done():
			retryTimer.Stop()
			return
		case <-m.wake:
			retryTimer.Stop()
			retryPending()
		case <-cleanupTicker.C:
			_ = m.cleanupAbandonedTelegram(m.runCtx)
			retryTimer.Stop()
			_ = m.catalog.CompactTelegramHistory(
				context.Background(),
				time.Now().Add(-telegramHistoryPeriod),
			)
		case <-retryTicker.C:
			retryTimer.Stop()
			retryPending()
		case <-retryTimer.C:
			retryPending()
		}
	}
}

type DownloadProgress struct {
	Active  bool   `json:"active"`
	Done    int64  `json:"done"`
	Total   int64  `json:"total"`
	Average *int64 `json:"average"`
}

func (m *Manager) DownloadProgress() DownloadProgress {
	m.currentMu.Lock()
	defer m.currentMu.Unlock()
	out := m.progress
	if elapsed := time.Since(m.downloadStart); out.Active && elapsed >= time.Second && out.Done > 0 {
		rate := int64(float64(out.Done) / elapsed.Seconds())
		out.Average = &rate
	}
	return out
}

func (m *Manager) updateProgress(ctx context.Context, id string, done, total int64) error {
	if err := m.catalog.UpdateRemoteUploadProgress(ctx, id, done, total); err != nil {
		return err
	}
	m.currentMu.Lock()
	defer m.currentMu.Unlock()
	if m.currentID == id {
		m.progress.Done = max(0, done)
		m.progress.Total = max(0, total)
	}
	return nil
}

func (m *Manager) process(job *catalog.RemoteUploadJob) error {
	jobCtx, cancel := context.WithCancel(applog.WithFields(m.runCtx, applog.Fields{Component: "remote-upload", TaskID: job.ID}))
	m.currentMu.Lock()
	m.currentID = job.ID
	m.downloadStart = time.Now()
	m.progress = DownloadProgress{Active: true}
	m.currentCancel = cancel
	m.currentMu.Unlock()

	finish := monitor.Start(monitor.Download)
	var err error
	if job.SourceKind == "http" {
		current, lookupErr := m.catalog.GetRemoteUploadJob(jobCtx, job.ID)
		if lookupErr != nil {
			err = lookupErr
		} else if current.Stage == "paused" || current.CancelRequested {
			err = context.Canceled
		}
	}
	if err == nil {
		err = m.processJob(jobCtx, job)
	}
	finish(err == nil)
	cancel()
	m.currentMu.Lock()
	if m.currentID == job.ID {
		m.currentID = ""
		m.progress = DownloadProgress{}
		m.currentCancel = nil
	}
	m.currentMu.Unlock()
	if err == nil {
		return nil
	}
	if m.completeFailedJob(job, err) {
		return nil
	}
	return err
}

func (m *Manager) completeFailedJob(job *catalog.RemoteUploadJob, err error) bool {
	jobCtx := applog.WithFields(m.runCtx, applog.Fields{Component: "remote-upload", TaskID: job.ID})
	cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cleanupCancel()
	current, getErr := m.catalog.GetRemoteUploadJob(cleanupCtx, job.ID)
	if getErr != nil {
		applog.Error(jobCtx, "Import job lookup failed; artifacts retained for recovery", getErr, applog.Fields{Stage: "cleanup"})
		return false
	}
	if current.Terminal() {
		return true
	}
	downloadingHTTP := current.SourceKind == "http" && current.State == catalog.RemoteUploadDownloading && !current.CancelRequested
	interrupted := errors.Is(err, errTransferInterrupted) || errors.Is(err, errConnectionFailed)
	if downloadingHTTP && interrupted && current.Stage != "paused" && m.runCtx.Err() == nil && checkpointFor(current).File != "" {
		// Keep a verified partial download after the bounded connection retries.
		// An explicit resume starts another attempt without blocking the queue.
		if e := m.catalog.PauseInterruptedHTTP(cleanupCtx, job.ID); e != nil {
			return false
		}
		return true
	}
	if downloadingHTTP && (current.Stage == "paused" || m.runCtx.Err() != nil) {
		if current.TempFile != "" && current.TempFile != checkpointFor(current).File {
			if path, e := m.artifactPath(current.TempFile); e == nil {
				_ = os.Remove(path)
			}
		}
		if m.catalog.RequeueRemoteUploadOnShutdown(cleanupCtx, job.ID) != nil {
			return false
		}
		if after, e := m.catalog.GetRemoteUploadJob(cleanupCtx, job.ID); e == nil && after.State == catalog.RemoteUploadCanceled {
			m.removeCheckpoint(current)
		}
		return true
	}
	if current.SourceKind == "http" && current.TempFile == "" {
		m.removeCheckpoint(current)
	}
	if cleanupErr := m.cleanupArtifactRef(catalog.RemoteUploadCleanupRef{
		JobID:         current.ID,
		TempFile:      current.TempFile,
		FinalFile:     job.FinalFile,
		TargetDriveID: current.TargetDriveID,
		TargetDirID:   current.TargetDirID,
	}); cleanupErr != nil {
		applog.Error(jobCtx, "Import cleanup failed; artifacts retained for recovery", cleanupErr, applog.Fields{Stage: "cleanup"})
		return false
	}

	job.FinalFile = "" // A later state-update retry must not remove a reused name.
	if m.runCtx.Err() != nil {
		if requeueErr := m.catalog.RequeueRemoteUploadOnShutdown(cleanupCtx, job.ID); requeueErr != nil {
			applog.Error(jobCtx, "Shutdown requeue failed", requeueErr, applog.Fields{Stage: "requeue"})
			return false
		}
		return true
	}
	if errors.Is(err, catalog.ErrRemoteUploadCanceled) ||
		errors.Is(err, context.Canceled) ||
		(current != nil && current.CancelRequested) {
		_ = m.discardTelegram(cleanupCtx, job)
		if cancelErr := m.catalog.MarkRemoteUploadCanceled(cleanupCtx, job.ID); cancelErr != nil &&
			!errors.Is(cancelErr, catalog.ErrRemoteUploadTerminal) {
			applog.Error(jobCtx, "Cancellation cleanup failed", cancelErr, applog.Fields{Stage: "cancel"})
			return false
		}
		return true
	}

	var sourceErr *SourceError
	if errors.As(err, &sourceErr) && (sourceErr.WaitForAvailability || (sourceErr.RetryAfter > 0 && job.RetryCount < 3)) {
		delay := sourceErr.RetryAfter
		if delay <= 0 {
			delay = time.Minute
		}
		backoff := []time.Duration{10 * time.Second, time.Minute, 5 * time.Minute}
		if job.RetryCount < 3 && delay < backoff[job.RetryCount] {
			delay = backoff[job.RetryCount]
		}
		if delayErr := m.catalog.DelayImport(cleanupCtx, job.ID, sourceErr.Message, delay, !sourceErr.WaitForAvailability); delayErr != nil {
			if errors.Is(delayErr, catalog.ErrRemoteUploadCanceled) || (current != nil && current.CancelRequested) {
				if cancelErr := m.catalog.MarkRemoteUploadCanceled(cleanupCtx, job.ID); cancelErr != nil &&
					!errors.Is(cancelErr, catalog.ErrRemoteUploadTerminal) {
					applog.Error(jobCtx, "Cancellation cleanup failed", cancelErr, applog.Fields{Stage: "cancel"})
					return false
				}
				return true
			}
			applog.Error(jobCtx, "Delay state update failed", delayErr, applog.Fields{Stage: "save"})
			return false
		}
		return true
	}
	_ = m.discardTelegram(cleanupCtx, job)
	message := publicJobError(err)
	if failErr := m.catalog.FailRemoteUploadJob(cleanupCtx, job.ID, message); failErr != nil &&
		!errors.Is(failErr, catalog.ErrRemoteUploadTerminal) {
		applog.Error(jobCtx, "Failure state update failed", failErr, applog.Fields{Stage: "save"})
		return false
	}
	applog.Error(jobCtx, message, err, applog.Fields{Stage: "complete"})
	return true
}

func (m *Manager) processJob(ctx context.Context, job *catalog.RemoteUploadJob) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var metadata downloadMetadata
	var source SourceFile
	var partPath, partName string
	var err error
	switch job.SourceKind {
	case "telegram":
		if m.telegramSource == nil {
			return taskError("Telegram 未启用")
		}
		source, err = m.telegramSource.Fetch(ctx, job, func(stage string, done, total int64) error {
			if err := m.catalog.SetImportStage(ctx, job.ID, stage); err != nil {
				return err
			}
			return m.updateProgress(ctx, job.ID, done, total)
		})
		if err != nil {
			return err
		}
		if source.DriveID != telegramstorage.DriveID || source.FileID == "" || source.Path == "" {
			return taskError("TG 视频存储信息无效")
		}
		partPath = source.Path
		metadata = downloadMetadata{Size: source.Size, Total: source.Size, ContentType: source.MIME, ContentDisposition: mime.FormatMediaType("attachment", map[string]string{"filename": source.Name})}
	case "http", "online":
		part, e := m.openPart(job)
		if e != nil {
			return taskError("无法创建下载临时文件")
		}
		partPath, partName = part.Name(), filepath.Base(part.Name())
		if err = m.catalog.SetRemoteUploadTempFile(ctx, job.ID, partName); err != nil {
			part.Close()
			if checkpointFor(job).File != partName {
				os.Remove(partPath)
			}
			return err
		}
		if job.SourceKind == "online" {
			if closeErr := part.Close(); closeErr != nil {
				return taskError("无法保存下载文件")
			}
			metadata, err = m.downloadOnline(ctx, job, partPath)
		} else {
			if strings.HasPrefix(job.SourceURL, sealedPrefix) {
				job.SourceURL, err = m.unseal("url:"+job.ID, job.SourceURL)
			}
			if err == nil {
				metadata, err = m.download(ctx, job, part)
			}
			closeErr := part.Close()
			if err == nil && closeErr != nil {
				err = taskError("无法保存下载文件")
			}
		}
		if err != nil {
			return err
		}
	default:
		return taskError("未知导入来源类型")
	}
	if metadata.Size <= 0 {
		return taskError("远程视频为空文件")
	}
	if err := m.updateProgress(ctx, job.ID, metadata.Size, metadata.Total); err != nil {
		return err
	}
	if err := m.catalog.TransitionRemoteUploadJob(
		ctx,
		job.ID,
		catalog.RemoteUploadDownloading,
		catalog.RemoteUploadValidating,
	); err != nil {
		return err
	}

	info, err := m.probeFile(ctx, m.ffprobePath, partPath)
	if err != nil || len(info.VideoCodecs) == 0 {
		applog.Error(ctx, "Validate downloaded video failed", taskError("媒体校验失败"), applog.Fields{Stage: "probe"})
		return taskError("下载内容不是有效的视频文件")
	}
	ext, err := supportedExtension(info, metadata)
	if err != nil {
		return err
	}
	if job.SourceKind == "http" || job.SourceKind == "online" {
		if ext == ".mp4" {
			m.fastStart(ctx, partPath, metadata.Size, info)
		}
		if err = os.Chmod(partPath, 0644); err != nil {
			return taskError("无法设置下载文件权限")
		}
	}
	title, err := resolveTitle(job, metadata)
	if err != nil {
		return err
	}
	if err := m.catalog.TransitionRemoteUploadJob(
		ctx,
		job.ID,
		catalog.RemoteUploadValidating,
		catalog.RemoteUploadSaving,
	); err != nil {
		return err
	}

	if err := persistence.RLockContext(ctx); err != nil {
		return err
	}
	mutationLocked := true
	defer func() {
		if mutationLocked {
			persistence.RUnlock()
		}
	}()
	var video *catalog.Video
	if job.SourceKind == "telegram" {
		info, statErr := os.Stat(source.Path)
		if statErr != nil || !info.Mode().IsRegular() || info.Size() != source.Size {
			return taskError("TG 视频文件已变化")
		}
		video = &catalog.Video{
			ID:            telegramstorage.DriveID + "-" + job.ID,
			DriveID:       source.DriveID,
			FileID:        source.FileID,
			FileName:      videoname.DownloadFileName(title, ext, job.ID, false),
			Title:         title,
			Size:          source.Size,
			Ext:           strings.TrimPrefix(ext, "."),
			PreviewStatus: "pending",
		}
	} else {
		destination, destinationErr := m.destinationForJob(ctx, job)
		if destinationErr != nil {
			return taskError("下载保存位置不可用")
		}
		video, err = m.publishFile(ctx, job, partName, title, ext, metadata.Size, destination)
		if err != nil {
			return err
		}
	}
	if err := m.commitVideo(ctx, job, video); err != nil {
		return err
	}
	if strings.HasPrefix(job.TempFile, ".remote-"+job.ID+"-proof-") {
		if proof, err := m.artifactPath(job.TempFile); err == nil {
			_ = os.Remove(proof)
		}
	}
	persistence.RUnlock()
	mutationLocked = false
	m.notifyPublished(ctx, video)
	if job.MediaPublish {
		_ = m.IngestCompleted(ctx, job.ID, job.MediaActor)
	}
	return nil
}

func (m *Manager) commitVideo(ctx context.Context, job *catalog.RemoteUploadJob, video *catalog.Video) error {
	autoTags, err := m.catalog.MatchTagAssignments(
		ctx,
		video.Title,
		video.FileName,
		video.Author,
		"",
	)
	if err != nil {
		return taskError("无法匹配视频标签")
	}
	identity := ""
	if job.MediaPublish {
		identity = m.publicationIdentity(ctx, job, video)
	}
	return m.catalog.FinalizeMediaDownload(ctx, job.ID, video, job.Tags, autoTags, identity)
}

func (m *Manager) notifyPublished(ctx context.Context, video *catalog.Video) {
	saved, err := m.catalog.GetVideo(ctx, video.ID)
	if err == nil {
		video = saved
	}
	if m.onVideoUploaded != nil {
		m.onVideoUploaded(video)
	}
}

func (m *Manager) ensureDiskSpace(nextWrite int64) error {
	return m.checkSpace(m.uploadDir, nextWrite)
}

const ErrSpaceCheck = taskError("无法检查上传目录可用空间")
const ErrInsufficientSpace = taskError("磁盘空间不足，无法在保留配置的安全余量后继续写入")

func (m *Manager) checkSpace(dir string, nextWrite int64) error {
	available, err := m.availableBytes(dir)
	if err != nil {
		return ErrSpaceCheck
	}
	if available < m.diskReserve || nextWrite > available-m.diskReserve {
		return ErrInsufficientSpace
	}
	return nil
}

func (m *Manager) publishFile(
	ctx context.Context,
	job *catalog.RemoteUploadJob,
	partName, title, ext string,
	size int64,
	destination UploadDestination,
) (*catalog.Video, error) {
	partPath, err := m.artifactPath(partName)
	if err != nil {
		return nil, taskError("下载临时文件路径无效")
	}
	uploadID, err := randomID("upload")
	if err != nil {
		return nil, taskError("无法生成视频编号")
	}

	if destination.localTarget != nil {
		proof, err := m.linkPublication(ctx, job.ID, partPath)
		if err != nil {
			return nil, err
		}
		if proof != "" {
			defer os.Remove(partPath)
			partName = proof
			job.TempFile = proof
			if err := m.catalog.SetRemoteUploadTempFile(ctx, job.ID, proof); err != nil {
				_ = os.Remove(filepath.Join(m.uploadDir, proof))
				return nil, err
			}
		}
	}
	for attempt := 0; attempt < 20; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		collision := attempt > 0
		if attempt > 1 {
			uploadID, err = randomID("upload")
			if err != nil {
				return nil, taskError("无法生成视频编号")
			}
		}
		storedName := videoname.DownloadFileName(title, ext, uploadID, collision)
		videoID := destination.DriveID + "-" + uploadID
		if err := m.catalog.PrepareRemoteUploadSaving(
			ctx,
			job.ID,
			partName,
			storedName,
			videoID,
			title,
		); err != nil {
			return nil, err
		}
		published, err := destination.Publish(ctx, storedName, partPath)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		// A wrapper can fail after the local publisher has already linked the file.
		// Local rollback verifies the staging link again, including on cleanup retries.
		job.FinalFile = storedName
		if err != nil {
			return nil, taskError("无法保存最终视频文件")
		}
		if strings.TrimSpace(published.FileID) == "" {
			return nil, taskError("无法确认最终视频文件")
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		fileName := strings.TrimSpace(published.FileName)
		if fileName == "" {
			fileName = storedName
		}
		now := time.Now()
		return &catalog.Video{
			ID:            videoID,
			DriveID:       destination.DriveID,
			FileID:        published.FileID,
			FileName:      fileName,
			Title:         title,
			Size:          size,
			Ext:           strings.TrimPrefix(ext, "."),
			PreviewStatus: "pending",
			PublishedAt:   now,
			CreatedAt:     now,
			UpdatedAt:     now,
		}, nil
	}
	return nil, taskError("同名视频文件过多，无法生成可用文件名")
}

func supportedExtension(info mediaInfo, metadata downloadMetadata) (string, error) {
	formatNames := make(map[string]bool)
	for _, name := range strings.Split(strings.ToLower(info.FormatName), ",") {
		formatNames[strings.TrimSpace(name)] = true
	}
	candidate := preferredSourceExtension(metadata)
	switch {
	case formatNames["avi"]:
		return ".avi", nil
	case formatNames["matroska"] || formatNames["webm"]:
		if candidate == ".webm" || metadata.ContentType == "video/webm" {
			return ".webm", nil
		}
		return ".mkv", nil
	case formatNames["mov"] || formatNames["mp4"]:
		if candidate == ".mov" || metadata.ContentType == "video/quicktime" {
			return ".mov", nil
		}
		return ".mp4", nil
	default:
		return "", taskError("无法确认下载视频的受支持格式")
	}
}

func preferredSourceExtension(metadata downloadMetadata) string {
	for _, name := range []string{
		contentDispositionFileName(metadata.ContentDisposition),
		urlFileName(metadata.FinalURL),
	} {
		ext := strings.ToLower(filepath.Ext(name))
		switch ext {
		case ".avi", ".mkv", ".mov", ".mp4", ".webm":
			return ext
		}
	}
	switch metadata.ContentType {
	case "video/x-msvideo", "video/avi":
		return ".avi"
	case "video/x-matroska":
		return ".mkv"
	case "video/quicktime":
		return ".mov"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	default:
		return ""
	}
}

func resolveTitle(
	job *catalog.RemoteUploadJob,
	metadata downloadMetadata,
) (string, error) {
	candidates := []string{
		job.RequestedTitle,
		metadata.SuggestedTitle,
		titleFromRemoteFileName(contentDispositionFileName(metadata.ContentDisposition)),
		titleFromRemoteFileName(urlFileName(metadata.FinalURL)),
		titleFromRemoteFileName(urlFileName(metadata.OriginalURL)),
	}
	for _, candidate := range candidates {
		title := strings.TrimSpace(candidate)
		if title == "" {
			continue
		}
		return title, nil
	}
	return "", taskError("无法从直链生成视频名，请手动填写视频名")
}

func contentDispositionFileName(value string) string {
	_, params, err := mime.ParseMediaType(strings.TrimSpace(value))
	if err != nil {
		return ""
	}
	return baseRemoteFileName(params["filename"])
}

func urlFileName(u *url.URL) string {
	if u == nil {
		return ""
	}
	name := path.Base(u.EscapedPath())
	if decoded, err := url.PathUnescape(name); err == nil {
		name = decoded
	}
	return baseRemoteFileName(name)
}

func baseRemoteFileName(name string) string {
	name = strings.TrimSpace(strings.ReplaceAll(name, `\`, "/"))
	name = path.Base(name)
	if name == "." || name == "/" {
		return ""
	}
	return strings.TrimSpace(name)
}

func titleFromRemoteFileName(name string) string {
	name = baseRemoteFileName(name)
	if name == "" {
		return ""
	}
	ext := filepath.Ext(name)
	if ext != "" {
		name = strings.TrimSuffix(name, ext)
	}
	return strings.TrimSpace(name)
}

func isHLSContentType(contentType string) bool {
	switch strings.ToLower(strings.TrimSpace(contentType)) {
	case "application/vnd.apple.mpegurl",
		"application/x-mpegurl",
		"audio/mpegurl",
		"audio/x-mpegurl":
		return true
	default:
		return false
	}
}

func (m *Manager) cleanupArtifactRef(ref catalog.RemoteUploadCleanupRef) error {
	if ref.FinalFile != "" {
		destination, err := m.destinationForCleanup(ref)
		if err != nil {
			return err
		}
		if destination.localTarget != nil {
			job, err := m.catalog.GetRemoteUploadJob(context.Background(), ref.JobID)
			if err != nil {
				return err
			}
			if job.FinalFile == ref.FinalFile {
				if err := m.rollbackPublication(context.Background(), job, destination); err != nil {
					return err
				}
			}
		} else if err := destination.Remove(context.Background(), ref.FinalFile); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if ref.TempFile != "" {
		tempPath, err := m.artifactPath(ref.TempFile)
		if err != nil {
			return err
		}
		if err := os.Remove(tempPath); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (m *Manager) destinationForCleanup(ref catalog.RemoteUploadCleanupRef) (UploadDestination, error) {
	driveID := strings.TrimSpace(ref.TargetDriveID)
	if driveID == "" {
		driveID = localupload.DriveID
	}
	dirID := strings.TrimSpace(ref.TargetDirID)
	if dirID == "" {
		dirID = "/"
	}
	if m.resolveUploadDestination != nil {
		return m.resolveUploadDestination(context.Background(), driveID, dirID)
	}
	if driveID != localupload.DriveID {
		return UploadDestination{}, errors.New("下载保存位置未配置")
	}
	return m.localUploadDestination(), nil
}

func (m *Manager) cleanupStrayParts(ctx context.Context) error {
	jobs, err := m.catalog.HTTPCheckpoints(ctx)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for i := range jobs {
		keep[checkpointFor(&jobs[i]).File] = true
	}
	entries, err := os.ReadDir(m.uploadDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if keep[entry.Name()] || entry.IsDir() ||
			!strings.HasPrefix(entry.Name(), ".remote-") ||
			!strings.HasSuffix(entry.Name(), ".part") {
			continue
		}
		path, err := m.artifactPath(entry.Name())
		if err != nil {
			continue
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (m *Manager) artifactPath(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("empty artifact name")
	}
	if filepath.Base(name) != name || strings.ContainsAny(name, `/\`) {
		return "", errors.New("invalid artifact name")
	}
	root, err := filepath.Abs(m.uploadDir)
	if err != nil {
		return "", err
	}
	target, err := filepath.Abs(filepath.Join(root, name))
	if err != nil {
		return "", err
	}
	if target == root || !strings.HasPrefix(target, root+string(os.PathSeparator)) {
		return "", errors.New("artifact escapes upload directory")
	}
	return target, nil
}

type taskError string

func (e taskError) Error() string { return string(e) }

func publicJobError(err error) string {
	var source *SourceError
	if errors.As(err, &source) {
		return source.Message
	}
	var safe taskError
	if errors.As(err, &safe) {
		return safe.Error()
	}
	var validation *ValidationError
	if errors.As(err, &validation) {
		return validation.Error()
	}
	return "后台任务处理失败"
}

func randomID(prefix string) (string, error) {
	var suffix [6]byte
	if _, err := crand.Read(suffix[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf(
		"%s-%d-%s",
		prefix,
		time.Now().UnixNano(),
		hex.EncodeToString(suffix[:]),
	), nil
}

func (m *Manager) discardTelegram(ctx context.Context, job *catalog.RemoteUploadJob) error {
	if job.SourceKind != "telegram" || m.telegramSource == nil {
		return nil
	}
	// A queued cancellation may race a retry. Do not release an acquisition
	// already claimed by the worker; it will resolve its own terminal state.
	m.currentMu.Lock()
	defer m.currentMu.Unlock()
	if m.currentID == job.ID {
		return nil
	}
	if err := persistence.RLockContext(ctx); err != nil {
		return err
	}
	defer persistence.RUnlock()
	err := m.telegramSource.Discard(ctx, job)
	if err != nil {
		applog.Error(ctx, "TG 视频清理失败，将在后续维护中重试", err, applog.Fields{Component: "telegram", Stage: "cleanup"})
	}
	return err
}
func (m *Manager) cleanupAbandonedTelegram(ctx context.Context) error {
	if m.telegramSource == nil {
		return nil
	}
	m.currentMu.Lock()
	defer m.currentMu.Unlock()
	if err := persistence.RLockContext(ctx); err != nil {
		return err
	}
	defer persistence.RUnlock()
	files, err := m.catalog.AbandonedTelegramLocalFiles(ctx)
	if err != nil {
		return err
	}
	for _, file := range files {
		if file.JobID == m.currentID {
			continue
		}
		if err := m.telegramSource.Discard(ctx, &catalog.RemoteUploadJob{ID: file.JobID, SourceKind: "telegram"}); err != nil {
			applog.Error(ctx, "TG 视频清理失败，将在后续维护中重试", err, applog.Fields{Component: "telegram", Stage: "cleanup"})
		}
	}
	return nil
}
