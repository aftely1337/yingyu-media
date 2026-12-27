package playback

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nianzhibai/91/backend/internal/catalog"
	"github.com/nianzhibai/91/backend/internal/drives"
	"github.com/nianzhibai/91/backend/internal/drives/localupload"
	"github.com/nianzhibai/91/backend/internal/localpath"
)

const (
	StatusDirect     = catalog.PlaybackAssetDirect
	StatusProcessing = catalog.PlaybackAssetProcessing
	StatusReady      = catalog.PlaybackAssetReady
	StatusFailed     = catalog.PlaybackAssetFailed

	defaultGenerationTimeout = 6 * time.Hour
)

var ErrMetadataPending = errors.New("playback: original media metadata is pending")

type StreamResolver func(context.Context, string, string, http.Header) (*drives.StreamLink, error)

// Asset is the playback state persisted for one immutable source signature.
// It is independent of the legacy catalog so V2 can reuse the same probe and
// conversion pipeline without writing rows into the old database.
type Asset struct {
	ID              string
	SourceSignature string
	LocalPath       string
	Status          string
	ErrorMessage    string
}

// AssetStore persists playback asset state keyed by source identity and
// signature. Implementations must return sql.ErrNoRows when no row exists.
type AssetStore interface {
	GetPlaybackAsset(ctx context.Context, id, signature string) (*Asset, error)
	UpsertPlaybackAsset(ctx context.Context, asset *Asset) error
}

type catalogAssetStore struct {
	catalog *catalog.Catalog
}

func (s catalogAssetStore) GetPlaybackAsset(ctx context.Context, id, signature string) (*Asset, error) {
	asset, err := s.catalog.GetVideoPlaybackAsset(ctx, id, signature)
	if err != nil {
		return nil, err
	}
	return &Asset{
		ID:              asset.VideoID,
		SourceSignature: asset.SourceSignature,
		LocalPath:       asset.LocalPath,
		Status:          asset.Status,
		ErrorMessage:    asset.ErrorMessage,
	}, nil
}

func (s catalogAssetStore) UpsertPlaybackAsset(ctx context.Context, asset *Asset) error {
	if asset == nil {
		return errors.New("playback: asset is nil")
	}
	return s.catalog.UpsertVideoPlaybackAsset(ctx, &catalog.VideoPlaybackAsset{
		VideoID:         asset.ID,
		SourceSignature: asset.SourceSignature,
		LocalPath:       asset.LocalPath,
		Status:          asset.Status,
		ErrorMessage:    asset.ErrorMessage,
	})
}

type Config struct {
	Catalog       *catalog.Catalog
	Assets        AssetStore
	UploadDir     string
	AssetDir      string
	FFmpegPath    string
	FFprobePath   string
	ResolveStream StreamResolver
}

type Service struct {
	assets        AssetStore
	uploadDir     string
	assetDir      string
	ffmpegPath    string
	ffprobePath   string
	resolveStream StreamResolver

	mu       sync.Mutex
	active   map[string]struct{}
	metadata map[string]*originalMetadata
}

type originalMetadata struct {
	signature string
	done      chan struct{}
	mediaType string
	err       error
}

type Result struct {
	Status    string
	Signature string
	LocalPath string
	MediaType string
	Error     string
}

func New(cfg Config) (*Service, error) {
	if cfg.Assets == nil {
		if cfg.Catalog == nil {
			return nil, errors.New("playback: catalog or asset store is required")
		}
		cfg.Assets = catalogAssetStore{catalog: cfg.Catalog}
	}
	cfg.UploadDir = strings.TrimSpace(cfg.UploadDir)
	if cfg.Catalog != nil && cfg.UploadDir == "" {
		return nil, errors.New("playback: upload directory is required")
	}
	if cfg.AssetDir == "" {
		if cfg.UploadDir == "" {
			return nil, errors.New("playback: asset directory is required")
		}
		cfg.AssetDir = filepath.Join(filepath.Dir(cfg.UploadDir), "playback")
	}
	if cfg.FFmpegPath == "" {
		cfg.FFmpegPath = "ffmpeg"
	}
	if cfg.FFprobePath == "" {
		cfg.FFprobePath = "ffprobe"
	}
	if err := os.MkdirAll(cfg.AssetDir, 0o755); err != nil {
		return nil, fmt.Errorf("playback: create asset directory: %w", err)
	}
	return &Service{
		assets:        cfg.Assets,
		uploadDir:     cfg.UploadDir,
		assetDir:      cfg.AssetDir,
		ffmpegPath:    cfg.FFmpegPath,
		ffprobePath:   cfg.FFprobePath,
		resolveStream: cfg.ResolveStream,
		active:        make(map[string]struct{}),
		metadata:      make(map[string]*originalMetadata),
	}, nil
}

