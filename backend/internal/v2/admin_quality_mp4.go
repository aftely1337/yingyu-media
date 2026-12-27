package v2

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
)

// The decoder receives only a sequential, video-only stream. Go owns every
// seek on the rooted source and validates the complete read plan first.
const (
	qualityIndexLimit  = 8 << 20
	qualityVideoLimit  = 32 << 20
	qualityDecodeLimit = 3600
)

var (
	errQualityBatchBudget = errors.New("本批取样预算不足")
	errQualityIndex       = errors.New("不支持的容器、编码或视频索引")
	errQualityBudget      = errors.New("索引或解码片段超过取样上限")
)

type qualityInput struct {
	ctx    context.Context
	source io.ReaderAt
	read   int64
}

func (r *qualityInput) ReadAt(p []byte, off int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.source.ReadAt(p, off)
	r.read += int64(n)
	return n, err
}

func qualityMoov(src io.ReaderAt, size int64) ([]byte, error) {
	var header [16]byte
	var off int64
	for i := 0; i < 64 && off <= size-8; i++ {
		if _, err := src.ReadAt(header[:8], off); err != nil {
			return nil, err
		}
		length := int64(binary.BigEndian.Uint32(header[:4]))
		start := int64(8)
		if length == 1 {
			if _, err := src.ReadAt(header[8:], off+8); err != nil {
				return nil, err
			}
			length = int64(binary.BigEndian.Uint64(header[8:]))
			start = 16
		}
		if length < start || length > size-off {
			return nil, errQualityIndex
		}
		if string(header[4:8]) == "moov" {
			if length > qualityIndexLimit {
				return nil, errQualityBudget
			}
			data := make([]byte, length-start)
			_, err := src.ReadAt(data, off+start)
			return data, err
		}
		off += length
	}
	return nil, errQualityIndex
}

// Only descend through known container boxes. Ignore other tracks and metadata.
func qualityBox(data []byte, name string) []byte {
	for len(data) >= 8 {
		n := int(binary.BigEndian.Uint32(data))
		if n < 8 || n > len(data) {
			return nil
		}
		if string(data[4:8]) == name {
			return data[8:n]
		}
		data = data[n:]
	}
	return nil
}

func qualityTable(data []byte, stride int) []byte {
	if len(data) < 8 || (len(data)-8)%stride != 0 || int(binary.BigEndian.Uint32(data[4:])) != (len(data)-8)/stride {
		return nil
	}
	return data[8:]
}

type qualityPacket struct {
	offset int64
	size   int
}

// Expand only bounded, non-fragmented sample tables with a single description.
func qualityPackets(table []byte, size int64) ([]qualityPacket, error) {
	sizes := qualityBox(table, "stsz")
	if len(sizes) < 12 || binary.BigEndian.Uint32(sizes[4:]) != 0 {
		return nil, errQualityIndex
	}
	lengths := qualityTable(sizes[4:], 4)
	count := len(lengths) / 4
	if count < qualityFrameCount {
		return nil, errQualityIndex
	}
	if count > 500000 {
		return nil, errQualityBudget
	}
	chunks := qualityTable(qualityBox(table, "stco"), 4)
	stride := 4
	if len(chunks) == 0 {
		stride = 8
		chunks = qualityTable(qualityBox(table, "co64"), 8)
	}
	runs := qualityTable(qualityBox(table, "stsc"), 12)
	if len(runs) == 0 || binary.BigEndian.Uint32(runs) != 1 {
		return nil, errQualityIndex
	}
	packets := make([]qualityPacket, 0, count)
	for chunk := 1; len(chunks) > 0; chunk++ {
		if len(runs) > 12 && int(binary.BigEndian.Uint32(runs[12:])) == chunk {
			runs = runs[12:]
		}
		n := int(binary.BigEndian.Uint32(runs[4:]))
		if n <= 0 || n > count-len(packets) || binary.BigEndian.Uint32(runs[8:]) != 1 {
			return nil, errQualityIndex
		}
		off := int64(binary.BigEndian.Uint32(chunks))
		if stride == 8 {
			off = int64(binary.BigEndian.Uint64(chunks))
		}
		chunks = chunks[stride:]
		for range n {
			length := int(binary.BigEndian.Uint32(lengths))
			if length <= 0 || off < 0 || off > size-int64(length) {
				return nil, errQualityIndex
			}
			packets = append(packets, qualityPacket{off, length})
			off += int64(length)
			lengths = lengths[4:]
		}
	}
	if len(packets) != count || len(runs) != 12 {
		return nil, errQualityIndex
	}
	return packets, nil
}

func qualityWords(values ...int) []byte {
	data := make([]byte, 0, 4*len(values))
	for _, v := range values {
		data = binary.BigEndian.AppendUint32(data, uint32(v))
	}
	return data
}

func qualityAtom(name string, parts ...[]byte) []byte {
	data := append(qualityWords(0), name...)
	for _, p := range parts {
		data = append(data, p...)
	}
	binary.BigEndian.PutUint32(data, uint32(len(data)))
	return data
}

