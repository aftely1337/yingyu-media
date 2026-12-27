package mediaimport

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nianzhibai/91/backend/internal/applog"
	"github.com/nianzhibai/91/backend/internal/catalog"
)

type uploadWriter struct {
	manager *Manager
	ctx     context.Context
	file    *os.File
}

// UploadWriter serializes the capacity check and one local write across
// multipart uploads and direct downloads. No lock is held while reading the source.
func (m *Manager) UploadWriter(ctx context.Context, file *os.File) io.Writer {
	return uploadWriter{manager: m, ctx: ctx, file: file}
}

func (w uploadWriter) Write(data []byte) (int, error) {
	m := w.manager
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if err := m.checkSpace(filepath.Dir(w.file.Name()), int64(len(data))); err != nil {
		return 0, err
	}
	return w.file.Write(data)
}

type downloadMetadata struct {
	Size               int64
	Total              int64
	ContentDisposition string
	ContentType        string
	FinalURL           *url.URL
	OriginalURL        *url.URL
	SuggestedTitle     string
}

func (m *Manager) download(
	ctx context.Context,
	job *catalog.RemoteUploadJob,
	dst *os.File,
) (downloadMetadata, error) {
	if job.SourcePayload == "hls" {
		return m.downloadPlaylist(ctx, job, dst)
	}
	u, err := m.validateURL(ctx, job.SourceURL)
	if err != nil {
		return downloadMetadata{}, err
	}
	for attempt := 0; ; attempt++ {
		meta, err := m.downloadHTTP(ctx, job, dst, u, nil)
		if attempt >= 2 || ctx.Err() != nil || !(errors.Is(err, errTransferInterrupted) || errors.Is(err, errConnectionFailed)) {
			return meta, err
		}
		select {
		case <-ctx.Done():
			return downloadMetadata{}, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 250 * time.Millisecond):
		}
	}
}

const errTransferInterrupted = taskError("远程视频下载中断")
const errConnectionFailed = taskError("远程视频连接失败")

func (m *Manager) downloadHTTP(
	ctx context.Context,
	job *catalog.RemoteUploadJob,
	dst *os.File,
	u *url.URL,
	headers http.Header,
) (downloadMetadata, error) {
	bodyCtx, cancelBody := context.WithCancel(ctx)
	defer cancelBody()
	req, err := http.NewRequestWithContext(bodyCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return downloadMetadata{}, taskError("无法创建远程下载请求")
	}
	for key, values := range headers {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	req.Header.Set("Accept-Encoding", "identity")
	digest := sha256.New()
	response, offset, err := m.beginHTTP(req, job, dst, digest)
	if err != nil {
		if ctx.Err() != nil {
			return downloadMetadata{}, ctx.Err()
		}
		return downloadMetadata{}, errConnectionFailed
	}
	defer response.Body.Close()
	if !identityResponse(response) || (offset == 0 && (response.StatusCode != 200 || response.Header.Get("Content-Range") != "")) {
		return downloadMetadata{}, taskError(
			"远程服务器返回 HTTP " + strconv.Itoa(response.StatusCode),
		)
	}
	contentType := strings.ToLower(strings.TrimSpace(response.Header.Get("Content-Type")))
	if mediaType, _, err := mime.ParseMediaType(contentType); err == nil {
		contentType = strings.ToLower(mediaType)
	}
	if isHLSContentType(contentType) ||
		(response.Request != nil && response.Request.URL != nil && isHLSPath(response.Request.URL.EscapedPath())) {
		return downloadMetadata{}, taskError("不支持 HLS/m3u8 链接")
	}

	total := response.ContentLength + offset
	if total < 0 {
		total = 0
	}
	if total > 0 {
		if err := m.ensureDiskSpace(total - offset); err != nil {
			return downloadMetadata{}, err
		}
	}
	if err := m.updateProgress(ctx, job.ID, offset, total); err != nil {
		return downloadMetadata{}, err
	}

	var idleFired atomic.Bool
	watchdog := time.AfterFunc(m.idleTimeout, func() {
		idleFired.Store(true)
		cancelBody()
	})
	defer watchdog.Stop()

	writer := m.UploadWriter(ctx, dst)
	buffer := make([]byte, 1<<20)
	downloaded := offset
	cp := httpCheckpoint{File: filepath.Base(dst.Name()), Total: total, Offset: offset}
	if job.SourceKind == "http" && total > 0 && len(response.Header.Values("ETag")) == 1 && strongETag.MatchString(response.Header.Get("ETag")) && sameOrigin(u, response.Request.URL) {
		cp.ETag = response.Header.Get("ETag")
		cp.Resource = resourceID(job.SourceURL, response.Request)
		defer func() {
			if downloaded > cp.Offset && downloaded < total {
				cp.Offset = downloaded
				_ = m.saveCheckpoint(ctx, job, dst, cp, digest)
			}
		}()
	}
	lastProgress := time.Now()
	for {
		n, readErr := response.Body.Read(buffer)
		if n > 0 {
			watchdog.Reset(m.idleTimeout)
			if total > 0 && int64(n) > total-downloaded {
				return downloadMetadata{}, taskError("远程视频长度不符")
			}
			written, writeErr := writer.Write(buffer[:n])
			var spaceErr taskError
			if errors.As(writeErr, &spaceErr) || errors.Is(writeErr, context.Canceled) {
				return downloadMetadata{}, writeErr
			}
			if writeErr != nil || written != n {
				if writeErr == nil {
					writeErr = io.ErrShortWrite
				}
				applog.Error(ctx, "Write download file failed", writeErr, applog.Fields{Stage: "write_file"})
				return downloadMetadata{}, taskError("无法写入下载文件")
			}
			downloaded += int64(n)
			if cp.ETag != "" {
				digest.Write(buffer[:n])
				if downloaded-cp.Offset >= 8<<20 || time.Since(lastProgress) >= time.Second || cp.Offset == 0 {
					cp.Offset = downloaded
					if err := m.saveCheckpoint(ctx, job, dst, cp, digest); err != nil {
						return downloadMetadata{}, err
					}
				}
			}
			if time.Since(lastProgress) >= time.Second {
				if err := m.updateProgress(ctx, job.ID, downloaded, total); err != nil {
					return downloadMetadata{}, err
				}
				lastProgress = time.Now()
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			if idleFired.Load() {
				if downloaded > 0 {
					return downloadMetadata{}, errTransferInterrupted
				}
				return downloadMetadata{}, taskError(
					fmt.Sprintf("远程服务器连续 %d 秒未发送数据", int(m.idleTimeout.Seconds())),
				)
			}
			if ctx.Err() != nil {
				return downloadMetadata{}, ctx.Err()
			}
			applog.Error(ctx, "Read remote video failed", errTransferInterrupted, applog.Fields{Stage: "read"})
			return downloadMetadata{}, errTransferInterrupted
		}
	}
	if total > 0 && downloaded != total {
		return downloadMetadata{}, errTransferInterrupted
	}
	if err := dst.Sync(); err != nil {
		applog.Error(ctx, "Sync download file failed", err, applog.Fields{Stage: "sync"})
		return downloadMetadata{}, taskError("无法同步下载文件")
	}

	finalURL := u
	if response.Request != nil && response.Request.URL != nil {
		finalURL = response.Request.URL
	}
	return downloadMetadata{
		Size:               downloaded,
		Total:              total,
		ContentDisposition: response.Header.Get("Content-Disposition"),
		ContentType:        contentType,
		FinalURL:           finalURL,
		OriginalURL:        u,
	}, nil
}