// Prepare returns the current browser playback state. The first request for a
// source is intentionally cheap: probing and conversion continue in a
// background task, while callers poll until the state becomes direct, ready,
// or failed.
func (s *Service) Prepare(ctx context.Context, video *catalog.Video) (Result, error) {
	return s.PrepareWithHeader(ctx, video, nil)
}

func (s *Service) PrepareWithHeader(
	ctx context.Context,
	video *catalog.Video,
	header http.Header,
) (Result, error) {
	return s.prepare(ctx, video, header, false)
}

// Retry clears a failed attempt and starts one fresh compatibility job. It is
// intentionally separate from Prepare so status polling cannot accidentally
// create an endless retry loop.
func (s *Service) Retry(ctx context.Context, video *catalog.Video) (Result, error) {
	return s.RetryWithHeader(ctx, video, nil)
}

func (s *Service) RetryWithHeader(
	ctx context.Context,
	video *catalog.Video,
	header http.Header,
) (Result, error) {
	return s.prepare(ctx, video, header, true)
}

// OriginalMediaType advertises otherwise silent audio failures to the browser's
// codec check. Listing sources only probes; conversion requires selecting fallback.
// Slow probes continue across requests without holding up original playback.
func (s *Service) OriginalMediaType(ctx context.Context, video *catalog.Video, header http.Header) (string, error) {
	source, signature, err := s.sourceForVideo(ctx, video, header)
	if err != nil {
		return "", err
	}
	return s.originalMediaTypeFor(ctx, video.ID, source, signature)
}

func (s *Service) OriginalMediaTypeLocal(ctx context.Context, id, localPath string, extra []string) (string, error) {
	source, signature, err := s.localSource(id, localPath, extra)
	if err != nil {
		return "", err
	}
	return s.originalMediaTypeFor(ctx, id, source, signature)
}

func (s *Service) originalMediaTypeFor(ctx context.Context, id string, source mediaSource, signature string) (string, error) {
	key := id + "\x00" + signature
	s.mu.Lock()
	entry := s.metadata[key]
	if entry == nil || entry.signature != signature {
		entry = &originalMetadata{signature: signature, done: make(chan struct{})}
		s.metadata[key] = entry
		go func() {
			probeCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			entry.mediaType, entry.err = s.probeOriginalMediaType(probeCtx, source)
			if entry.err != nil {
				s.mu.Lock()
				if s.metadata[key] == entry {
					delete(s.metadata, key)
				}
				s.mu.Unlock()
			}
			close(entry.done)
		}()
	}
	s.mu.Unlock()
	timer := time.NewTimer(200 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-entry.done:
		return entry.mediaType, entry.err
	case <-ctx.Done():
		return "", ctx.Err()
	case <-timer.C:
		return "", ErrMetadataPending
	}
}

func (s *Service) probeOriginalMediaType(ctx context.Context, source mediaSource) (string, error) {
	probe, err := s.probe(ctx, source)
	if err != nil {
		return "", err
	}
	for _, stream := range probe.Streams {
		if stream.CodecType == "audio" {
			codec := map[string]string{"ac3": "ac-3", "eac3": "ec-3", "dts": "dtsc", "truehd": "mlpa"}[stream.CodecName]
			if codec != "" {
				return `video/mp4; codecs="` + codec + `"`, nil
			}
			break
		}
	}
	return "", nil
}

func (s *Service) prepare(
	ctx context.Context,
	video *catalog.Video,
	header http.Header,
	retry bool,
) (Result, error) {
	if video == nil || strings.TrimSpace(video.ID) == "" {
		return Result{}, errors.New("playback: video is required")
	}
	source, signature, err := s.sourceForVideo(ctx, video, header)
	if err != nil {
		return Result{}, err
	}
	return s.prepareSource(ctx, video.ID, source, signature, retry)
}

