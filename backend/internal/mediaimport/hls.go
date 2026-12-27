package mediaimport

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/nianzhibai/91/backend/internal/applog"
)

const ffmpegHLSCapabilityProbeTimeout = 5 * time.Second

type ffmpegHLSCapabilities struct {
	allowedSegmentExtensions bool
	extensionPicky           bool
}

func (m *Manager) hlsInputOptions(ctx context.Context) []string {
	m.hlsCapsOnce.Do(func() {
		probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ffmpegHLSCapabilityProbeTimeout)
		defer cancel()
		caps, err := probeFFmpegHLSCapabilities(probeCtx, m.ffmpegPath)
		if err != nil {
			applog.Error(ctx, "Inspect ffmpeg HLS capabilities failed", err, applog.Fields{Stage: "hls_capabilities"})
			caps = ffmpegHLSCapabilities{
				allowedSegmentExtensions: true,
				extensionPicky:           true,
			}
		}
		m.hlsCaps = caps
	})
	return buildFFmpegHLSInputOptions(m.hlsCaps)
}

func probeFFmpegHLSCapabilities(ctx context.Context, ffmpegPath string) (ffmpegHLSCapabilities, error) {
	out, err := exec.CommandContext(ctx, ffmpegPath, "-hide_banner", "-h", "demuxer=hls").CombinedOutput()
	if err != nil {
		return ffmpegHLSCapabilities{}, fmt.Errorf(
			"ffmpeg hls capability probe: %w: %s",
			err,
			tailProbeText(string(out), 300),
		)
	}
	return parseFFmpegHLSCapabilities(string(out)), nil
}

func parseFFmpegHLSCapabilities(help string) ffmpegHLSCapabilities {
	return ffmpegHLSCapabilities{
		allowedSegmentExtensions: ffmpegHelpHasOption(help, "allowed_segment_extensions"),
		extensionPicky:           ffmpegHelpHasOption(help, "extension_picky"),
	}
}

func ffmpegHelpHasOption(help, name string) bool {
	want := "-" + name
	for _, line := range strings.Split(help, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == want {
			return true
		}
	}
	return false
}

func buildFFmpegHLSInputOptions(caps ffmpegHLSCapabilities) []string {
	args := []string{
		"-protocol_whitelist", "http,https,tcp,tls,crypto",
		"-allowed_extensions", "ALL",
	}
	if caps.allowedSegmentExtensions {
		args = append(args, "-allowed_segment_extensions", "ALL")
	}
	if caps.extensionPicky {
		args = append(args, "-extension_picky", "0")
	}
	return args
}
