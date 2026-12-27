package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/nianzhibai/91/backend/internal/api"
	"github.com/nianzhibai/91/backend/internal/applog"
	"github.com/nianzhibai/91/backend/internal/auth"
	"github.com/nianzhibai/91/backend/internal/backup"
	"github.com/nianzhibai/91/backend/internal/backuptransfer"
	"github.com/nianzhibai/91/backend/internal/catalog"
	"github.com/nianzhibai/91/backend/internal/config"
	"github.com/nianzhibai/91/backend/internal/crawlerupload"
	"github.com/nianzhibai/91/backend/internal/driveevents"
	"github.com/nianzhibai/91/backend/internal/drives"
	"github.com/nianzhibai/91/backend/internal/drives/scriptcrawler"
	"github.com/nianzhibai/91/backend/internal/fingerprint"
	"github.com/nianzhibai/91/backend/internal/frontend"
	"github.com/nianzhibai/91/backend/internal/httpapi"
	"github.com/nianzhibai/91/backend/internal/mediaimport"
	"github.com/nianzhibai/91/backend/internal/nightly"
	"github.com/nianzhibai/91/backend/internal/onlinesource"
	"github.com/nianzhibai/91/backend/internal/playback"
	"github.com/nianzhibai/91/backend/internal/preview"
	"github.com/nianzhibai/91/backend/internal/proxy"
	"github.com/nianzhibai/91/backend/internal/telegram"
	"github.com/nianzhibai/91/backend/internal/v2"
)

const (
	fingerprintReconcileInterval = time.Minute

	// 近重复阈值统一定义在 mediasim（NearDuplicate* / ContentDuplicate*），
	// 爬虫导入与夜间维护共用同一组常量。

	blacklistSourceDeletePace            = 250 * time.Millisecond
	blacklistSourceDeleteDefaultCooldown = 30 * time.Second
	blacklistSourceDeleteMaxAttempts     = 4
)