// PrepareLocal runs the same probe and conversion pipeline for a validated
// absolute local media path. Callers must resolve the path safely inside their
// own read-only root and pass stable identity parts (for example an inode).
func (s *Service) PrepareLocal(ctx context.Context, id, localPath string, extra []string, retry bool) (Result, error) {
	source, signature, err := s.localSource(id, localPath, extra)
	if err != nil {
		return Result{}, err
	}
	return s.prepareSource(ctx, id, source, signature, retry)
}

func (s *Service) localSource(id, localPath string, extra []string) (mediaSource, string, error) {
	id = strings.TrimSpace(id)
	localPath = strings.TrimSpace(localPath)
	if id == "" {
		return mediaSource{}, "", errors.New("playback: source id is required")
	}
	if localPath == "" || !filepath.IsAbs(localPath) {
		return mediaSource{}, "", errors.New("playback: absolute local path is required")
	}
	info, err := os.Stat(localPath)
	if err != nil {
		return mediaSource{}, "", err
	}
	if info.IsDir() || info.Size() <= 0 {
		return mediaSource{}, "", errors.New("playback: local source is empty")
	}
	parts := append([]string{id, "local"}, extra...)
	signature, err := s.signatureForSource(mediaSource{localPath: localPath}, parts)
	if err != nil {
		return mediaSource{}, "", err
	}
	return mediaSource{localPath: localPath}, signature, nil
}

func (s *Service) prepareSource(
	ctx context.Context,
	id string,
	source mediaSource,
	signature string,
	retry bool,
) (Result, error) {
	asset, err := s.assets.GetPlaybackAsset(ctx, id, signature)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Result{}, err
	}
	if asset != nil {
		switch asset.Status {
		case StatusDirect:
			return Result{
				Status:    StatusDirect,
				Signature: signature,
				MediaType: "video/mp4",
			}, nil
		case StatusReady:
			if path, ok := s.assetPath(asset.LocalPath); ok {
				if info, statErr := os.Stat(path); statErr == nil && info.Mode().IsRegular() && info.Size() > 0 {
					return Result{
						Status:    StatusReady,
						Signature: signature,
						LocalPath: path,
						MediaType: "video/mp4",
					}, nil
				}
			}
		case StatusProcessing:
			if err := s.startSource(id, source, signature); err != nil {
				return Result{}, err
			}
			return Result{Status: StatusProcessing, Signature: signature}, nil
		case StatusFailed:
			if !retry {
				return Result{
					Status:    StatusFailed,
					Signature: signature,
					Error:     asset.ErrorMessage,
				}, nil
			}
		}
	}
	if err := s.startSource(id, source, signature); err != nil {
		return Result{}, err
	}
	return Result{Status: StatusProcessing, Signature: signature}, nil
}

// ServeAsset serves a verified generated asset and preserves the standard
// Range behavior provided by http.ServeFile.
func (s *Service) ServeAsset(w http.ResponseWriter, r *http.Request, path string) error {
	return s.ServeAssetWithCache(w, r, path, "private, max-age=31536000, immutable")
}

// ServeAssetWithCache lets V2 serve a generated asset with no-store caching
// while retaining the same containment and Range checks.
func (s *Service) ServeAssetWithCache(w http.ResponseWriter, r *http.Request, path, cacheControl string) error {
	clean, ok := s.assetPath(path)
	if !ok {
		return errors.New("playback: invalid asset path")
	}
	info, err := os.Stat(clean)
	if err != nil {
		return err
	}
	if info.IsDir() || info.Size() <= 0 {
		return errors.New("playback: asset is empty")
	}
	w.Header().Set("Content-Type", "video/mp4")
	if strings.TrimSpace(cacheControl) != "" {
		w.Header().Set("Cache-Control", cacheControl)
	}
	http.ServeFile(w, r, clean)
	return nil
}

