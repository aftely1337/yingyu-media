package mediaimport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"github.com/nianzhibai/91/backend/internal/catalog"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

type MediaChoice struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	target *url.URL
}
type MediaPreview struct {
	LibraryWarning string        `json:"libraryWarning,omitempty"`
	Selected       string        `json:"selected,omitempty"`
	Name           string        `json:"name"`
	Choices        []MediaChoice `json:"choices"`
	Image          string        `json:"image,omitempty"`
	Size           int64         `json:"size,omitempty"`
	segments       []*url.URL
}

func (m *Manager) mediaResponse(ctx context.Context, u *url.URL) (*http.Response, error) {
	if err := m.validateOnlineURL(ctx, u); err != nil {
		return nil, err
	}
	client := *m.client
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return validationError("重定向次数过多")
		}
		req.Header = http.Header{"Accept-Encoding": {"identity"}}
		return m.validateOnlineURL(req.Context(), req.URL)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return nil, validationError("无效链接")
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		return nil, validationError("媒体连接失败")
	}
	if resp.StatusCode != 200 || (resp.Header.Get("Content-Encoding") != "" && resp.Header.Get("Content-Encoding") != "identity") {
		resp.Body.Close()
		return nil, validationError("媒体服务器未返回可用内容")
	}
	return resp, nil
}

var qualityAttr = regexp.MustCompile(`(?:^|,)(RESOLUTION=[0-9]+x[0-9]+|BANDWIDTH=[0-9]+)`)

func choice(u *url.URL, label string) MediaChoice {
	return MediaChoice{ID: fmt.Sprintf("%x", sha256.Sum256([]byte(u.String()+"\n"+label))), Label: label, target: u}
}

func parsePlaylist(base *url.URL, data []byte) (MediaPreview, error) {
	var result MediaPreview
	invalid := validationError("仅支持未加密、音视频合流的完整 HLS 点播，暂不支持直播、分段范围或多级主清单")
	if len(data) > 2<<20 || !bytes.HasPrefix(data, []byte("#EXTM3U")) {
		return result, invalid
	}
	var variant string
	var end, segment bool
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF:"):
			if variant != "" || segment || len(result.Choices) >= 32 {
				return result, invalid
			}
			variant = "HLS"
			for _, attr := range qualityAttr.FindAllStringSubmatch(strings.TrimPrefix(line, "#EXT-X-STREAM-INF:"), -1) {
				value := strings.SplitN(attr[1], "=", 2)[1]
				if strings.HasPrefix(attr[1], "BANDWIDTH") {
					value += " bps"
				}
				variant += " · " + value
			}
			continue
		case strings.HasPrefix(line, "#EXTINF:"):
			segment = true
			continue
		case line == "#EXT-X-ENDLIST":
			end = true
			continue
		case strings.HasPrefix(line, "#EXT-X-KEY"), strings.HasPrefix(line, "#EXT-X-MEDIA:"), strings.HasPrefix(line, "#EXT-X-BYTERANGE"), strings.HasPrefix(line, "#EXT-X-SESSION-KEY"), strings.HasPrefix(line, "#EXT-X-DISCONTINUITY"), strings.HasPrefix(line, "#EXT-X-GAP"):
			return result, invalid
		case strings.HasPrefix(line, "#EXT-X-MAP:"):
			if len(result.segments) > 0 || !strings.HasPrefix(line, "#EXT-X-MAP:URI=\"") || !strings.HasSuffix(line, "\"") || strings.Count(line, "\"") != 2 {
				return result, invalid
			}
			line = strings.Split(line, "\"")[1]
		case line == "" || strings.HasPrefix(line, "#"):
			continue
		case !segment && variant == "":
			return result, invalid
		}
		u, err := base.Parse(line)
		if err != nil || len(u.String()) > 8192 || validateURLBaseShape(u) != nil || u.Fragment != "" {
			return result, invalid
		}
		if variant != "" {
			result.Choices = append(result.Choices, choice(u, variant))
			variant = ""
		} else {
			result.segments = append(result.segments, u)
			segment = false
		}
	}
	if segment || variant != "" || (len(result.Choices) > 0) == (len(result.segments) > 0) || len(result.segments) > 20000 || (len(result.segments) > 0 && !end) {
		return result, invalid
	}
	return result, nil
}

func (m *Manager) inspectURL(ctx context.Context, u *url.URL, preview bool) (MediaPreview, error) {
	var result MediaPreview
	resp, err := m.mediaResponse(ctx, u)
	if err != nil {
		return result, err
	}
	defer resp.Body.Close()
	sample, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if err != nil {
		return result, validationError("读取媒体失败")
	}
	final := resp.Request.URL
	if bytes.HasPrefix(sample, []byte("#EXTM3U")) {
		result, err = parsePlaylist(final, sample)
		if err != nil {
			return result, err
		}
		hosts := map[string]bool{}
		check := func(target *url.URL) error {
			if hosts[target.Hostname()] {
				return nil
			}
			if len(hosts) >= 64 {
				return validationError("清单主机过多")
			}
			hosts[target.Hostname()] = true
			return m.validateOnlineURL(ctx, target)
		}
		for _, item := range result.Choices {
			if err := check(item.target); err != nil {
				return result, err
			}
		}
		for _, target := range result.segments {
			if err := check(target); err != nil {
				return result, err
			}
		}
		if len(result.segments) > 0 {
			result.Choices = []MediaChoice{choice(u, "HLS 点播")}
		}
	} else {
		if len(sample) < 12 || !(string(sample[4:8]) == "ftyp" || bytes.HasPrefix(sample, []byte{0x1a, 0x45, 0xdf, 0xa3}) || (string(sample[:4]) == "RIFF" && string(sample[8:12]) == "AVI ")) {
			return result, validationError("请提供 MP4、MOV、MKV、WebM、AVI 视频或 HLS 点播链接")
		}
		if err := validateURLShape(u); err != nil {
			return result, err
		}
		result.Choices = []MediaChoice{choice(u, "视频直链")}
		result.Size = resp.ContentLength
		if preview {
			result.Image = m.previewFrame(ctx, sample)
		}
	}
	result.Name = sourceLabel(final)
	return result, nil
}

