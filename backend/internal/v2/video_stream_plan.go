package v2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// PlaybackStrategy is the browser-oriented playback plan chosen from the
// source's real codecs and the browser's reported capabilities. The order is
// intentional: direct -> lossless remux -> audio-only transcode -> video
// transcode (hardware first, software fallback).
type PlaybackStrategy string

const (
	PlaybackDirect    PlaybackStrategy = "direct"
	PlaybackRemux     PlaybackStrategy = "remux"
	PlaybackAudio     PlaybackStrategy = "audio"
	PlaybackTranscode PlaybackStrategy = "transcode"
)

type playbackCapabilities struct {
	tokens    map[string]bool
	explicit  bool
	noHLS     bool
	rawTokens string
}

func defaultPlaybackCapabilities() playbackCapabilities {
	return playbackCapabilities{tokens: map[string]bool{"mp4": true, "h264": true, "aac": true, "hls": true}}
}

func parsePlaybackCapabilities(raw string) playbackCapabilities {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultPlaybackCapabilities()
	}
	allowed := map[string]bool{
		"mp4": true, "webm": true, "hls": true, "nohls": true,
		"h264": true, "h26410": true, "hevc": true, "hevc10": true, "av1": true, "vp9": true, "vp8": true,
		"aac": true, "ac3": true, "eac3": true, "mp3": true, "opus": true, "vorbis": true, "flac": true,
	}
	caps := playbackCapabilities{tokens: map[string]bool{}, explicit: true}
	seen := []string{}
	for _, part := range strings.FieldsFunc(strings.ToLower(raw), func(r rune) bool {
		return r == ',' || r == '+' || r == ' ' || r == '\t'
	}) {
		if !allowed[part] || caps.tokens[part] {
			continue
		}
		if part == "nohls" {
			caps.noHLS = true
			seen = append(seen, part)
			continue
		}
		if part == "hls" {
			caps.tokens[part] = true
			seen = append(seen, part)
			continue
		}
		caps.tokens[part] = true
		seen = append(seen, part)
	}
	if len(seen) == 0 {
		return defaultPlaybackCapabilities()
	}
	caps.rawTokens = strings.Join(seen, ",")
	return caps
}

func (c playbackCapabilities) has(token string) bool { return c.tokens[token] }

// supportsHLS reports whether the client can consume the adaptive HLS output.
// Clients that only sent legacy tokens without an explicit HLS capability keep
// the conservative default used before adaptive playback existed.
func (c playbackCapabilities) supportsHLS() bool {
	return !c.noHLS
}

// mediaProbeInfo is the normalized, cacheable probe result of one media file.
// It is keyed by the file identity (path, size, mtime, inode) so any source
// change automatically invalidates the cached entry.
type mediaProbeInfo struct {
	FormatName   string  `json:"formatName"`
	DurationMs   int64   `json:"durationMs"`
	VideoCodec   string  `json:"videoCodec,omitempty"`
	VideoProfile string  `json:"videoProfile,omitempty"`
	PixFmt       string  `json:"pixFmt,omitempty"`
	BitDepth     int     `json:"bitDepth,omitempty"`
	Width        int     `json:"width,omitempty"`
	Height       int     `json:"height,omitempty"`
	AudioCodec   string  `json:"audioCodec,omitempty"`
	AudioProfile string  `json:"audioProfile,omitempty"`
	Channels     int     `json:"audioChannels,omitempty"`
	HasVideo     bool    `json:"hasVideo"`
	HasAudio     bool    `json:"hasAudio"`
	BitrateKbps  int     `json:"bitrateKbps,omitempty"`
	ProbedAt     float64 `json:"probedAt,omitempty"`
}