func (s *Service) startSource(id string, source mediaSource, signature string) error {
	key := id + "\x00" + signature
	s.mu.Lock()
	if _, ok := s.active[key]; ok {
		s.mu.Unlock()
		return nil
	}
	s.active[key] = struct{}{}
	s.mu.Unlock()

	asset := &Asset{
		ID:              id,
		SourceSignature: signature,
		Status:          StatusProcessing,
	}
	if err := s.assets.UpsertPlaybackAsset(context.Background(), asset); err != nil {
		s.mu.Lock()
		delete(s.active, key)
		s.mu.Unlock()
		return err
	}
	sourceCopy := mediaSource{localPath: source.localPath, url: source.url, headers: source.headers.Clone()}
	go s.runSource(id, sourceCopy, signature, key)
	return nil
}

func (s *Service) runSource(id string, source mediaSource, signature, key string) {
	defer func() {
		s.mu.Lock()
		delete(s.active, key)
		s.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), defaultGenerationTimeout)
	defer cancel()
	var probe mediaProbe
	var err error
	probe, err = s.probe(ctx, source)
	if err == nil {
		mode := probe.compatibilityMode()
		if mode == conversionDirect {
			err = s.assets.UpsertPlaybackAsset(ctx, &Asset{
				ID:              id,
				SourceSignature: signature,
				Status:          StatusDirect,
			})
			if err != nil {
				log.Printf("[playback] save direct state source=%s: %v", id, err)
			}
			return
		}
		var localPath string
		localPath, err = s.generate(ctx, source, signature, mode)
		if err == nil {
			err = s.assets.UpsertPlaybackAsset(ctx, &Asset{
				ID:              id,
				SourceSignature: signature,
				LocalPath:       localPath,
				Status:          StatusReady,
			})
		}
	}
	if err != nil {
		log.Printf("[playback] prepare failed source=%s: %v", id, err)
		if dbErr := s.assets.UpsertPlaybackAsset(context.Background(), &Asset{
			ID:              id,
			SourceSignature: signature,
			Status:          StatusFailed,
			ErrorMessage:    "播放兼容副本生成失败，请重试",
		}); dbErr != nil {
			log.Printf("[playback] save failure state source=%s: %v", id, dbErr)
		}
	}
}

type mediaSource struct {
	localPath string
	url       string
	headers   http.Header
}

func (s *Service) resolveSource(
	ctx context.Context,
	video *catalog.Video,
	header http.Header,
) (mediaSource, error) {
	if video.DriveID == localupload.DriveID {
		if video.FileID == "" || filepath.Base(video.FileID) != video.FileID {
			return mediaSource{}, errors.New("playback: invalid local upload file id")
		}
		path, ok := localpath.Within(s.uploadDir, filepath.Join(s.uploadDir, video.FileID))
		if !ok {
			return mediaSource{}, errors.New("playback: local source escapes upload directory")
		}
		info, err := os.Stat(path)
		if err != nil {
			return mediaSource{}, err
		}
		if info.IsDir() || info.Size() <= 0 {
			return mediaSource{}, errors.New("playback: local source is empty")
		}
		return mediaSource{localPath: path}, nil
	}
	if s.resolveStream == nil {
		return mediaSource{}, errors.New("playback: stream resolver is not configured")
	}
	link, err := s.resolveStream(ctx, video.DriveID, video.FileID, header)
	if err != nil {
		return mediaSource{}, err
	}
	if link == nil || strings.TrimSpace(link.URL) == "" {
		return mediaSource{}, errors.New("playback: stream link is empty")
	}
	return mediaSource{
		url:     strings.TrimSpace(link.URL),
		headers: link.Headers.Clone(),
	}, nil
}

func (s *Service) sourceForVideo(ctx context.Context, video *catalog.Video, header http.Header) (mediaSource, string, error) {
	source, err := s.resolveSource(ctx, video, header)
	if err != nil {
		return mediaSource{}, "", err
	}
	signature, err := s.sourceSignatureForVideo(video, source)
	if err != nil {
		return mediaSource{}, "", err
	}
	return source, signature, nil
}

func (s *Service) sourceSignatureForVideo(video *catalog.Video, source mediaSource) (string, error) {
	parts := []string{
		video.ID,
		video.DriveID,
		video.FileID,
		video.Ext,
		strconv.FormatInt(video.Size, 10),
	}
	path := source.localPath
	if path == "" && filepath.IsAbs(source.url) {
		path = source.url
	}
	if path == "" {
		parts = append(parts, strconv.FormatInt(video.UpdatedAt.UnixNano(), 10))
		return hashSignatureParts(parts), nil
	}
	return s.signatureForSource(source, parts)
}

