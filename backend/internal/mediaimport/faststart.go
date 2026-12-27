package mediaimport

import (
	"context"
	"encoding/binary"
	"io"
	"math"
	"os"
	"reflect"
	"time"
)

// Restrict relocation to ordinary non-fragmented files with a single mdat
// and a final moov. Keep media samples and metadata byte-for-byte intact.
type mp4Layout struct{ data, payload, movie, size int64 }

func tailMovie(f *os.File, size int64) (mp4Layout, bool) {
	var layout mp4Layout
	var header [16]byte
	for pos, boxes := int64(0), 0; pos < size && boxes < 1024; boxes++ {
		if _, err := f.ReadAt(header[:8], pos); err != nil {
			break
		}
		length := int64(binary.BigEndian.Uint32(header[:4]))
		prefix := int64(8)
		if length == 1 {
			if _, err := f.ReadAt(header[8:], pos+8); err != nil {
				break
			}
			length = int64(binary.BigEndian.Uint64(header[8:]))
			prefix = 16
		}
		if length < prefix || length > size-pos {
			break
		}
		switch string(header[4:8]) {
		case "ftyp":
			if pos != 0 || length < 16 {
				return layout, false
			}
		case "free", "skip":
			if pos == 0 {
				return layout, false
			}
		case "mdat":
			if pos == 0 || layout.data != 0 {
				return layout, false
			}
			layout.data = pos
			layout.payload = pos + prefix
		case "moov":
			layout.movie = pos
			layout.size = length
			return layout, layout.data > 0 && pos+length == size && length <= 32<<20 && prefix == 8
		default:
			return layout, false
		}
		pos += length
	}
	return layout, false
}

// The only absolute offsets supported here are normal sample chunk tables.
func (layout mp4Layout) relocate(boxes []byte, depth int) (int, bool) {
	tables := 0
	for len(boxes) > 0 {
		if len(boxes) < 8 {
			return 0, false
		}
		size := int(binary.BigEndian.Uint32(boxes))
		if size < 8 || size > len(boxes) {
			return 0, false
		}
		kind := string(boxes[4:8])
		body := boxes[8:size]
		boxes = boxes[size:]
		switch kind {
		case "trak", "mdia", "minf", "stbl":
			if depth >= 4 || kind != [4]string{"trak", "mdia", "minf", "stbl"}[depth] {
				return 0, false
			}
			count, ok := layout.relocate(body, depth+1)
			if !ok || count != 1 {
				return 0, false
			}
			tables += count
		case "stco", "co64":
			if depth != 4 || len(body) < 8 || binary.BigEndian.Uint32(body) != 0 {
				return 0, false
			}
			width := 4
			if kind == "co64" {
				width = 8
			}
			count := int(binary.BigEndian.Uint32(body[4:]))
			body = body[8:]
			if count == 0 || len(body)%width != 0 || len(body)/width != count {
				return 0, false
			}
			for len(body) > 0 {
				offset := int64(binary.BigEndian.Uint32(body))
				if width == 8 {
					offset = int64(binary.BigEndian.Uint64(body))
				}
				if offset < layout.payload || offset >= layout.movie {
					return 0, false
				}
				offset += layout.size
				if width == 4 {
					if offset > math.MaxUint32 {
						return 0, false
					}
					binary.BigEndian.PutUint32(body, uint32(offset))
				} else {
					binary.BigEndian.PutUint64(body, uint64(offset))
				}
				body = body[width:]
			}
			tables++
		case "mvhd", "tkhd", "edts", "mdhd", "hdlr", "vmhd", "smhd", "dinf", "stsd", "stts", "ctts", "stss", "stsc", "stsz", "stz2", "sgpd", "sbgp", "sdtp", "udta", "free":
		default:
			return 0, false
		}
	}
	return tables, true
}

func (m *Manager) fastStart(ctx context.Context, path string, size int64, original mediaInfo) {
	if len(original.Streams) == 0 || original.Duration == "" || original.Duration == "N/A" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	src, err := os.Open(path)
	if err != nil {
		return
	}
	defer src.Close()
	layout, ok := tailMovie(src, size)
	if !ok || m.ensureDiskSpace(size) != nil {
		return
	}
	movie := make([]byte, layout.size)
	if _, err := src.ReadAt(movie, layout.movie); err != nil {
		return
	}
	if n, ok := layout.relocate(movie[8:], 0); !ok || n != len(original.Streams) {
		return
	}
	tmp, err := os.CreateTemp(m.uploadDir, ".remote-faststart-*.part")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	w := m.UploadWriter(ctx, tmp)
	if _, err := io.CopyN(w, src, layout.data); err != nil {
		return
	}
	if _, err := w.Write(movie); err != nil {
		return
	}
	if _, err := io.CopyN(w, src, layout.movie-layout.data); err != nil {
		return
	}
	if tmp.Sync() != nil || tmp.Close() != nil || src.Close() != nil {
		return
	}
	info, err := m.probeFile(ctx, m.ffprobePath, tmp.Name())
	if err != nil || !reflect.DeepEqual(info, original) || ctx.Err() != nil {
		return
	}
	// Only the uncommitted staging name is replaced, in the same directory.
	_ = os.Rename(tmp.Name(), path)
}
