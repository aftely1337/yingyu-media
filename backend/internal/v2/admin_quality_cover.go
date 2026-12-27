package v2

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/nianzhibai/91/backend/internal/mediaasset"
)

type workCoverStatus int

const (
	workCoverFound workCoverStatus = iota
	workCoverMissing
	workCoverUnverified
)

type workCoverResult struct {
	status   workCoverStatus
	evidence string
}

type coverCandidateStatus int

const (
	coverCandidateFound coverCandidateStatus = iota
	coverCandidateUnavailable
	coverCandidateUnverified
)

const (
	qualityCoverTimeout     = 1500 * time.Millisecond
	qualityCoverMaxStderr   = 8 << 10
	qualityCoverMaxProbeOut = 1 << 20
)

const qualityMediaFormatWhitelist = "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,avi,mpeg,mpegts,flv,asf,h264,hevc"

var errQualityCaptureLimit = errors.New("quality: capture limit exceeded")

type qualityLimitedCapture struct {
	buf      []byte
	limit    int
	overflow bool
}

func (c *qualityLimitedCapture) Write(p []byte) (int, error) {
	if len(c.buf)+len(p) > c.limit {
		c.overflow = true
		return 0, errQualityCaptureLimit
	}
	c.buf = append(c.buf, p...)
	return len(p), nil
}

// verifyWorkCover reports whether a work without any visible image item has
// a usable video cover. It mirrors the read-only sources of the public cover
// pipeline (same-stem sidecar image, per-item cover cache, legacy preview and
// a bounded single-frame ffmpeg probe via stdin) without writing caches or
// running library-wide transcodes. A missing cover is only reported after all
// bounded checks conclusively found nothing; unavailable ffmpeg/ffprobe or
// timed-out probes stay unverified.
func (s *AdminStore) verifyWorkCover(ctx context.Context, db *sql.DB, root *os.Root, workID string) (workCoverResult, error) {
	opts := s.videoCoverOptions()
	sources, total, err := listQualityVideoSources(ctx, db, workID, 3)
	if err != nil {
		return workCoverResult{}, err
	}
	if len(sources) == 0 {
		if total > 0 {
			return workCoverResult{status: workCoverUnverified, evidence: "作品无可见图片封面；视频封面未能核实"}, nil
		}
		return workCoverResult{status: workCoverMissing, evidence: "作品无可见图片封面，且无可见视频条目"}, nil
	}
	unverified := ""
	for i := range sources {
		status, reason, err := s.qualityVideoCoverStatus(ctx, db, root, &sources[i], opts)
		if err != nil {
			return workCoverResult{}, err
		}
		switch status {
		case coverCandidateFound:
			return workCoverResult{status: workCoverFound}, nil
		case coverCandidateUnverified:
			if unverified == "" {
				unverified = reason
			}
		}
	}
	if unverified != "" {
		return workCoverResult{status: workCoverUnverified, evidence: unverified}, nil
	}
	if total > len(sources) {
		return workCoverResult{status: workCoverUnverified, evidence: "作品无可见图片封面；仅核实前 3 个可见视频，其余视频封面未核实"}, nil
	}
	return workCoverResult{status: workCoverMissing, evidence: "作品无可见图片封面；可见视频未取得可用封面（无同名词图、缓存或可提取视频画面）"}, nil
}