func (s *Service) signatureForSource(source mediaSource, parts []string) (string, error) {
	path := source.localPath
	if path == "" && filepath.IsAbs(source.url) {
		path = source.url
	}
	if path != "" {
		info, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		// Views, likes and generated artwork update catalog metadata, not media.
		parts = append(parts, path, strconv.FormatInt(info.Size(), 10), strconv.FormatInt(info.ModTime().UnixNano(), 10))
	}
	return hashSignatureParts(parts), nil
}

func hashSignatureParts(parts []string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}

func (s *Service) assetPath(path string) (string, bool) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", false
	}
	clean, ok := localpath.Within(s.assetDir, path)
	if !ok {
		return "", false
	}
	return clean, true
}

type conversionMode string

const (
	conversionDirect    conversionMode = "direct"
	conversionRemux     conversionMode = "remux"
	conversionAudio     conversionMode = "audio"
	conversionTranscode conversionMode = "transcode"
)

type mediaProbe struct {
	Format struct {
		FormatName string `json:"format_name"`
	} `json:"format"`
	Streams []mediaStream `json:"streams"`
}

type mediaStream struct {
	CodecType        string          `json:"codec_type"`
	CodecName        string          `json:"codec_name"`
	Profile          string          `json:"profile"`
	PixelFormat      string          `json:"pix_fmt"`
	BitsPerRawSample json.RawMessage `json:"bits_per_raw_sample"`
	BitsPerSample    json.RawMessage `json:"bits_per_sample"`
}

func (p mediaProbe) compatibilityMode() conversionMode {
	var video *mediaStream
	var audio *mediaStream
	for index := range p.Streams {
		stream := &p.Streams[index]
		switch strings.ToLower(strings.TrimSpace(stream.CodecType)) {
		case "video":
			if video == nil {
				video = stream
			}
		case "audio":
			if audio == nil {
				audio = stream
			}
		}
	}
	if video == nil {
		return conversionTranscode
	}
	h264 := strings.EqualFold(strings.TrimSpace(video.CodecName), "h264")
	yuv420 := strings.EqualFold(strings.TrimSpace(video.PixelFormat), "yuv420p")
	eightBit := probeBits(video) <= 8
	aac := audio == nil || strings.EqualFold(strings.TrimSpace(audio.CodecName), "aac")
	aacLC := audio == nil || acceptableAACProfile(audio.Profile)
	if h264 && yuv420 && eightBit {
		if aac && aacLC {
			if hasFormatToken(p.Format.FormatName, "mp4") {
				return conversionDirect
			}
			return conversionRemux
		}
		return conversionAudio
	}
	return conversionTranscode
}

func hasFormatToken(raw, wanted string) bool {
	for _, token := range strings.Split(strings.ToLower(raw), ",") {
		if strings.TrimSpace(token) == wanted {
			return true
		}
	}
	return false
}

func acceptableAACProfile(profile string) bool {
	profile = strings.ToLower(strings.TrimSpace(profile))
	return profile == "" || profile == "lc" || profile == "aac lc"
}

func probeBits(stream *mediaStream) int {
	for _, raw := range []json.RawMessage{stream.BitsPerRawSample, stream.BitsPerSample} {
		if value := rawProbeInt(raw); value > 0 {
			return value
		}
	}
	pixel := strings.ToLower(strings.TrimSpace(stream.PixelFormat))
	if strings.Contains(pixel, "10") || strings.Contains(pixel, "12") || strings.Contains(pixel, "14") || strings.Contains(pixel, "16") {
		return 10
	}
	return 8
}

func rawProbeInt(raw json.RawMessage) int {
	if len(raw) == 0 || string(raw) == "null" {
		return 0
	}
	var stringValue string
	if json.Unmarshal(raw, &stringValue) == nil {
		value, _ := strconv.Atoi(strings.TrimSpace(stringValue))
		return value
	}
	var numberValue int
	if json.Unmarshal(raw, &numberValue) == nil {
		return numberValue
	}
	return 0
}

