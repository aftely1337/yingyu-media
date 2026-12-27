package mediaimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Compare stream properties before replacing an unpublished MP4.
type mediaStream struct {
	CodecType  string `json:"codec_type"`
	CodecName  string `json:"codec_name"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	Channels   int    `json:"channels"`
	SampleRate string `json:"sample_rate"`
	Duration   string `json:"duration"`
	Frames     string `json:"nb_frames"`
}

type mediaInfo struct {
	Streams     []mediaStream
	Duration    string
	FormatName  string
	VideoCodecs []string
}

func probeMediaFile(ctx context.Context, ffprobePath, filePath string) (mediaInfo, error) {
	probeCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(
		probeCtx,
		ffprobePath,
		"-v", "error", "-protocol_whitelist", "file", "-format_whitelist", "mov,matroska,webm,avi",
		"-show_entries", "format=format_name,duration",
		"-show_entries", "stream=codec_type,codec_name,width,height,channels,sample_rate,duration,nb_frames",
		"-of", "json",
		filePath,
	)
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return mediaInfo{}, fmt.Errorf("remote upload probe: %w: %s", err, tailProbeText(string(exitErr.Stderr), 300))
		}
		return mediaInfo{}, fmt.Errorf("remote upload probe: %w", err)
	}
	var parsed struct {
		Format struct {
			Duration   string `json:"duration"`
			FormatName string `json:"format_name"`
		} `json:"format"`
		Streams []mediaStream `json:"streams"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return mediaInfo{}, fmt.Errorf("remote upload probe: parse output: %w", err)
	}
	info := mediaInfo{FormatName: parsed.Format.FormatName, Duration: parsed.Format.Duration, Streams: parsed.Streams}
	for _, stream := range parsed.Streams {
		if stream.CodecType == "video" {
			info.VideoCodecs = append(info.VideoCodecs, stream.CodecName)
		}
	}
	return info, nil
}

func tailProbeText(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) <= limit {
		return value
	}
	return value[len(value)-limit:]
}