func main() {
	if handled, err := runServerCommand(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	// stderr is always kept as the operational log sink. The durable admin log
	// file is attached after configuration paths have been resolved.
	log.SetOutput(applog.Output(os.Stderr, nil))

	cfgPath := applicationConfigPath()
	workingDir, err := os.Getwd()
	if err != nil {
		log.Fatalf("resolve startup directory: %v", err)
	}
	fileConfig, cfg, err := loadApplicationConfig(cfgPath, workingDir)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	// A restore is activated before SQLite is opened. The switch itself only
	// uses same-directory renames; opening and migrating the restored catalog
	// below is the commit check. If that check fails, every switched path is
	// returned to its pre-restore value.
	dataRoot := cfg.Storage.DataDir
	_, pendingRestoreStatErr := os.Stat(backup.PendingMarkerPath(dataRoot))
	pendingRestoreAtStartup := pendingRestoreStatErr == nil
	appliedRestore, err := backup.ApplyConfiguredRestore(dataRoot, cfg.Storage.DBPath, cfg.V2.DatabasePath, fileConfig.V2.IsolatedPreview)
	if err != nil {
		log.Fatalf("apply pending restore: %v", err)
	}
	// Reload after either applying a restore or resuming an interrupted
	// rollback. The config read before ApplyPendingRestore may have belonged to
	// the opposite side of the directory switch.
	if appliedRestore != nil || pendingRestoreAtStartup {
		fileConfig, cfg, err = loadApplicationConfig(cfgPath, workingDir)
		if err != nil {
			if appliedRestore != nil {
				if rollbackErr := backup.RollbackAppliedRestore(appliedRestore, err); rollbackErr != nil {
					log.Fatalf("reload restored config: %v (rollback failed: %v)", err, rollbackErr)
				}
				log.Fatalf("reload restored config: %v; old data restored", err)
			}
			log.Fatalf("reload config after restore rollback: %v", err)
		}
	}

	logStore := openRuntimeLogs(cfg.Logging)
	if logStore != nil {
		defer func() {
			if err := logStore.Close(); err != nil {
				fmt.Fprintf(os.Stderr, "close runtime log: %s\n", applog.Redact(err.Error()))
			}
		}()
	}
	if err := os.MkdirAll(filepath.Dir(cfg.Storage.DBPath), 0o755); err != nil {
		log.Fatalf("mkdir db dir: %v", err)
	}
	if err := os.MkdirAll(cfg.Storage.LocalPreviewDir, 0o755); err != nil {
		log.Fatalf("mkdir preview dir: %v", err)
	}
	assetLease, err := acquireAssetDirectoryLease(cfg.Storage.LocalPreviewDir, cfg.Storage.DBPath)
	if err != nil {
		log.Fatalf("acquire generated asset directory lease: %v", err)
	}
	defer func() {
		if closeErr := assetLease.Close(); closeErr != nil {
			log.Printf("release generated asset directory lease: %v", closeErr)
		}
	}()

	cat, err := openStartupCatalog(context.Background(), cfg.Storage, appliedRestore)
	if err != nil {
		log.Fatalf("open startup catalog: %v", err)
	}
	defer cat.Close()
	if err := cat.ConfigureUserStorage(cfg.V2.DatabasePath); err != nil {
		log.Fatalf("configure user storage: %v", err)
	}
	configManager, err := config.NewManager(cfgPath)
	if err != nil {
		log.Fatalf("configure config manager: %v", err)
	}
	if err := migrateApplicationConfig(context.Background(), cat, configManager); err != nil {
		log.Fatalf("migrate config.yaml: %v", err)
	}
	fileConfig, cfg, err = loadApplicationConfig(cfgPath, workingDir)
	if err != nil {
		log.Fatalf("reload migrated config: %v", err)
	}

	app := &App{
		cfg:                cfg,
		cat:                cat,
		configManager:      configManager,
		registry:           proxy.NewRegistry(),
		workers:            make(map[string]*preview.Worker),
		thumbWorkers:       make(map[string]*preview.ThumbWorker),
		fingerprintWorkers: make(map[string]*fingerprint.Worker),
		scriptCrawlers:     make(map[string]*scriptcrawler.Crawler),
	}
	app.proxy = proxy.New(app.registry)
	app.proxy.SetAllowForcedRelay(cfg.Proxy.AllowsForcedRelay())
	app.proxy.SetStreamStatusReporter(app.recordPlaybackDriveStatus)
	app.crawlerUploader = crawlerupload.New(crawlerupload.Config{
		Catalog:          cat,
		Registry:         app.registry,
		GetDrive:         app.activeDriveConfig,
		PreviewEnabled:   app.previewEnabled,
		CommonThumbDir:   app.commonThumbsDir(),
		OnUploadProgress: app.updateCrawlerUploadProgress,
	})

	// 初始化本地内置盘；外部云盘放到 HTTP 服务启动后异步挂载，避免上游
	// 登录态校验拖慢端口监听。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := configManager.SetApply(func(settings config.LiveSettings) error {
		return app.applyLiveConfig(ctx, settings)
	}); err != nil {
		log.Fatalf("apply initial live configuration: %v", err)
	}

	app.loadTheme(ctx)
	if !cfg.V2.IsolatedPreview {
		legacyCrawlerStats, err := app.cleanupLegacyDeletedCrawlers(ctx)
		if err != nil {
			log.Printf(
				"[scriptcrawler-maintenance] cleanup incomplete removed_crawlers=%d removed_videos=%d: %v",
				legacyCrawlerStats.RemovedCrawlers,
				legacyCrawlerStats.RemovedVideos,
				err,
			)
		} else if legacyCrawlerStats.RemovedCrawlers > 0 {
			log.Printf(
				"[scriptcrawler-maintenance] removed legacy deleted crawlers=%d videos=%d",
				legacyCrawlerStats.RemovedCrawlers,
				legacyCrawlerStats.RemovedVideos,
			)
		}
		if orphans, err := app.cat.ListVideosWithMissingDrive(ctx); err != nil {
			log.Printf("[catalog-maintenance] inspect orphan drive videos: %v", err)
		} else if len(orphans) > 0 {
			log.Printf(
				"[catalog-maintenance] preserved %d videos with missing drive metadata; assets are removed only by an explicit drive deletion",
				len(orphans),
			)
		}
		if err := app.attachLocalUpload(ctx); err != nil {
			log.Printf("[local-upload] attach failed: %v", err)
		}
		if err := app.cleanupTelegramUploadSources(ctx); err != nil {
			log.Printf("[telegram-upload] startup source cleanup: %v", err)
		}
		go app.runFingerprintReconciler(ctx)
		go app.runDeletedVideoAssetCleanup(ctx)
	}

	onlineCookieStore, err := onlinesource.NewCookieStore(cfg.Storage.DataDir)
	if err != nil {
		log.Fatalf("configure online-source credentials: %v", err)
	}
	sources := fileConfig.OnlineSources
	if cfg.V2.IsolatedPreview {
		sources = nil
	}
	onlineRegistry, onlineProblems := onlinesource.NewRegistry(
		sources,
		filepath.Dir(cfgPath),
		cfg.Storage.DataDir,
	)
	onlineRegistry.SetCookieStore(onlineCookieStore)
	for _, problem := range onlineProblems {
		log.Printf("[online-source] skipped: %v", problem)
	}
	if onlineRegistry.Len() > 0 {
		log.Printf("[online-source] mounted %d source(s)", onlineRegistry.Len())
	}
	onlineSessions := onlinesource.NewSessionStore()

	telegramService := telegram.NewIntegration(cat, configManager, app.localUploadDir(), cfg.RemoteUpload.DiskReserveBytes)
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = telegramService.Shutdown(shutdownCtx)
	}()

	var v2Video *v2.VideoService
	var v2Admin *v2.AdminStore
	remoteUploader, err := mediaimport.New(mediaimport.Config{
		IngestRoot: cfg.V2.IngestRoot,
		CheckBinding: func(ctx context.Context, rel, target string) (bool, error) {
			if cfg.V2.IsolatedPreview || v2Admin == nil {
				return false, nil
			}
			var play func(context.Context, string, string) error
			if v2Video != nil {
				play = v2Video.CheckVisibleVideo
			}
			return v2Admin.CheckDownloadBinding(ctx, cfg.V2.IngestRoot, rel, target, play)
		},
		CheckDownloadDir: func(ctx context.Context, dir string) bool {
			return !cfg.V2.IsolatedPreview && v2Admin != nil && v2Video != nil && v2Admin.DownloadDirMatches(ctx, cfg.V2.IngestRoot, dir)
		},
		IngestDownload: func(ctx context.Context, target string, rebind bool, verify func(*os.File) error) error {
			if cfg.V2.IsolatedPreview || v2Admin == nil || v2Video == nil {
				return v2.ErrIngestUnavailable
			}
			work, item, err := v2Admin.AdmitDownload(ctx, cfg.V2.IngestRoot, target, rebind, verify)
			if err != nil {
				return err
			}
			return v2Video.CheckVisibleVideo(ctx, work, item)
		},
		TelegramSource: telegramService,
		Catalog:        cat,
		UploadDir:      app.localUploadDir(),
		FFmpegPath:     cfg.Preview.FFmpegPath,
		FFprobePath:    cfg.Preview.FFprobePath,
		DiskReserve:    cfg.RemoteUpload.DiskReserveBytes,
		IdleTimeout:    time.Duration(cfg.RemoteUpload.IdleTimeoutSeconds) * time.Second,
		ResolveOnlinePlay: func(
			requestCtx context.Context,
			sourceID, episodeID string,
		) (onlinesource.PlayResult, error) {
			source, ok := onlineRegistry.Get(sourceID)
			if !ok {
				return onlinesource.PlayResult{}, errors.New("在线源不存在")
			}
			return source.ResolvePlay(requestCtx, episodeID)
		},
		OnlineSourceLabel: func(sourceID string) (string, bool) {
			source, ok := onlineRegistry.Get(sourceID)
			if !ok {
				return "", false
			}
			return source.Name(), true
		},
		ResolveUploadDestination: func(requestCtx context.Context, driveID, dirID string) (mediaimport.UploadDestination, error) {
			return app.resolveRemoteUploadDestination(requestCtx, driveID, dirID)
		},
		DefaultUploadDestination: func(requestCtx context.Context) (mediaimport.UploadDestination, error) {
			return app.defaultRemoteUploadDestination(requestCtx)
		},
		OnVideoUploaded: func(v *catalog.Video) {
			app.enqueueUploadedVideo(ctx, v)
		},
	})
	if err != nil {
		log.Fatalf("configure remote upload: %v", err)
	}
	playbackService, err := playback.New(playback.Config{
		Catalog:     cat,
		UploadDir:   app.localUploadDir(),
		AssetDir:    filepath.Join(cfg.Storage.DataDir, "playback"),
		FFmpegPath:  cfg.Preview.FFmpegPath,
		FFprobePath: cfg.Preview.FFprobePath,
		ResolveStream: func(
			requestCtx context.Context,
			driveID, fileID string,
			header http.Header,
		) (*drives.StreamLink, error) {
			return app.proxy.ResolveStreamLink(requestCtx, driveID, fileID, header)
		},
	})
	if err != nil {
		log.Fatalf("configure playback compatibility: %v", err)
	}

	authr := &auth.Authenticator{Catalog: cat}
	versionFilePath := strings.TrimSpace(os.Getenv("VIDEO_VERSION_FILE"))
	if versionFilePath == "" {
		versionFilePath = filepath.Join(filepath.Dir(cfgPath), ".version")
	}
	imageVersion := strings.TrimSpace(os.Getenv("VIDEO_IMAGE_VERSION"))
	appVersion := imageVersion
	if appVersion == "" {
		appVersion = readVersionFile(versionFilePath)
	}
	var backupManager *backup.Manager
	var backupTransferManager *backuptransfer.Manager
	if !fileConfig.V2.IsolatedPreview {
		backupManager, err = backup.NewManager(backup.Config{
			Catalog:           cat,
			TelegramFilesRoot: func() string { return configManager.TelegramSettings().LocalFilesRoot },
			AppConfig:         fileConfig,
			RuntimeStorage:    cfg.Storage,
			ConfigPath:        cfgPath,
			AppVersion:        appVersion,
			RestartManaged:    restartIsManaged(),
		})
		if err != nil {
			log.Fatalf("configure backup service: %v", err)
		}
		backupManager.Start(ctx)
		defer backupManager.Close()
		backupTransferManager, err = backuptransfer.New(backuptransfer.Config{
			Backups: backupManager,
			RootDir: filepath.Join(cfg.Storage.DataDir, "backups", ".peer-transfer"),
		})
		if err != nil {
			log.Fatalf("configure backup transfer service: %v", err)
		}
		backupTransferManager.Start(ctx)
		defer func() {
			shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer shutdownCancel()
			if err := backupTransferManager.Shutdown(shutdownCtx); err != nil {
				log.Printf("[backup-transfer] shutdown: %v", err)
			}
		}()

	}
	var v2Store *v2.Store
	var v2Images *v2.ImageService
	var v2VideoCards *v2.VideoCardService
	if cfg.V2.DatabasePath != "" {
		store, err := v2.Open(cfg.V2.DatabasePath)
		if err != nil {
			log.Printf("[v2] read-only store disabled: %v", err)
		} else {
			v2Store = store
			defer v2Store.Close()
			log.Printf("[v2] display store mounted")
			if cfg.V2.MediaRoot != "" {
				images, err := v2.NewImageService(cfg.V2.MediaRoot, v2.ImageOptions{})
				if err != nil {
					log.Printf("[v2] image service disabled: %v", err)
				} else {
					v2Images = images
					defer v2Images.Close()
					log.Printf("[v2] read-only media root mounted")
				}
				playbackDir := filepath.Join(cfg.Storage.DataDir, "playback")
				video, err := v2.NewVideoService(
					v2Store,
					cfg.V2.MediaRoot,
					playbackDir,
					cfg.Preview.FFmpegPath,
					cfg.Preview.FFprobePath,
					v2.VideoServiceOptions{Stream: v2.StreamOptions{
						HardwareAcceleration:       cfg.V2.Playback.HardwareAcceleration,
						MaxConcurrentTranscodes:    cfg.V2.Playback.MaxConcurrentTranscodes,
						CacheMaxBytes:              cfg.V2.Playback.CacheMaxBytes,
						CacheMaxEntries:            cfg.V2.Playback.CacheMaxEntries,
						SegmentSeconds:             cfg.V2.Playback.SegmentSeconds,
						StartupTimeoutSeconds:      cfg.V2.Playback.StartupTimeoutSeconds,
						SessionIdleSeconds:         cfg.V2.Playback.SessionIdleSeconds,
						CacheDir:                   cfg.V2.Playback.CacheDir,
						HoverWidth:                 cfg.V2.Playback.HoverWidth,
						HoverSeconds:               cfg.V2.Playback.HoverSeconds,
						IdlePrewarm:                cfg.V2.Playback.IdlePrewarm,
						IdlePrewarmMaxItems:        cfg.V2.Playback.IdlePrewarmMaxItems,
						IdlePrewarmIntervalSeconds: cfg.V2.Playback.IdlePrewarmIntervalSeconds,
					}},
				)
				if err != nil {
					log.Printf("[v2] video playback disabled: %v", err)
				} else {
					v2Video = video
					defer v2Video.Close()
					log.Printf("[v2] authenticated video playback mounted")
				}
				videoCacheDir := cfg.V2.VideoCacheDir
				if videoCacheDir == "" {
					videoCacheDir = filepath.Join(cfg.Storage.DataDir, "v2-video-cache")
				}
				cards, err := v2.NewVideoCardService(v2Store, v2Video, v2Images, v2.VideoCardOptions{
					CacheDir:         videoCacheDir,
					LegacyPreviewDir: cfg.Storage.LocalPreviewDir,
					FFmpegPath:       cfg.Preview.FFmpegPath,
					FFprobePath:      cfg.Preview.FFprobePath,
					MaxConcurrency:   2,
				})
				if err != nil {
					log.Printf("[v2] per-item video cards disabled: %v", err)
				} else {
					v2VideoCards = cards
					log.Printf("[v2] per-item video covers and duration metadata mounted")
				}
			}
		}
	}

	if cfg.V2.DatabasePath != "" {
		adminStore, err := v2.OpenAdmin(cfg.V2.DatabasePath, cfg.V2.MediaRoot)
		if err != nil && cfg.V2.MediaRoot != "" {
			adminStore, err = v2.OpenAdmin(cfg.V2.DatabasePath, "")
		}
		if err != nil {
			log.Printf("[v2] media library management disabled: %v", err)
		} else {
			videoCacheDir := cfg.V2.VideoCacheDir
			if videoCacheDir == "" {
				videoCacheDir = filepath.Join(cfg.Storage.DataDir, "v2-video-cache")
			}
			adminStore.SetVideoCoverOptions(v2.VideoCardOptions{
				CacheDir:         videoCacheDir,
				LegacyPreviewDir: cfg.Storage.LocalPreviewDir,
				FFmpegPath:       cfg.Preview.FFmpegPath,
				FFprobePath:      cfg.Preview.FFprobePath,
			})
			adminStore.ConfigureDuplicates(cfg.Storage.DataDir, v2Video, api.DuplicateSpaceAvailable)
			v2Admin = adminStore
			defer v2Admin.Close()
			log.Printf("[v2] media library management mounted")
		}
	}
	if !cfg.V2.IsolatedPreview {
		if err := remoteUploader.Start(ctx); err != nil {
			log.Fatalf("start remote upload: %v", err)
		}
		telegramService.SetWake(remoteUploader.Wake)
		telegramService.Start(ctx)
	}

	apiServer := &api.Server{
		Catalog:      cat,
		V2:           v2Store,
		V2Images:     v2Images,
		V2Video:      v2Video,
		V2VideoCards: v2VideoCards,
		Proxy:        app.proxy,
		LocalDir:     cfg.Storage.LocalPreviewDir,
		UploadDir:    app.localUploadDir(),
		OnVideoUploaded: func(v *catalog.Video) {
			app.enqueueUploadedVideo(ctx, v)
		},
		RemoteUploads: remoteUploader,
		Playback:      playbackService,
		// 前台「不再展示」走拉黑逻辑：删记录 + 删本地封面/预览 + 写墓碑，
		// 保留网盘源文件（deleteSource=false）。后续任务不再入库；可重新发现的
		// 普通网盘/爬虫来源可在后台解除墓碑，操作本身不会立即触发扫盘或爬取。
		OnHideVideo: func(reqCtx context.Context, videoID string) error {
			_, err := app.deleteVideo(reqCtx, videoID, false)
			return err
		},
		GetTheme:           func() string { return app.Theme() },
		GetPreviewEnabled:  app.previewEnabled,
		GetIsolatedPreview: func() bool { return cfg.V2.IsolatedPreview },
	}
	if !cfg.V2.IsolatedPreview {
		apiServer.OnlineSources = onlineRegistry
		apiServer.OnlineSessions = onlineSessions
		apiServer.OnlineRelay = onlinesource.NewRelay(onlineSessions)
		if err := apiServer.StartOnlineDetailJobs(ctx); err != nil {
			log.Fatalf("initialize online detail jobs: %v", err)
		}
		defer apiServer.CloseOnlineDetailJobs()
	}
	app.onTagsChanged = apiServer.InvalidateTagCache

	adminServer := &api.AdminServer{
		PerformanceSource:      apiServer,
		Telegram:               telegramService,
		Imports:                remoteUploader,
		Catalog:                cat,
		Auth:                   authr,
		Backups:                backupManager,
		BackupTransfers:        backupTransferManager,
		Logs:                   logStore,
		ConfigManager:          configManager,
		OnlineSources:          onlineRegistry,
		CookieStore:            onlineCookieStore,
		OnlineSourceDir:        filepath.Join(cfg.Storage.DataDir, "online-sources"),
		OnlineSourceTempRoot:   cfg.Storage.DataDir,
		V2Admin:                v2Admin,
		V2IngestRoot:           cfg.V2.IngestRoot,
		RemoteUploads:          remoteUploader,
		ResolveTaskHref:        apiServer.ResolveOnlineLocalTaskHref,
		GetIsolatedPreview:     func() bool { return cfg.V2.IsolatedPreview },
		GPU:                    app.generationHardware(),
		VersionFilePath:        versionFilePath,
		ImageVersion:           imageVersion,
		LocalPreviewDir:        cfg.Storage.LocalPreviewDir,
		BeginDriveConfigUpdate: app.beginDriveConfigUpdate,
		OnDriveRuntimeConfigChanged: func(driveID string) error {
			return app.reloadDriveRuntime(ctx, driveID)
		},
		OnPrepareDriveDelete: func(deleteCtx context.Context, driveID string) error {
			app.cancelDriveTasks(ctx, driveID)
			return app.waitDriveTasksStopped(deleteCtx, driveID)
		},
		OnDriveDeleteCleanup: func(cleanupCtx context.Context, driveID string) (int, error) {
			return app.cleanupDriveVideosForDelete(cleanupCtx, driveID)
		},
		OnDriveRemoved: func(driveID string) {
			app.detachDrive(driveID)
		},
		OnScanRequested: func(requestCtx context.Context, driveID string) bool {
			taskCtx := applog.WithFields(ctx, applog.ContextFields(requestCtx))
			// 爬虫类 drive 的"重扫"等同于手动触发一次爬取；其它 drive 走标准 scan
			isScriptCrawler := false
			if d, err := app.cat.GetDrive(ctx, driveID); err == nil && d != nil {
				isScriptCrawler = d.Kind == scriptcrawler.Kind
			}
			if isScriptCrawler {
				return app.scheduleScriptCrawlerCrawl(taskCtx, driveID)
			}
			return app.scheduleScan(taskCtx, driveID)
		},
		OnCrawlerRunRequested: func(requestCtx context.Context, driveID string) (string, error) {
			return app.startScriptCrawlerCrawl(applog.WithFields(ctx, applog.ContextFields(requestCtx)), driveID)
		},
		OnCrawlerTaskCancel: func(driveID, taskID string) bool {
			app.mu.Lock()
			crawler := app.scriptCrawlers[driveID]
			app.mu.Unlock()
			return crawler != nil && crawler.CancelTask(taskID)
		},
		OnCrawlerUploadRequested: func(driveID string) (bool, string) {
			return app.scheduleManualCrawlerUploadMigration(ctx, driveID)
		},
		OnStopDriveTasks: func(driveID string) bool {
			return app.stopDriveTasks(ctx, driveID)
		},
		OnStopAllTasks: func() int {
			return app.stopAllDriveTasks(ctx)
		},
		OnRegenPreview: func(videoID string) {
			go app.regenPreview(ctx, videoID)
		},
		OnRegenAllPreviews: func() {
			go app.regenAllPreviews(ctx)
		},
		OnDriveGenerationRequested: func(reqCtx context.Context, driveID string, kind api.DriveGenerationKind) (api.DriveGenerationResult, error) {
			return app.requestDriveGeneration(reqCtx, ctx, driveID, kind)
		},
		OnDeleteVideo: func(reqCtx context.Context, videoID string, deleteSource bool) (api.DeleteVideoResult, error) {
			return app.deleteVideo(reqCtx, videoID, deleteSource)
		},
		OnStartBlacklistSourceDelete: func(req api.BlacklistSourceDeleteRequest) bool {
			return app.startBlacklistSourceDelete(ctx, req)
		},
		GetBlacklistSourceDeleteStatus: func() api.BlacklistSourceDeleteStatus {
			return app.blacklistSourceDeleteStatus()
		},
		OnRemoveBlacklist: func(reqCtx context.Context, videoID string) error {
			return app.restoreDeletedVideo(reqCtx, videoID)
		},
		OnStartTagRetag: func() bool {
			return app.startTagRetag(ctx)
		},
		OnTagsChanged: apiServer.InvalidateTagCache,
		GetTagJobStatus: func() api.TagJobStatus {
			return app.tagJobStatus()
		},
		GetDriveGenerationStatus: app.driveGenerationStatus,
		GetDriveGenerationStatuses: func() map[string]api.DriveGenerationStatuses {
			return app.driveGenerationStatuses()
		},
		GetPreviewGenerationVideoIDs: func() map[string]bool {
			return app.previewGenerationVideoIDs()
		},
		GetTheme: func() string { return app.Theme() },
		SetTheme: func(theme string) error {
			return app.SetTheme(ctx, theme)
		},
		OnRunScanAllJob: func() bool {
			if app.nightlyRunner != nil {
				return app.nightlyRunner.TriggerScanAll()
			}
			return false
		},
		GetNightlyJobStatus: func() api.NightlyJobStatus {
			return app.nightlyJobStatus()
		},
		ListDriveDirChildren: func(reqCtx context.Context, driveID, parentID string) ([]api.DriveDirEntry, error) {
			return app.listDriveDirChildren(reqCtx, driveID, parentID)
		},
		ListUploadDestinations: func(reqCtx context.Context) ([]api.UploadDestinationOption, error) {
			return app.listRemoteUploadDestinations(reqCtx)
		},
		GetUploadDestination: func(reqCtx context.Context) (api.UploadDestinationState, error) {
			return app.getRemoteUploadDestinationState(reqCtx)
		},
		SetUploadDestination: func(reqCtx context.Context, driveID, dirID string) (api.UploadDestinationState, error) {
			return app.setRemoteUploadDestination(reqCtx, driveID, dirID)
		},
		ListUploadDestinationDirs: func(reqCtx context.Context, driveID, parentID string) ([]api.DriveDirEntry, error) {
			return app.listRemoteUploadDestinationDirs(reqCtx, driveID, parentID)
		},
	}

	r := chi.NewRouter()
	if cfg.V2.IsolatedPreview {
		r.Use(api.IsolatedPreviewPolicy)
	}
	accessLogger := log.New(
		os.Stdout,
		"",
		log.LstdFlags,
	)
	r.Use(requestLogMiddleware(accessLogger, log.Default(), logStore))
	r.Use(responseCompressionMiddleware)
	r.Use(middleware.Recoverer)
	r.Use(corsMiddleware(cfg.Server.AllowedOrigins))

	apiServer.RegisterRoutes(r, authr)
	builtinFrontend, _ := resolveFrontendDir()
	frontendManager, err := frontend.New(cfg.Storage.DataDir, builtinFrontend, httpapi.Version)
	if err != nil {
		log.Fatalf("prepare frontend storage: %v", err)
	}
	if builtinFrontend != "" {
		if _, err := os.Stat(filepath.Join(builtinFrontend, "frontend.json")); err == nil {
			if err := frontendManager.RetainBuiltin(); err != nil {
				log.Fatalf("retain bundled frontend: %v", err)
			}
		}
	}
	adminServer.Frontend = frontendManager
	adminServer.Register(r)
	if err := mountFrontend(r, frontendManager); err != nil {
		log.Fatal(err)
	}

	// 凌晨流水线：每天按后台可热更新的 HH:mm + IANA 时区触发一次，依次运行以下阶段：
	//   Phase 1 并行扫所有非爬虫 / localupload 网盘 + 跳过策略/缺失确认清理 + 入队封面/预览视频
	//   Phase 1b 对账本地封面/预览文件 + 将丢失资产重置入队并等待补生成
	//   Phase 2 脚本爬虫 + 入队预览视频
	//   Phase 3 爬虫本地视频 → 云盘上传
	//   Phase 4 扫描爬虫本地目录并恢复已取消拉黑的视频
	//   Phase 5 全库重复视频维护：精确指纹去重 + 标题/时长/封面近似去重
	// 每个存储在自身资源生成完成后补全缺失时长，各存储独立推进。
	// 标签匹配不在夜间流水线中全库重算；新视频入库和管理员修改标签规则时按事件刷新。
	// admin "扫描所有网盘" 使用同一个 Runner 的独立 scan-all 模式，只运行
	// 云盘扫描、本地资产对账和全库重复维护，不触发爬虫、迁移或恢复，也不占用当天的定时执行标记。
	liveSettings := app.liveConfigSettings()
	app.nightlyRunner = nightly.New(nightly.Config{
		OnStatusChanged:             func() { cat.DriveEvents().Notify("", true, driveevents.ActivityChanged) },
		Settings:                    cat,
		Disabled:                    liveSettings.NightlyDisabled,
		StartTime:                   liveSettings.NightlyStartTime,
		Timezone:                    liveSettings.NightlyTimezone,
		ListScanTargets:             app.listScanTargetIDs,
		RunScan:                     app.runScan,
		ListCrawlerDrives:           app.listCrawlerDriveIDs,
		RunCrawlerCrawl:             app.runScriptCrawlerCrawl,
		WaitPreviewQueuesIdle:       app.waitAllPreviewQueuesIdle,
		RunLocalAssetReconciliation: app.reconcileLocalGeneratedAssets,

		RunTelegramUpload: app.runTelegramUploadMigration,

		RunDedupeAssetCleanup: app.cleanupDuplicateVideoAssets,
	})
	if !cfg.V2.IsolatedPreview {
		go configManager.Watch(ctx)
		go app.nightlyRunner.Run(ctx)
	}

	srv := &http.Server{
		Addr:    cfg.Server.Listen,
		Handler: r,
	}
	listener, err := net.Listen("tcp", cfg.Server.Listen)
	if err != nil {
		log.Fatalf("listen %s: %v", cfg.Server.Listen, err)
	}
	go func() {
		log.Printf("91 backend listening on %s", cfg.Server.Listen)
		if err := srv.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}()
	if !cfg.V2.IsolatedPreview {
		go app.attachExistingDrives(ctx)
		go app.runStartupThumbnailNormalization(ctx)
		go app.migrateHiddenVideosToTombstone(ctx)
	}

	// 等待退出信号或恢复任务要求的受控重启。
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	restoreRestart := false
	select {
	case <-sigs:
	case <-backupManager.RestartRequested():
		restoreRestart = true
	}
	signal.Stop(sigs)
	log.Println("shutting down...")
	cancel()
	shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutCancel()
	_ = srv.Shutdown(shutCtx)
	remoteShutCtx, remoteShutCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer remoteShutCancel()
	if err := remoteUploader.Shutdown(remoteShutCtx); err != nil {
		log.Printf("[remote-upload] shutdown: %v", err)
	}
	if restoreRestart {
		// Keep the restore maintenance barrier held until process exit. Releasing
		// it here would let canceled background workers write after the target
		// snapshot that is about to replace the live database.
		log.Printf("[restore] pending restore staged; exiting with restart code %d", backup.RestartExitCode)
		os.Exit(backup.RestartExitCode)
	}
	backupManager.Close()
}