func (p mediaProbeInfo) videoH264EightBit() bool {
	if !strings.EqualFold(p.VideoCodec, "h264") || probeBitDepth(p) > 8 {
		return false
	}
	// Browsers decode full-range 4:2:0 H.264 (the j420 variant) natively; treating it as
	// incompatible forced an unnecessary full transcode on real samples.
	pixel := strings.ToLower(strings.TrimSpace(p.PixFmt))
	return pixel == "yuv420p" || pixel == "yuvj"+"420p"
}

func probeBitDepth(p mediaProbeInfo) int {
	if p.BitDepth > 0 {
		return p.BitDepth
	}
	pixel := strings.ToLower(strings.TrimSpace(p.PixFmt))
	if strings.Contains(pixel, "10") || strings.Contains(pixel, "12") || strings.Contains(pixel, "14") || strings.Contains(pixel, "16") {
		return 10
	}
	return 8
}

func (p mediaProbeInfo) aacLC() bool {
	if !strings.EqualFold(p.AudioCodec, "aac") {
		return false
	}
	profile := strings.ToLower(strings.TrimSpace(p.AudioProfile))
	return profile == "" || profile == "lc" || profile == "aac lc"
}

func probeHasFormatToken(raw, wanted string) bool {
	for _, token := range strings.Split(strings.ToLower(raw), ",") {
		if strings.TrimSpace(token) == wanted {
			return true
		}
	}
	return false
}

func formatHasMP4(format string) bool { return probeHasFormatToken(format, "mp4") }

func formatIsWebM(format string) bool {
	// ffprobe reports both WebM and Matroska as "matroska,webm"; codec checks
	// below still require a WebM-friendly codec (VP8/VP9/AV1 + Vorbis/Opus).
	return probeHasFormatToken(format, "webm") || probeHasFormatToken(format, "matroska")
}

func videoDirectContainerSupported(p mediaProbeInfo, caps playbackCapabilities) bool {
	codec := strings.ToLower(strings.TrimSpace(p.VideoCodec))
	if formatHasMP4(p.FormatName) {
		switch codec {
		case "h264":
			return p.videoH264EightBit() && caps.has("h264")
		case "hevc":
			if !caps.has("hevc") {
				return false
			}
			return probeBitDepth(p) <= 8 || caps.has("hevc10")
		case "av1":
			return caps.has("av1")
		}
		return false
	}
	if formatIsWebM(p.FormatName) && caps.has("webm") {
		switch codec {
		case "vp8":
			return caps.has("vp8")
		case "vp9":
			return caps.has("vp9")
		case "av1":
			return caps.has("av1")
		}
	}
	return false
}

func audioDirectSupported(p mediaProbeInfo, caps playbackCapabilities) bool {
	if !p.HasAudio {
		return true
	}
	codec := strings.ToLower(strings.TrimSpace(p.AudioCodec))
	switch codec {
	case "aac":
		return caps.has("aac") && p.aacLC()
	case "ac3":
		return caps.has("ac3")
	case "eac3":
		return caps.has("eac3")
	case "mp3":
		return caps.has("mp3")
	case "opus":
		return caps.has("opus") && (caps.has("webm") || caps.has("mp4"))
	case "vorbis":
		return caps.has("vorbis") && caps.has("webm")
	case "flac":
		return caps.has("flac")
	default:
		return false
	}
}

// videoCopyable reports whether the video stream can be copied losslessly into
// the fMP4 HLS output without re-encoding.
func videoCopyable(p mediaProbeInfo, caps playbackCapabilities) bool {
	if !p.HasVideo {
		return false
	}
	codec := strings.ToLower(strings.TrimSpace(p.VideoCodec))
	switch codec {
	case "h264":
		return p.videoH264EightBit() && (caps.has("h264"))
	case "hevc":
		if !caps.has("hevc") {
			return false
		}
		return probeBitDepth(p) <= 8 || caps.has("hevc10")
	case "av1":
		return caps.has("av1")
	}
	return false
}

