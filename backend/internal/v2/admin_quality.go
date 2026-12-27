package v2

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type QualityFinding struct {
	Pair     []qualityMediaInfo `json:"pair,omitempty"`
	ItemID   string             `json:"itemId"`
	WorkID   string             `json:"workId"`
	Name     string             `json:"name"`
	Level    string             `json:"level"`
	Kind     string             `json:"kind"`
	Evidence string             `json:"evidence"`
}
type QualityCoverage struct {
	Frames    int `json:"frames"`
	BytesOnly int `json:"bytesOnly"`
	FullOnly  int `json:"fullOnly"`
	Failed    int `json:"failed"`
}

type QualityBatch struct {
	Coverage *QualityCoverage `json:"coverage,omitempty"`
	Checked  int              `json:"checked"`
	Next     string           `json:"next"`
	Items    []QualityFinding `json:"items"`
}

// One request, one bounded primary-key window. Never invoke the library
// scanner or the thumbnail generator. Only a rooted file descriptor can
// supply probe input; no path, network protocol or playlist is passed on.
func (s *AdminStore) Quality(ctx context.Context, after string, limit int) (QualityBatch, error) {
	return s.CheckQuality(ctx, after, limit, false)
}

func (s *AdminStore) CheckQuality(ctx context.Context, after string, limit int, compare bool) (QualityBatch, error) {
	out := QualityBatch{Items: []QualityFinding{}}
	if compare {
		out.Coverage = &QualityCoverage{}
	}
	if limit < 1 || limit > 24 || len(after) > 128 {
		return out, ErrInvalidParam
	}
	if after != "" {
		if _, err := validateItemID(after); err != nil {
			return out, ErrInvalidParam
		}
	}
	if !s.qualityMu.TryLock() {
		return out, fmt.Errorf("%w: 质量检查正在进行", ErrInvalidParam)
	}
	defer s.qualityMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	db, err := openReadOnlyHandle(s.dbPath)
	if err != nil {
		return out, err
	}
	defer db.Close()
	root, err := os.OpenRoot(s.mediaRoot)
	if err != nil {
		return out, fmt.Errorf("媒体目录不可用")
	}
	defer root.Close()
	rows, err := db.QueryContext(ctx, `WITH batch AS MATERIALIZED (
 SELECT item_id,work_id,file_name,path,size_bytes,media_type FROM v2_work_items WHERE item_id>? ORDER BY item_id LIMIT ?)
 SELECT i.item_id,i.work_id,i.file_name,i.path,i.size_bytes,i.media_type,
 w.kind='work' AND `+itemNotHiddenSQL("w", "i")+`,
 EXISTS(SELECT 1 FROM v2_work_items c WHERE c.work_id=i.work_id AND c.media_type='image' AND `+itemNotHiddenSQL("w", "c")+`)
 FROM batch i JOIN v2_works w ON w.work_id=i.work_id ORDER BY i.item_id`, after, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	type qualityRow struct {
		itemID, workID, name, path, kind string
		size                             int64
		visible, cover                   bool
	}
	raw := make([]qualityRow, 0, limit+1)
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		var row qualityRow
		if err := rows.Scan(&row.itemID, &row.workID, &row.name, &row.path, &row.size, &row.kind, &row.visible, &row.cover); err != nil {
			return out, err
		}
		raw = append(raw, row)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if err := rows.Close(); err != nil {
		return out, err
	}
	// The read-only handle allows one connection; close the batch cursor before
	// cover verification issues its own bounded queries on the same handle.
	if len(raw) > limit {
		out.Next = raw[limit-1].itemID
		raw = raw[:limit]
	}
	var seen []qualitySample
	// Reserve a three-slice digest for every remaining row even after frame sampling stops.
	remaining := int64(96 << 20)
	opts := s.videoCoverOptions()
	coverResults := map[string]workCoverResult{}
	for index, row := range raw {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		finding := QualityFinding{ItemID: row.itemID, WorkID: row.workID, Name: filepath.Base(strings.ReplaceAll(row.name, "\\", "/"))}
		if !row.visible || (row.kind != "image" && row.kind != "video") {
			continue
		}
		out.Checked++
		add := func(level, kind, evidence string) {
			finding.Level = level
			finding.Kind = kind
			finding.Evidence = evidence
			out.Items = append(out.Items, finding)
		}
		if !row.cover {
			result, checked := coverResults[finding.WorkID]
			if !checked {
				result, err = s.verifyWorkCover(ctx, db, root, finding.WorkID)
				if err != nil {
					return out, err
				}
				coverResults[finding.WorkID] = result
			}
			switch result.status {
			case workCoverMissing:
				add("提示", "缺封面", result.evidence)
			case workCoverUnverified:
				add("提示", "待核实", result.evidence)
			}
		}
		if ValidateRelPath(row.path) != nil {
			if compare && row.kind == "video" {
				out.Coverage.Failed++
			}
			add("高", "不可读", "路径不符合媒体库规则")
			continue
		}
		sample := qualitySample{qualityMediaInfo: qualityMediaInfo{ItemID: row.itemID, WorkID: row.workID, Name: finding.Name}, kind: row.kind}
		ok := inspectQuality(ctx, root, filepath.FromSlash(row.path), row.size, &sample, opts, compare, remaining-int64(len(raw)-index-1)*qualityDigestBytes, add)
		if compare && row.kind == "video" {
			remaining -= sample.read

			switch {
			case !ok || sample.failed:
				out.Coverage.Failed++
			case sample.frames != nil:
				out.Coverage.Frames++
			case sample.full:
				out.Coverage.FullOnly++
			default:
				out.Coverage.BytesOnly++
			}
		}
		if ok {
			for i := range seen {
				other := &seen[i]
				kind, evidence := compareQuality(other, &sample)
				if kind != "" {
					finding.Pair = []qualityMediaInfo{other.qualityMediaInfo, sample.qualityMediaInfo}
					add("中", kind, evidence)
					// The default check reports each additional copy against the first match.
					if !compare {
						break
					}
				}
			}
			seen = append(seen, sample)
		}
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	return out, nil
}

const qualityDigestBytes = 3 * 65536

func inspectQuality(ctx context.Context, root *os.Root, path string, catalogSize int64, sample *qualitySample, opts VideoCardOptions, compare bool, remaining int64, add func(string, string, string)) bool {
	info, err := root.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		add("高", "不可读", "文件缺失、无权限或非常规文件")
		return false
	}
	if info.Size() == 0 {
		add("高", "疑似损坏", "文件为 0 字节")
		return false
	}
	file, err := root.Open(path)
	if err != nil {
		add("高", "不可读", "无法打开文件")
		return false
	}
	defer file.Close()
	return inspectQualityFile(ctx, file, info, catalogSize, sample, opts, compare, remaining, add)
}

func inspectQualityFile(ctx context.Context, file *os.File, info os.FileInfo, catalogSize int64, sample *qualitySample, opts VideoCardOptions, compare bool, remaining int64, add func(string, string, string)) bool {
	current, err := file.Stat()
	if err != nil || !os.SameFile(info, current) || info.Size() != current.Size() || (catalogSize > 0 && catalogSize != info.Size()) {
		add("提示", "待核实", "文件与目录记录不一致，请重查")
		return false
	}
	size := info.Size()
	sample.Size = size
	hash := sha256.New()
	src := &qualityInput{ctx: ctx, source: file}
	defer func() { sample.read = src.read }()
	const chunk = qualityDigestBytes / 3
	var small bytes.Buffer
	var destination io.Writer = hash
	if compare && sample.kind == "video" && size <= 8<<20 && 3*size <= remaining {
		small.Grow(int(size))
		destination = io.MultiWriter(hash, &small)
	}
	if size <= 3*chunk || (compare && sample.kind == "video" && size <= 8<<20 && 3*size <= remaining) {
		if _, err := io.CopyN(destination, io.NewSectionReader(src, 0, size), size); err != nil {
			add("高", "疑似损坏", "完整读取失败")
			return false
		}
		sample.full = true
	} else {
		for _, offset := range []int64{0, (size - chunk) / 2, size - chunk} {
			if _, err := io.CopyN(hash, io.NewSectionReader(src, offset, chunk), chunk); err != nil {
				add("高", "疑似损坏", "抽样读取失败")
				return false
			}
		}
	}
	sample.Revision = fmt.Sprintf("%x", hash.Sum(nil))
	input := io.NewSectionReader(src, 0, size)
	// Reserve the probe and decoder passes for small files and the bounded
	// index read for large ones before attempting frame extraction.
	required := int64(qualityIndexLimit + 1024)
	if sample.full {
		required = 2 * size
	}
	if compare && sample.kind == "video" && (remaining-src.read < required || !sample.full && size <= 8<<20) {
		sample.noteFrameFailure(errQualityBatchBudget, add)
		return sample.finish(file, info, add)
	}
	// Read small MP4s once. Go performs bounded seeks on this snapshot even
	// when moov follows mdat. FFmpeg receives only a sequential pipe.
	if small.Len() > 0 {
		readCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		ctx = readCtx
		memory := &qualityInput{ctx: readCtx, source: bytes.NewReader(small.Bytes())}
		stream, filter, indexErr := qualityMP4(memory, sample, size)
		if indexErr == nil {
			sample.frames, indexErr = qualityFrames(readCtx, opts.FFmpegPath, stream, filter)
			if indexErr != nil {
				sample.noteFrameFailure(indexErr, add)
			}
			return sample.finish(file, info, add)
		}
		if errors.Is(indexErr, errQualityBudget) || errors.Is(indexErr, errQualityBatchBudget) {
			sample.noteFrameFailure(indexErr, add)
			return sample.finish(file, info, add)
		}
		// Other containers and unsupported MP4 layouts retain the pipe probe.
		input = io.NewSectionReader(memory, 0, size)
	}
	if compare && sample.kind == "video" && !sample.full {
		readCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		src.ctx = readCtx
		stream, filter, err := qualityMP4(src, sample, remaining-src.read)
		if err == nil {
			sample.frames, err = qualityFrames(readCtx, opts.FFmpegPath, stream, filter)
		}
		if err != nil {
			sample.noteFrameFailure(err, add)
		}
		if (sample.Width > 0 && sample.Height > 0) || !errors.Is(err, errQualityIndex) || remaining-src.read < 8<<20 {
			return sample.finish(file, info, add)
		}
	}
	var width, height int
	if sample.kind == "image" {
		cfg, _, err := image.DecodeConfig(io.LimitReader(input, 2<<20))
		if err != nil {
			add("提示", "待核实", "图片头无法识别，可能损坏、格式不支持或超出抽样范围")
			return sample.finish(file, info, add)
		}
		width, height = cfg.Width, cfg.Height
	} else {
		probeCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		probe := opts.FFprobePath
		if probe == "" {
			probe = "ffprobe"
		}
		cmd := exec.CommandContext(probeCtx, probe, "-v", "error",
			"-protocol_whitelist", "pipe", "-format_whitelist", qualityMediaFormatWhitelist,
			"-select_streams", "v:0", "-show_entries", "stream=width,height,duration:format=duration", "-of", "json", "pipe:0")
		cmd.Stdin = io.LimitReader(input, 8<<20)
		output, err := cmd.Output()
		var meta struct {
			Streams []struct {
				Width, Height int
			}
		}
		if err != nil || json.Unmarshal(output, &meta) != nil || len(meta.Streams) == 0 {
			sample.failed = true
			add("提示", "待核实", "未读到视频头：可能损坏、索引在尾部、探测超时或缺少 ffprobe")
			return sample.finish(file, info, add)
		}
		width, height = meta.Streams[0].Width, meta.Streams[0].Height
		sample.Seconds = float64(parseFFprobeDuration(output)) / 1000
		if compare && sample.full {
			if sample.Seconds <= 0 {
				sample.failed = true
				add("提示", "待核实", "时长未识别，仅比较字节")
			} else if sample.Seconds < 8 {
				sample.noteFrameFailure(errQualityIndex, add)
			} else {
				filter := qualityTimeFilter(sample.Seconds)
				sample.frames, err = qualityFrames(ctx, opts.FFmpegPath, io.NewSectionReader(input, 0, size), filter)
				if err != nil {
					sample.noteFrameFailure(err, add)
				}
			}
		}
	}
	sample.Width, sample.Height = width, height
	return sample.finish(file, info, add)
}

func (sample *qualitySample) noteFrameFailure(err error, add func(string, string, string)) {
	reason := "画面解码或读取失败"
	switch {
	case errors.Is(err, errQualityBatchBudget):
		reason = errQualityBatchBudget.Error()
	case errors.Is(err, errQualityBudget):
		reason = errQualityBudget.Error()
	case errors.Is(err, errQualityIndex):
		reason = "索引或编码不支持，或时长不足 8 秒"
	case errors.Is(err, errQualityStatic):
		reason = errQualityStatic.Error()
		sample.failed = true
	case errors.Is(err, context.DeadlineExceeded):
		reason = "画面取样超时"
		sample.failed = true
	default:
		sample.failed = true
	}
	add("提示", "待核实", reason+"，仅比较字节")
}

func (sample *qualitySample) finish(file *os.File, info os.FileInfo, add func(string, string, string)) bool {
	after, err := file.Stat()
	if err != nil || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		add("提示", "待核实", "读取期间文件发生变化")
		return false
	}
	if sample.Width <= 0 || sample.Height <= 0 {
		if !sample.failed && sample.kind == "image" {
			add("提示", "待核实", "未取得有效尺寸")
		}
	} else if min(sample.Width, sample.Height) < 480 {
		add("中", "低清候选", fmt.Sprintf("%d × %d，短边低于 480px", sample.Width, sample.Height))
	}
	return true
}