func openRuntimeLogs(cfg config.Logging) *applog.Store {
	if !cfg.IsFileEnabled() {
		return nil
	}
	store, err := applog.Open(applog.Config{
		Directory: cfg.Directory, MaxLineBytes: applog.DefaultMaxLineBytes,
		MaxFileSizeBytes:  int64(cfg.MaxFileSizeMB) * 1024 * 1024,
		MaxTotalSizeBytes: int64(cfg.MaxTotalSizeMB) * 1024 * 1024,
	})
	if err != nil {
		log.Printf("[logging] file logging unavailable: %v", err)
		return nil
	}
	log.SetOutput(applog.Output(os.Stderr, store))
	log.Printf("[logging] durable runtime log enabled dir=%s max_file_mb=%d max_total_mb=%d", store.Directory(), cfg.MaxFileSizeMB, cfg.MaxTotalSizeMB)
	return store
}

func loadApplicationConfig(path, workingDir string) (*config.Config, *config.Config, error) {
	fileConfig, err := config.Load(path)
	if err != nil {
		return nil, nil, err
	}
	runtimeStorage, err := config.ResolveStoragePaths(fileConfig.Storage, workingDir)
	if err != nil {
		return nil, nil, err
	}
	runtimeConfig := *fileConfig
	runtimeConfig.Storage = runtimeStorage
	runtimeLogging, err := config.ResolveLoggingPaths(fileConfig.Logging, workingDir)
	if err != nil {
		return nil, nil, err
	}
	runtimeConfig.Logging = runtimeLogging
	runtimeV2, err := config.ResolveV2Paths(fileConfig.V2, workingDir)
	if err != nil {
		return nil, nil, err
	}
	runtimeConfig.V2 = runtimeV2
	runtimeConfig.V2.IsolatedPreview = fileConfig.V2.IsolatedPreview
	return fileConfig, &runtimeConfig, nil
}