func (m *Manager) previewFrame(ctx context.Context, sample []byte) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.ffmpegPath, "-v", "error", "-protocol_whitelist", "pipe", "-format_whitelist", "mov,matroska,webm,avi,mpegts", "-threads", "1", "-i", "pipe:0", "-frames:v", "1", "-vf", "scale=320:180:force_original_aspect_ratio=decrease", "-threads", "1", "-f", "mjpeg", "pipe:1")
	cmd.Stdin = bytes.NewReader(sample)
	data, err := cmd.Output()
	if err != nil || len(data) == 0 {
		return ""
	}
	return base64.StdEncoding.EncodeToString(data)
}

func (m *Manager) resolveSelection(ctx context.Context, ticket mediaTicket, confirm bool) (MediaPreview, *catalog.RemoteUploadJob, error) {
	raw, id := ticket.URL, ticket.Choice
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || len(raw) > 8192 || u.Fragment != "" {
		return MediaPreview{}, nil, validationError("无效媒体链接")
	}
	result, err := m.inspectURL(ctx, u, !confirm)
	if err != nil {
		return MediaPreview{}, nil, err
	}
	for _, item := range result.Choices {
		if item.ID != id && !(id == "" && !confirm && len(result.Choices) == 1) {
			continue
		}
		payload := ""
		if item.target != u || len(result.segments) > 0 {
			if item.target != u {
				child, err := m.inspectURL(ctx, item.target, false)
				if err != nil {
					return MediaPreview{}, nil, err
				}
				result.segments = child.segments
			}
			if len(result.segments) == 0 {
				return MediaPreview{}, nil, validationError("未找到可用点播分片")
			}
			payload = "hls"
			if !confirm {
				resp, err := m.mediaResponse(ctx, result.segments[0])
				if err != nil {
					return MediaPreview{}, nil, err
				}
				defer resp.Body.Close()
				sample, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
				result.Image = m.previewFrame(ctx, sample)
			}
		}
		if !confirm {
			return result, nil, nil
		}
		job, err := m.queueURL(ctx, CreateInput{}, item.target, payload, ticket)
		return result, job, err
	}
	if id == "" && !confirm {
		return result, nil, nil
	}
	return MediaPreview{}, nil, validationError("清晰度已变更，请重新解析")
}

func (m *Manager) downloadPlaylist(ctx context.Context, job *catalog.RemoteUploadJob, dst *os.File) (downloadMetadata, error) {
	var meta downloadMetadata
	u, err := url.Parse(job.SourceURL)
	if err != nil {
		return meta, taskError("无效清单")
	}
	manifestCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	playlist, err := m.inspectURL(manifestCtx, u, false)
	if err != nil || len(playlist.segments) == 0 {
		return meta, taskError("无法读取点播清单")
	}
	tmp, err := os.CreateTemp(m.uploadDir, ".remote-hls-*.part")
	if err != nil {
		return meta, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	writer := m.UploadWriter(ctx, tmp)
	var size int64
	for _, segment := range playlist.segments {
		segCtx, stop := context.WithTimeout(ctx, 2*time.Minute)
		resp, err := m.mediaResponse(segCtx, segment)
		if err != nil {
			stop()
			return meta, err
		}
		n, err := io.Copy(writer, resp.Body)
		resp.Body.Close()
		stop()
		if err != nil || n == 0 {
			return meta, taskError("点播分片下载失败")
		}
		size += n
		if err := m.catalog.UpdateRemoteUploadProgress(ctx, job.ID, size, 0); err != nil {
			return meta, err
		}
	}
	if _, err := tmp.Seek(0, 0); err != nil {
		return meta, err
	}
	muxCtx, stop := context.WithTimeout(ctx, 30*time.Minute)
	defer stop()
	cmd := exec.CommandContext(muxCtx, m.ffmpegPath, "-v", "error", "-xerror", "-protocol_whitelist", "pipe", "-format_whitelist", "mov,mpegts", "-i", "pipe:0", "-map", "0:v", "-map", "0:a?", "-c", "copy", "-bsf:a", "aac_adtstoasc", "-movflags", "frag_keyframe+empty_moov+delay_moov", "-f", "mp4", "pipe:1")
	cmd.Stdin = tmp
	cmd.Stdout = m.UploadWriter(ctx, dst)
	if err := cmd.Run(); err != nil {
		return meta, taskError("点播分片无法无损封装为 MP4")
	}
	if err := dst.Sync(); err != nil {
		return meta, err
	}
	stat, err := dst.Stat()
	if err != nil {
		return meta, err
	}
	return downloadMetadata{OriginalURL: u, FinalURL: u, ContentType: "video/mp4", Size: stat.Size(), Total: stat.Size()}, nil
}