// audioCopyable reports whether the audio stream can be copied into fMP4 HLS
// and decoded by the browser. Non-AAC and non-LC audio is always transcoded so
// the output stays universally decodable.
func audioCopyable(p mediaProbeInfo, caps playbackCapabilities) bool {
	if !p.HasAudio {
		return true
	}
	return p.aacLC() && caps.has("aac")
}

// classifyPlayback selects the cheapest compatible strategy for this source
// and browser. It is pure so every rung of the ladder can be unit tested.
func classifyPlayback(p mediaProbeInfo, caps playbackCapabilities) PlaybackStrategy {
	if !p.HasVideo {
		return PlaybackTranscode
	}
	if videoDirectContainerSupported(p, caps) && audioDirectSupported(p, caps) {
		return PlaybackDirect
	}
	if videoCopyable(p, caps) {
		if audioCopyable(p, caps) {
			return PlaybackRemux
		}
		return PlaybackAudio
	}
	return PlaybackTranscode
}

func playbackStrategyLabel(strategy PlaybackStrategy) string {
	switch strategy {
	case PlaybackDirect:
		return "原画直放"
	case PlaybackRemux:
		return "无损转封装"
	case PlaybackAudio:
		return "仅音频转码"
	case PlaybackTranscode:
		return "实时转码"
	default:
		return "兼容播放"
	}
}

// originalMediaTypeForProbe keeps the plain extension-based content type for
// ordinary MP4/H.264/AAC files (existing contract and tests) and adds precise
// codec hints whenever the default type would let a browser try a stream it
// cannot decode.
func originalMediaTypeForProbe(info *mediaProbeInfo, fileName string) string {
	base := videoContentType(fileName)
	if info == nil || !info.HasVideo {
		return base
	}
	videoCodec := strings.ToLower(strings.TrimSpace(info.VideoCodec))
	audioCodec := strings.ToLower(strings.TrimSpace(info.AudioCodec))
	if base == "video/mp4" && info.videoH264EightBit() && (audioCodec == "" || audioCodec == "aac") {
		if info.HasAudio && !info.aacLC() {
			return `video/mp4; codecs="avc1.42E01E, mp4a.40.2"`
		}
		return base
	}
	if base == "video/mp4" {
		videoCodecString := ""
		switch videoCodec {
		case "h264":
			if probeBitDepth(*info) > 8 {
				videoCodecString = "avc1.6E01E0"
			} else {
				videoCodecString = "avc1.42E01E"
			}
		case "hevc":
			if probeBitDepth(*info) > 8 {
				videoCodecString = "hvc1.2.4.L120.B0"
			} else {
				videoCodecString = "hvc1.1.6.L93.B0"
			}
		case "av1":
			videoCodecString = "av01.0.05M.08"
		case "vp9":
			videoCodecString = "vp09.00.10.08"
		}
		audioCodecString := ""
		if info.HasAudio {
			switch audioCodec {
			case "aac":
				audioCodecString = "mp4a.40.2"
			case "ac3":
				audioCodecString = "ac-3"
			case "eac3":
				audioCodecString = "ec-3"
			case "mp3":
				audioCodecString = "mp4a.40.34"
			case "opus":
				audioCodecString = "opus"
			case "flac":
				audioCodecString = "flac"
			default:
				audioCodecString = "unknown"
			}
		}
		codecs := videoCodecString
		if audioCodecString != "" {
			if codecs == "" {
				codecs = audioCodecString
			} else {
				codecs += ", " + audioCodecString
			}
		}
		if codecs != "" {
			return `video/mp4; codecs="` + codecs + `"`
		}
	}
	return base
}