// Convert legacy file references before workers, asset maintenance or HTTP
// handlers can observe paths tied to the previous deployment directory.
func openApplicationCatalog(storage config.Storage) (*catalog.Catalog, error) {
	cat, err := catalog.Open(storage.DBPath)
	if err != nil {
		return nil, err
	}
	changed, err := cat.MigrateManagedPaths(context.Background(), storage.LocalPreviewDir)
	if err != nil {
		_ = cat.Close()
		return nil, fmt.Errorf("convert managed file references: %w", err)
	}
	if changed > 0 {
		log.Printf("[storage] converted %d catalog records to portable file references", changed)
	}
	return cat, nil
}

func readVersionFile(path string) string {
	data, err := os.ReadFile(strings.TrimSpace(path))
	if err != nil {
		return ""
	}
	line := strings.SplitN(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n", 2)[0]
	return strings.TrimSpace(line)
}

func restartIsManaged() bool {
	if raw := strings.TrimSpace(os.Getenv("VIDEO_RESTART_MANAGED")); raw != "" {
		return parseBoolDefault(raw, false)
	}
	if strings.TrimSpace(os.Getenv("INVOCATION_ID")) != "" {
		return true
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	return false
}

func runHashPasswordCommand(r io.Reader, w io.Writer) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("read password: %w", err)
	}
	password := strings.TrimRight(string(data), "\r\n")
	if err := auth.ValidateNewPassword(password); err != nil {
		return err
	}
	hashed, err := auth.HashPassword(password)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	_, err = fmt.Fprintln(w, hashed)
	return err
}