func listQualityVideoSources(ctx context.Context, db *sql.DB, workID string, limit int) ([]VideoSource, int, error) {
	var total int
	if err := db.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE wi.work_id = ? AND wi.media_type = 'video'
  AND `+itemNotHiddenSQL("w", "wi")+` AND `+workNotHiddenSQL("w"), workID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT wi.work_id, wi.item_id, wi.path, wi.size_bytes, wi.mtime_ns, wi.inode,
       w.title, wi.file_name, wi.ordinal
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE wi.work_id = ? AND wi.media_type = 'video'
  AND `+itemNotHiddenSQL("w", "wi")+` AND `+workNotHiddenSQL("w")+`
ORDER BY wi.ordinal ASC, wi.item_id ASC
LIMIT ?`, workID, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []VideoSource{}
	for rows.Next() {
		var src VideoSource
		if err := rows.Scan(
			&src.WorkID, &src.ItemID, &src.Path, &src.SizeBytes, &src.MtimeNS, &src.Inode,
			&src.WorkTitle, &src.FileName, &src.Order,
		); err != nil {
			return nil, 0, err
		}
		out = append(out, src)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// qualitySidecarImages mirrors VideoCardService.findSidecarImages against the
// quality check's read-only database handle.
func qualitySidecarImages(ctx context.Context, db *sql.DB, source *VideoSource) ([]ImageSource, error) {
	rows, err := db.QueryContext(ctx, `
SELECT wi.work_id, wi.item_id, wi.path, wi.size_bytes, wi.mtime_ns, wi.inode,
       w.title, wi.file_name, wi.ordinal
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE wi.work_id = ? AND wi.media_type = 'image'
  AND `+itemNotHiddenSQL("w", "wi")+` AND `+workNotHiddenSQL("w")+`
ORDER BY wi.ordinal ASC, wi.item_id ASC`, source.WorkID)
	if err != nil {
		return nil, err
	}
	out := []ImageSource{}
	for rows.Next() {
		var img ImageSource
		if err := rows.Scan(
			&img.WorkID, &img.ItemID, &img.Path, &img.SizeBytes, &img.MtimeNS, &img.Inode,
			&img.WorkTitle, &img.FileName, &img.Order,
		); err != nil {
			rows.Close()
			return nil, err
		}
		if ValidateRelPath(img.Path) == nil && sameDirAndStem(source.Path, img.Path) {
			out = append(out, img)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(out) > 0 {
		return out, nil
	}
	dir := path.Dir(source.Path)
	prefix := videoStem(source.Path)
	if dir != "." && dir != "" && dir != "/" {
		prefix = dir + "/" + prefix
	}
	rows, err = db.QueryContext(ctx, `
SELECT wi.work_id, wi.item_id, wi.path, wi.size_bytes, wi.mtime_ns, wi.inode,
       w.title, wi.file_name, wi.ordinal
FROM v2_work_items wi
JOIN v2_works w ON w.work_id = wi.work_id AND w.kind = 'work'
WHERE wi.media_type = 'image' AND LOWER(wi.path) LIKE ? ESCAPE '\'
  AND `+itemNotHiddenSQL("w", "wi")+` AND `+workNotHiddenSQL("w")+`
ORDER BY wi.work_id ASC, wi.ordinal ASC, wi.item_id ASC
LIMIT 8`, escapeLike(prefix)+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var img ImageSource
		if err := rows.Scan(
			&img.WorkID, &img.ItemID, &img.Path, &img.SizeBytes, &img.MtimeNS, &img.Inode,
			&img.WorkTitle, &img.FileName, &img.Order,
		); err != nil {
			return nil, err
		}
		if ValidateRelPath(img.Path) == nil && sameDirAndStem(source.Path, img.Path) {
			out = append(out, img)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func qualityJPEGFileUsable(path string, maxBytes int64) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxBytes {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 || int64(len(data)) > maxBytes {
		return false
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	return err == nil && cfg.Width > 0 && cfg.Height > 0
}

func (s *AdminStore) qualityVideoCoverStatus(ctx context.Context, db *sql.DB, root *os.Root, source *VideoSource, opts VideoCardOptions) (coverCandidateStatus, string, error) {
	if ValidateRelPath(source.Path) != nil {
		return coverCandidateUnavailable, "", nil
	}
	images, err := qualitySidecarImages(ctx, db, source)
	if err != nil {
		return coverCandidateUnavailable, "", err
	}
	sidecarUnverified := false
	for i := range images {
		if s.images == nil {
			sidecarUnverified = true
			break
		}
		data, _, err := s.images.Thumbnail(ctx, &images[i])
		if err != nil {
			if ctx.Err() != nil {
				return coverCandidateUnavailable, "", ctx.Err()
			}
			continue
		}
		if len(data) == 0 || len(data) > maxVideoCoverBytes {
			continue
		}
		if cfg, err := jpeg.DecodeConfig(bytes.NewReader(data)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
			return coverCandidateFound, "", nil
		}
	}
	if opts.CacheDir != "" {
		key := videoCacheKey(source.ItemID, source.SizeBytes, source.MtimeNS, source.Inode)
		if qualityJPEGFileUsable(filepath.Join(opts.CacheDir, "covers", generatedCoverName(key)), maxVideoCoverBytes) {
			return coverCandidateFound, "", nil
		}
	}
	if opts.LegacyPreviewDir != "" {
		legacyID := ""
		err := db.QueryRowContext(ctx, `
SELECT legacy_video_id FROM v2_path_mappings
WHERE new_rel = ? AND display_eligible = 1`, source.Path).Scan(&legacyID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return coverCandidateUnavailable, "", err
		}
		legacyID = strings.TrimSpace(legacyID)
		if legacyID != "" {
			for _, candidate := range mediaasset.ThumbnailPathCandidates(opts.LegacyPreviewDir, legacyID) {
				info, err := os.Stat(candidate)
				if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxLegacyThumbBytes {
					continue
				}
				img, err := mediaasset.DecodeImage(candidate)
				if err != nil {
					continue
				}
				if img.Bounds().Dx() > 0 && img.Bounds().Dy() > 0 {
					return coverCandidateFound, "", nil
				}
			}
		}
	}
	if strings.TrimSpace(opts.FFmpegPath) == "" {
		if sidecarUnverified {
			return coverCandidateUnverified, "作品无可见图片封面；未配置 ffmpeg 且同名词图未能核实", nil
		}
		return coverCandidateUnverified, "作品无可见图片封面；未配置 ffmpeg，视频封面未能核实", nil
	}
	ffmpegPath, err := exec.LookPath(strings.TrimSpace(opts.FFmpegPath))
	if err != nil {
		if sidecarUnverified {
			return coverCandidateUnverified, "作品无可见图片封面；未找到可用 ffmpeg 且同名词图未能核实", nil
		}
		return coverCandidateUnverified, "作品无可见图片封面；未找到可用 ffmpeg，视频封面未能核实", nil
	}
	info, err := root.Stat(filepath.FromSlash(source.Path))
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		if sidecarUnverified {
			return coverCandidateUnverified, "作品无可见图片封面；同名词图未能核实", nil
		}
		return coverCandidateUnavailable, "", nil
	}
	status, reason, err := qualityExtractCoverFrame(ctx, root, ffmpegPath, source.Path, opts.FFprobePath)
	if err != nil {
		return coverCandidateUnavailable, "", err
	}
	if status == coverCandidateUnverified && sidecarUnverified && reason == "" {
		reason = "作品无可见图片封面；同名词图未能核实"
	}
	return status, reason, nil
}

func qualityExtractCoverFrame(ctx context.Context, root *os.Root, ffmpegPath, relPath, ffprobePath string) (coverCandidateStatus, string, error) {
	file, err := root.Open(filepath.FromSlash(relPath))
	if err != nil {
		return coverCandidateUnavailable, "", nil
	}
	defer file.Close()
	attemptCtx, cancel := context.WithTimeout(ctx, qualityCoverTimeout)
	defer cancel()
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-protocol_whitelist", "pipe",
		"-format_whitelist", qualityMediaFormatWhitelist,
		"-i", "pipe:0",
		"-frames:v", "1", "-an",
		"-vf", fmt.Sprintf("scale=%d:-2", videoCoverJPEGWidth),
		"-q:v", "3",
		"-f", "image2pipe", "-vcodec", "mjpeg", "pipe:1",
	}
	cmd := exec.CommandContext(attemptCtx, ffmpegPath, args...)
	cmd.Stdin = file
	stdout := &qualityLimitedCapture{limit: maxVideoCoverBytes}
	stderr := &qualityLimitedCapture{limit: qualityCoverMaxStderr}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = 500 * time.Millisecond
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return coverCandidateUnavailable, "", ctx.Err()
	}
	if runErr == nil && !stdout.overflow && len(stdout.buf) > 0 && len(stdout.buf) <= maxVideoCoverBytes {
		if img, err := jpeg.Decode(bytes.NewReader(stdout.buf)); err == nil && img.Bounds().Dx() > 0 && img.Bounds().Dy() > 0 {
			return coverCandidateFound, "", nil
		}
	}
	if attemptCtx.Err() != nil {
		return coverCandidateUnverified, "作品无可见图片封面；视频封面帧提取超时，未核实", nil
	}
	noVideo, probeUnverified, err := qualityNoVideoStream(ctx, root, relPath, ffprobePath)
	if err != nil {
		return coverCandidateUnavailable, "", err
	}
	if noVideo {
		return coverCandidateUnavailable, "", nil
	}
	if probeUnverified {
		return coverCandidateUnverified, "作品无可见图片封面；视频封面未能核实（缺少 ffprobe 或探测未完成）", nil
	}
	return coverCandidateUnverified, "作品无可见图片封面；视频封面帧提取失败，未核实", nil
}

func qualityNoVideoStream(ctx context.Context, root *os.Root, relPath, ffprobePath string) (bool, bool, error) {
	probe := strings.TrimSpace(ffprobePath)
	if probe == "" {
		probe = "ffprobe"
	}
	resolved, err := exec.LookPath(probe)
	if err != nil {
		return false, true, nil
	}
	file, err := root.Open(filepath.FromSlash(relPath))
	if err != nil {
		return false, true, nil
	}
	defer file.Close()
	probeCtx, cancel := context.WithTimeout(ctx, qualityCoverTimeout)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, resolved,
		"-v", "error",
		"-protocol_whitelist", "pipe",
		"-format_whitelist", qualityMediaFormatWhitelist,
		"-select_streams", "v:0",
		"-show_entries", "stream=width,height",
		"-of", "json", "pipe:0")
	cmd.Stdin = file
	stdout := &qualityLimitedCapture{limit: qualityCoverMaxProbeOut}
	stderr := &qualityLimitedCapture{limit: qualityCoverMaxStderr}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = 500 * time.Millisecond
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return false, false, ctx.Err()
	}
	if runErr != nil || stdout.overflow {
		return false, true, nil
	}
	var meta struct {
		Streams []struct {
			Width  int `json:"width"`
			Height int `json:"height"`
		} `json:"streams"`
	}
	if json.Unmarshal(stdout.buf, &meta) != nil {
		return false, true, nil
	}
	return len(meta.Streams) == 0, false, nil
}