type ffprobeJSON struct {
	Format struct {
		FormatName string `json:"format_name"`
		Duration   string `json:"duration"`
		BitRate    string `json:"bit_rate"`
	} `json:"format"`
	Streams []struct {
		CodecType        string          `json:"codec_type"`
		CodecName        string          `json:"codec_name"`
		Profile          string          `json:"profile"`
		PixFmt           string          `json:"pix_fmt"`
		BitsPerRawSample json.RawMessage `json:"bits_per_raw_sample"`
		BitsPerSample    json.RawMessage `json:"bits_per_sample"`
		Width            int             `json:"width"`
		Height           int             `json:"height"`
		Channels         int             `json:"channels"`
		Duration         string          `json:"duration"`
	} `json:"streams"`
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

func parseFFprobeInfo(raw []byte) (mediaProbeInfo, error) {
	var parsed ffprobeJSON
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return mediaProbeInfo{}, err
	}
	info := mediaProbeInfo{
		FormatName: strings.ToLower(strings.TrimSpace(parsed.Format.FormatName)),
	}
	duration := 0.0
	if value, err := strconv.ParseFloat(strings.TrimSpace(parsed.Format.Duration), 64); err == nil && value > 0 {
		duration = value
	}
	bitrate, _ := strconv.ParseFloat(strings.TrimSpace(parsed.Format.BitRate), 64)
	if bitrate > 0 {
		info.BitrateKbps = int(bitrate / 1000)
	}
	for _, stream := range parsed.Streams {
		if value, err := strconv.ParseFloat(strings.TrimSpace(stream.Duration), 64); err == nil && value > duration {
			duration = value
		}
		switch strings.ToLower(strings.TrimSpace(stream.CodecType)) {
		case "video":
			if info.HasVideo {
				continue
			}
			info.HasVideo = true
			info.VideoCodec = strings.ToLower(strings.TrimSpace(stream.CodecName))
			info.VideoProfile = strings.TrimSpace(stream.Profile)
			info.PixFmt = strings.ToLower(strings.TrimSpace(stream.PixFmt))
			info.Width = stream.Width
			info.Height = stream.Height
			info.BitDepth = rawProbeInt(stream.BitsPerRawSample)
			if info.BitDepth <= 0 {
				info.BitDepth = rawProbeInt(stream.BitsPerSample)
			}
			if info.BitDepth <= 0 {
				pixel := info.PixFmt
				if strings.Contains(pixel, "10") || strings.Contains(pixel, "12") || strings.Contains(pixel, "14") || strings.Contains(pixel, "16") {
					info.BitDepth = 10
				}
			}
		case "audio":
			if info.HasAudio {
				continue
			}
			info.HasAudio = true
			info.AudioCodec = strings.ToLower(strings.TrimSpace(stream.CodecName))
			info.AudioProfile = strings.TrimSpace(stream.Profile)
			info.Channels = stream.Channels
		}
	}
	if duration > 0 {
		info.DurationMs = int64(math.Round(duration * 1000))
	}
	if !info.HasVideo {
		return info, errors.New("no video stream")
	}
	return info, nil
}

func runFFprobe(ctx context.Context, ffprobePath, absPath string) (mediaProbeInfo, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, ffprobePath,
		"-v", "error", "-print_format", "json", "-show_format", "-show_streams", absPath)
	var stderr strings.Builder
	cmd.Stderr = &limitedStringWriter{builder: &stderr, limit: 400}
	out, err := cmd.Output()
	if err != nil {
		if probeCtx.Err() != nil {
			return mediaProbeInfo{}, fmt.Errorf("ffprobe timeout")
		}
		return mediaProbeInfo{}, fmt.Errorf("ffprobe failed")
	}
	info, err := parseFFprobeInfo(out)
	if err != nil {
		return info, fmt.Errorf("ffprobe parse failed")
	}
	return info, nil
}

type limitedStringWriter struct {
	builder *strings.Builder
	limit   int
}

func (w *limitedStringWriter) Write(p []byte) (int, error) {
	if w.builder.Len() < w.limit {
		remaining := w.limit - w.builder.Len()
		if len(p) > remaining {
			p = p[:remaining]
		}
		w.builder.Write(p)
	}
	return len(p), nil
}