func (s *Service) probe(ctx context.Context, source mediaSource) (mediaProbe, error) {
	probeCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	args := []string{
		"-hide_banner",
		"-loglevel", "error",
		"-show_entries", "format=format_name:stream=codec_type,codec_name,profile,pix_fmt,bits_per_raw_sample,bits_per_sample",
		"-of", "json",
	}
	args = append(args, sourceInputOptions(source)...)
	args = append(args, sourceInputArgs(source)...)
	cmd := exec.CommandContext(probeCtx, s.ffprobePath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return mediaProbe{}, fmt.Errorf("ffprobe: %w: %s", err, tailText(stderr.String(), 400))
	}
	var parsed mediaProbe
	if err := json.Unmarshal(out, &parsed); err != nil {
		return mediaProbe{}, fmt.Errorf("ffprobe output: %w", err)
	}
	return parsed, nil
}

func (s *Service) generate(
	ctx context.Context,
	source mediaSource,
	signature string,
	mode conversionMode,
) (string, error) {
	if err := os.MkdirAll(s.assetDir, 0o755); err != nil {
		return "", err
	}
	temp, err := os.CreateTemp(s.assetDir, ".playback-*.mp4.part")
	if err != nil {
		return "", err
	}
	tempPath := temp.Name()
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempPath)
		return "", err
	}
	defer os.Remove(tempPath)

	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y"}
	args = append(args, sourceInputOptions(source)...)
	args = append(args, "-i")
	args = append(args, sourceInputArgs(source)...)
	args = append(args, "-map", "0:v:0", "-map", "0:a:0?", "-sn", "-dn")
	switch mode {
	case conversionRemux:
		args = append(args, "-c:v", "copy", "-c:a", "copy")
	case conversionAudio:
		args = append(args, "-c:v", "copy", "-c:a", "aac", "-profile:a", "aac_low", "-b:a", "128k")
	default:
		args = append(args,
			"-c:v", "libx264",
			"-preset", "medium",
			"-crf", "23",
			"-pix_fmt", "yuv420p",
			"-c:a", "aac",
			"-profile:a", "aac_low",
			"-b:a", "128k",
		)
	}
	args = append(args, "-movflags", "+faststart", "-f", "mp4", tempPath)
	cmd := exec.CommandContext(ctx, s.ffmpegPath, args...)
	cmd.Stdout = io.Discard
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("ffmpeg: %w: %s", err, tailText(stderr.String(), 500))
	}
	info, err := os.Stat(tempPath)
	if err != nil || info.IsDir() || info.Size() <= 0 {
		return "", errors.New("ffmpeg produced an empty playback asset")
	}
	if err := os.Chmod(tempPath, 0o644); err != nil {
		return "", err
	}
	finalPath := filepath.Join(s.assetDir, "playback-"+signature+".mp4")
	cleanFinal, ok := s.assetPath(finalPath)
	if !ok {
		return "", errors.New("playback: generated path escapes asset directory")
	}
	if err := os.Rename(tempPath, cleanFinal); err != nil {
		return "", err
	}
	validated, err := s.probe(ctx, mediaSource{localPath: cleanFinal})
	if err != nil || validated.compatibilityMode() != conversionDirect {
		_ = os.Remove(cleanFinal)
		if err == nil {
			err = errors.New("generated playback asset is not browser compatible")
		}
		return "", err
	}
	return cleanFinal, nil
}

func sourceInputOptions(source mediaSource) []string {
	if source.localPath != "" {
		return nil
	}
	args := make([]string, 0, 4)
	if userAgent := strings.TrimSpace(source.headers.Get("User-Agent")); userAgent != "" {
		args = append(args, "-user_agent", userAgent)
	}
	if block := ffmpegHeaders(source.headers); block != "" {
		args = append(args, "-headers", block)
	}
	return args
}

func sourceInputArgs(source mediaSource) []string {
	if source.localPath != "" {
		return []string{source.localPath}
	}
	return []string{source.url}
}

func ffmpegHeaders(headers http.Header) string {
	var block strings.Builder
	for key, values := range headers {
		if strings.EqualFold(key, "User-Agent") {
			continue
		}
		for _, value := range values {
			value = strings.TrimSpace(value)
			if value == "" || strings.ContainsAny(value, "\r\n") {
				continue
			}
			block.WriteString(key)
			block.WriteString(": ")
			block.WriteString(value)
			block.WriteString("\r\n")
		}
	}
	return block.String()
}

func tailText(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) <= limit {
		return value
	}
	return value[len(value)-limit:]
}
