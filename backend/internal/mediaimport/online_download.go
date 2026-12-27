package mediaimport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/nianzhibai/91/backend/internal/applog"
	"github.com/nianzhibai/91/backend/internal/catalog"
	"github.com/nianzhibai/91/backend/internal/onlinesource"
)

func (m *Manager) downloadOnline(
	ctx context.Context,
	job *catalog.RemoteUploadJob,
	partPath string,
) (downloadMetadata, error) {
	if m.resolveOnlinePlay == nil {
		return downloadMetadata{}, taskError("在线源下载未配置")
	}
	result, err := m.resolveOnlinePlay(ctx, job.SourceID, job.EpisodeID)
	if err != nil {
		if ctx.Err() != nil {
			return downloadMetadata{}, ctx.Err()
		}
		applog.Error(ctx, "Resolve online source play failed", err, applog.Fields{Stage: "resolve_play"})
		return downloadMetadata{}, taskError("在线源播放地址解析失败")
	}
	target := strings.TrimSpace(result.URL)
	u, err := url.Parse(target)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return downloadMetadata{}, taskError("在线源返回的播放地址无效")
	}
	if err := m.validateOnlineURL(ctx, u); err != nil {
		return downloadMetadata{}, validationError("在线源播放地址无效")
	}

	kind := strings.ToLower(strings.TrimSpace(result.Kind))
	if kind != "hls" && kind != "file" {
		if isHLSPath(u.EscapedPath()) || queryContainsHLS(u.Query()) {
			kind = "hls"
		} else {
			kind = "file"
		}
	}
	if kind == "hls" {
		return m.downloadHLS(ctx, job, u, result, result.Title, partPath)
	}

	headers := onlineDownloadHeaders(result.Headers)
	dst, err := os.OpenFile(partPath, os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return downloadMetadata{}, taskError("无法创建下载临时文件")
	}
	metadata, downloadErr := m.downloadHTTP(ctx, job, dst, u, headers)
	closeErr := dst.Close()
	if downloadErr != nil {
		return downloadMetadata{}, downloadErr
	}
	if closeErr != nil {
		applog.Error(ctx, "Close online file download failed", closeErr, applog.Fields{Stage: "close_file"})
		return downloadMetadata{}, taskError("无法保存下载文件")
	}
	metadata.SuggestedTitle = strings.TrimSpace(result.Title)
	return metadata, nil
}

func onlineDownloadHeaders(values map[string]string) http.Header {
	headers := http.Header{}
	for key, value := range values {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || value == "" || strings.ContainsAny(key, "\r\n") ||
			strings.ContainsAny(value, "\r\n") {
			continue
		}
		headers.Set(key, value)
	}
	return headers
}

func (m *Manager) downloadHLS(
	ctx context.Context,
	job *catalog.RemoteUploadJob,
	u *url.URL,
	result onlinesource.PlayResult,
	suggestedTitle string,
	partPath string,
) (downloadMetadata, error) {
	if strings.TrimSpace(m.ffmpegPath) == "" {
		return downloadMetadata{}, taskError("HLS 下载组件不可用")
	}
	relay, err := startOnlineHLSRelay(ctx, job.SourceID, result)
	if err != nil {
		if ctx.Err() != nil {
			return downloadMetadata{}, ctx.Err()
		}
		applog.Error(ctx, "Start online HLS relay failed", err, applog.Fields{Stage: "hls_relay"})
		return downloadMetadata{}, taskError("在线源 HLS 中继启动失败")
	}
	defer relay.close()

	return m.downloadHLSAttempt(
		ctx,
		job,
		u,
		relay.manifestURL,
		suggestedTitle,
		partPath,
		false,
	)
}

