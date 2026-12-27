package v2

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/nianzhibai/91/backend/internal/mediasim"
)

type qualityMediaInfo struct {
	ItemID   string  `json:"itemId"`
	WorkID   string  `json:"workId"`
	Name     string  `json:"name"`
	Size     int64   `json:"size"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	Seconds  float64 `json:"seconds"`
	Revision string  `json:"revision"`
}

type qualitySample struct {
	qualityMediaInfo
	kind   string
	failed bool
	read   int64
	full   bool
	frames *mediasim.FrameSignature
}

// Uneven spacing avoids repeatedly hitting the same phase of cyclic footage.
var qualityPoints = [...]int{6, 17, 32, 43, 57, 69, 82, 94}

const qualityFrameCount = len(qualityPoints)

func qualityTimeFilter(seconds float64) string {
	var terms []string
	for i, percent := range qualityPoints {
		terms = append(terms, fmt.Sprintf("eq(selected_n,%d)*gte(t,%.6f)", i, seconds*float64(percent)/100))
	}
	return "setpts=PTS-STARTPTS,select='" + strings.Join(terms, "+") + "'"
}

var errQualityStatic = errors.New("动态画面不足")

func qualityFrames(ctx context.Context, binary string, input io.Reader, filter string) (*mediasim.FrameSignature, error) {
	if binary == "" {
		return nil, errors.New("未配置解码器")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	const side = mediasim.FrameSignatureGridSize
	const frameSize = side * side
	filter += fmt.Sprintf(",scale=%d:%d,format=gray", side, side)
	cmd := exec.CommandContext(ctx, binary, "-nostdin", "-v", "error", "-xerror", "-threads", "1",
		"-protocol_whitelist", "pipe", "-format_whitelist", qualityMediaFormatWhitelist, "-i", "pipe:0",
		"-map", "0:v:0", "-an", "-filter_threads", "1", "-vf", filter, "-frames:v", strconv.Itoa(qualityFrameCount), "-fps_mode", "passthrough",
		"-threads", "1", "-f", "rawvideo", "pipe:1")
	cmd.Stdin = input
	out := qualityLimitedCapture{limit: qualityFrameCount * frameSize}
	cmd.Stdout = &out
	if cmd.Run() != nil || len(out.buf) != out.limit {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("未解码到足够画面")
	}
	sig := &mediasim.FrameSignature{}
	for i := 0; i < len(out.buf); i += frameSize {
		sig.Frames = append(sig.Frames, out.buf[i:i+frameSize])
	}
	if sig.InformativeFrames() != qualityFrameCount {
		return nil, errQualityStatic
	}
	// Require motion beyond the opening, so a repeated title card cannot qualify.
	change := mediasim.CompareFrameSignatures(
		&mediasim.FrameSignature{Frames: sig.Frames[2:7]},
		&mediasim.FrameSignature{Frames: sig.Frames[3:]})
	if change.MedianSSIM >= 0.98 {
		return nil, errQualityStatic
	}
	return sig, nil
}

func compareQuality(a, b *qualitySample) (string, string) {
	if a.kind != b.kind {
		return "", ""
	}
	if a.Size == b.Size && a.Revision == b.Revision && a.full == b.full {
		if a.full {
			return "文件相同", "大小及全文 SHA-256 一致"
		}
		if a.frames == nil || b.frames == nil {
			return "疑似重复", "大小及头、中、尾各 64 KiB 一致，其余字节未比对"
		}
	}
	if a.frames == nil || b.frames == nil || math.Abs(a.Seconds-b.Seconds) > 0.25 {
		return "", ""
	}
	match := mediasim.CompareFrameSignatures(a.frames, b.frames)
	if match.Comparisons != qualityFrameCount || match.MinSSIM < mediasim.ContentDuplicateCrossFrameSSIM {
		return "", ""
	}
	return "疑似重复", fmt.Sprintf("时长差 %.2f 秒，8 个时点亮度相似度 SSIM 最低 %.5f，未比较音轨或其余画面，可能误判", math.Abs(a.Seconds-b.Seconds), match.MinSSIM)
}