// Keep whole sync intervals around the eight target frames, once each. Decoding
// a complete interval preserves frame order even when the stream has B frames.
func qualityIntervals(sync []byte, count int) ([]int, []string, error) {
	var indices []int
	var selectFrames []string
	start, point := 0, 0
	for start < count {
		end := start + 1
		if len(sync) > 0 {
			if int(binary.BigEndian.Uint32(sync)) != start+1 {
				return nil, nil, errQualityIndex
			}
			sync = sync[4:]
			end = count
			if len(sync) > 0 {
				end = int(binary.BigEndian.Uint32(sync)) - 1
			}
			if end <= start || end > count {
				return nil, nil, errQualityIndex
			}
		}
		selected := false
		for point < qualityFrameCount {
			target := (qualityPoints[point]*count + 99) / 100
			if target >= count {
				return nil, nil, errQualityIndex
			}
			if target >= end {
				break
			}
			selectFrames = append(selectFrames, fmt.Sprintf("eq(n,%d)", len(indices)+target-start))
			selected = true
			point++
		}
		if selected {
			if len(indices)+end-start > qualityDecodeLimit {
				return nil, nil, errQualityBudget
			}
			for i := start; i < end; i++ {
				indices = append(indices, i)
			}
		}
		start = end
	}
	if len(sync) != 0 || point != qualityFrameCount {
		return nil, nil, errQualityIndex
	}
	return indices, selectFrames, nil
}

func qualityMP4(src *qualityInput, sample *qualitySample, remaining int64) (io.Reader, string, error) {
	before := src.read
	moov, err := qualityMoov(src, sample.Size)
	if err != nil {
		return nil, "", err
	}
	track := qualityBox(moov, "trak")
	media := qualityBox(track, "mdia")
	handler := qualityBox(media, "hdlr")
	table := qualityBox(qualityBox(media, "minf"), "stbl")
	desc := qualityBox(table, "stsd")
	if len(desc) > 256<<10 || len(handler) > 4096 || len(qualityBox(track, "tkhd")) > 4096 || len(qualityBox(moov, "mvhd")) > 4096 {
		return nil, "", errQualityBudget
	}
	if len(handler) < 12 || string(handler[8:12]) != "vide" || len(desc) < 44 || binary.BigEndian.Uint32(desc[4:]) != 1 {
		return nil, "", errQualityIndex
	}
	switch string(desc[12:16]) {
	case "avc1", "hvc1", "hev1", "mp4v":
	default:
		return nil, "", errQualityIndex
	}
	sample.Width = int(binary.BigEndian.Uint16(desc[40:]))
	sample.Height = int(binary.BigEndian.Uint16(desc[42:]))
	mdhd := qualityBox(media, "mdhd")
	timing := qualityTable(qualityBox(table, "stts"), 8)
	if len(mdhd) > 4096 || len(mdhd) < 24 || mdhd[0] != 0 || len(timing) != 8 {
		return nil, "", errQualityIndex
	}
	scale := binary.BigEndian.Uint32(mdhd[12:])
	step := int(binary.BigEndian.Uint32(timing[4:]))
	if sample.Width > 8192 || sample.Height > 8192 {
		return nil, "", errQualityBudget
	}
	if scale == 0 || step <= 0 || sample.Width == 0 || sample.Height == 0 {
		return nil, "", errQualityIndex
	}
	packets, err := qualityPackets(table, sample.Size)
	if err != nil {
		return nil, "", err
	}
	if len(packets) != int(binary.BigEndian.Uint32(timing)) {
		return nil, "", errQualityIndex
	}
	sample.Seconds = float64(len(packets)) * float64(step) / float64(scale)
	if sample.Seconds < 8 || sample.Seconds > 86400 {
		return nil, "", errQualityIndex
	}
	syncBox := qualityBox(table, "stss")
	sync := qualityTable(syncBox, 4)
	if syncBox != nil && len(sync) == 0 {
		return nil, "", errQualityIndex
	}
	indices, filters, err := qualityIntervals(sync, len(packets))
	if err != nil {
		return nil, "", err
	}
	count := len(indices)
	lengths := qualityWords(0, 0, count)
	var readers []io.Reader
	total := 0
	for _, i := range indices {
		packet := packets[i]
		if packet.size > qualityVideoLimit-total {
			return nil, "", errQualityBudget
		}
		total += packet.size
		if int64(total)+src.read-before > remaining {
			return nil, "", errQualityBatchBudget
		}
		lengths = binary.BigEndian.AppendUint32(lengths, uint32(packet.size))
		readers = append(readers, io.NewSectionReader(src, packet.offset, int64(packet.size)))
	}
	// Build only a small header in memory. One chunk, no audio, edit lists,
	// external data references or source paths. Payload streams from SectionReaders.
	header := func(offset int) []byte {
		stbl := qualityAtom("stbl",
			qualityAtom("stsd", desc), qualityAtom("stts", qualityWords(0, 1, count, step)),
			qualityAtom("stsc", qualityWords(0, 1, 1, count, 1)), qualityAtom("stsz", lengths),
			qualityAtom("stco", qualityWords(0, 1, offset)))
		mdia := qualityAtom("mdia", qualityAtom("mdhd", mdhd), qualityAtom("hdlr", handler), qualityAtom("minf", stbl))
		return qualityAtom("moov", qualityAtom("mvhd", qualityBox(moov, "mvhd")), qualityAtom("trak", qualityAtom("tkhd", qualityBox(track, "tkhd")), mdia))
	}
	prefix := header(len(header(0)) + 8)
	prefix = append(prefix, qualityWords(total+8)...)
	prefix = append(prefix, "mdat"...)
	return io.MultiReader(bytes.NewReader(prefix), io.MultiReader(readers...)), "select='" + strings.Join(filters, "+") + "'", nil
}