func (m *Manager) downloadHLSAttempt(
	ctx context.Context,
	job *catalog.RemoteUploadJob,
	u *url.URL,
	manifestURL string,
	suggestedTitle string,
	partPath string,
	forceExtensionOptions bool,
) (downloadMetadata, error) {
	args := []string{
		"-hide_banner",
		"-loglevel", "error",
		"-nostdin",
		"-y",
	}
	inputOptions := m.hlsInputOptions(ctx)
	if forceExtensionOptions {
		inputOptions = withHLSFileExtensionOptions(inputOptions)
	}
	args = append(args, inputOptions...)
	args = append(args,
		"-i", manifestURL,
		"-c", "copy",
		"-movflags", "+faststart",
		"-f", "mp4",
		partPath,
	)

	cmd := exec.CommandContext(ctx, m.ffmpegPath, args...)
	var stderr bytes.Buffer
	cmd.Stdout = io.Discard
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return downloadMetadata{}, taskError("无法启动 HLS 下载组件")
	}
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()
	idleTimeout := m.idleTimeout
	if idleTimeout <= 0 {
		idleTimeout = defaultIdleTimeout
	}
	pollInterval := time.Second
	if idleTimeout < pollInterval {
		pollInterval = idleTimeout
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	var lastSize int64
	lastProgressAt := time.Now()

	for {
		select {
		case waitErr := <-done:
			if waitErr != nil {
				if ctx.Err() != nil {
					return downloadMetadata{}, ctx.Err()
				}
				stderrText := stderr.String()
				if !forceExtensionOptions && hlsSegmentExtensionRejected(stderrText) {
					if err := os.Remove(partPath); err != nil && !errors.Is(err, os.ErrNotExist) {
						applog.Error(ctx, "Remove failed HLS artifact before retry", err, applog.Fields{Stage: "hls_retry"})
					}
					return m.downloadHLSAttempt(ctx, job, u, manifestURL, suggestedTitle, partPath, true)
				}
				applog.Error(
					ctx,
					"FFmpeg HLS download failed",
					fmt.Errorf("ffmpeg: %w: %s", waitErr, tailProbeText(stderrText, 400)),
					applog.Fields{Stage: "hls"},
				)
				return downloadMetadata{}, taskError("HLS 视频下载失败")
			}
			info, err := os.Stat(partPath)
			if err != nil || info.IsDir() || info.Size() <= 0 {
				return downloadMetadata{}, taskError("HLS 视频下载结果为空")
			}
			if info.Size() > lastSize {
				if err := m.updateProgress(ctx, job.ID, info.Size(), 0); err != nil {
					return downloadMetadata{}, err
				}
			}
			return downloadMetadata{
				Size:           info.Size(),
				ContentType:    "video/mp4",
				FinalURL:       u,
				OriginalURL:    u,
				SuggestedTitle: strings.TrimSpace(suggestedTitle),
			}, nil
		case <-ticker.C:
			if ctx.Err() != nil {
				<-done
				return downloadMetadata{}, ctx.Err()
			}
			info, err := os.Stat(partPath)
			if err == nil && !info.IsDir() && info.Size() > lastSize {
				if err := m.ensureDiskSpace(info.Size() - lastSize); err != nil {
					_ = cmd.Process.Kill()
					<-done
					return downloadMetadata{}, err
				}
				lastSize = info.Size()
				if err := m.updateProgress(ctx, job.ID, lastSize, 0); err != nil {
					_ = cmd.Process.Kill()
					<-done
					return downloadMetadata{}, err
				}
				lastProgressAt = time.Now()
				continue
			}
			if time.Since(lastProgressAt) >= idleTimeout {
				_ = cmd.Process.Kill()
				<-done
				return downloadMetadata{}, taskError("HLS 下载长时间无进度")
			}
		case <-ctx.Done():
			<-done
			return downloadMetadata{}, ctx.Err()
		}
	}
}

func hlsSegmentExtensionRejected(stderr string) bool {
	return strings.Contains(
		strings.ToLower(stderr),
		"not in allowed_segment_extensions",
	)
}

func withHLSFileExtensionOptions(options []string) []string {
	result := append([]string(nil), options...)
	if !containsHLSOption(result, "-allowed_segment_extensions") {
		result = append(result, "-allowed_segment_extensions", "ALL")
	}
	if !containsHLSOption(result, "-extension_picky") {
		result = append(result, "-extension_picky", "0")
	}
	return result
}

func containsHLSOption(options []string, target string) bool {
	for _, option := range options {
		if option == target {
			return true
		}
	}
	return false
}
