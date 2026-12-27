package v2

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	_ "golang.org/x/image/webp"
)

const (
	DefaultThumbnailMaxDimension = 480
	DefaultThumbnailQuality      = 82
	DefaultMaxImageBytes         = 32 << 20
	DefaultMaxImagePixels        = 32_000_000
	DefaultMaxDecodeConcurrency  = 2
	DefaultThumbCacheMaxBytes    = 16 << 20
	DefaultThumbCacheMaxEntries  = 256
	maxThumbnailBytes            = 2 << 20
)

// ErrImageUnavailable covers missing, unreadable, unsupported, corrupt and
// over-limit image sources. Callers must map it to the same 404 as hidden
// items so the response never distinguishes filesystem state.
var ErrImageUnavailable = errors.New("v2: image unavailable")

type ImageOptions struct {
	ThumbnailMaxDimension int
	ThumbnailQuality      int
	MaxImageBytes         int64
	MaxImagePixels        int64
	MaxDecodeConcurrency  int
	CacheMaxBytes         int64
	CacheMaxEntries       int
}

func (o ImageOptions) withDefaults() ImageOptions {
	if o.ThumbnailMaxDimension <= 0 {
		o.ThumbnailMaxDimension = DefaultThumbnailMaxDimension
	}
	if o.ThumbnailMaxDimension > 2048 {
		o.ThumbnailMaxDimension = 2048
	}
	if o.ThumbnailQuality <= 0 || o.ThumbnailQuality > 100 {
		o.ThumbnailQuality = DefaultThumbnailQuality
	}
	if o.MaxImageBytes <= 0 {
		o.MaxImageBytes = DefaultMaxImageBytes
	}
	if o.MaxImagePixels <= 0 {
		o.MaxImagePixels = DefaultMaxImagePixels
	}
	if o.MaxDecodeConcurrency <= 0 {
		o.MaxDecodeConcurrency = DefaultMaxDecodeConcurrency
	}
	if o.CacheMaxBytes <= 0 {
		o.CacheMaxBytes = DefaultThumbCacheMaxBytes
	}
	if o.CacheMaxEntries <= 0 {
		o.CacheMaxEntries = DefaultThumbCacheMaxEntries
	}
	return o
}

type ImageCacheStats struct {
	Hits      int64
	Misses    int64
	Evictions int64
	Decodes   int64
	Entries   int
	Bytes     int64
}

type thumbEntry struct {
	key  string
	data []byte
}

type thumbCache struct {
	mu         sync.Mutex
	order      *list.List
	items      map[string]*list.Element
	bytes      int64
	maxBytes   int64
	maxEntries int
	evictions  int64
}

func newThumbCache(maxBytes int64, maxEntries int) *thumbCache {
	return &thumbCache{
		order:      list.New(),
		items:      make(map[string]*list.Element),
		maxBytes:   maxBytes,
		maxEntries: maxEntries,
	}
}

func (c *thumbCache) get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.items[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(elem)
	return elem.Value.(*thumbEntry).data, true
}

func (c *thumbCache) put(key string, data []byte) {
	if int64(len(data)) > c.maxBytes || c.maxEntries <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.items[key]; ok {
		old := elem.Value.(*thumbEntry)
		c.bytes -= int64(len(old.data))
		old.data = data
		c.bytes += int64(len(data))
		c.order.MoveToFront(elem)
	} else {
		elem := c.order.PushFront(&thumbEntry{key: key, data: data})
		c.items[key] = elem
		c.bytes += int64(len(data))
	}
	for c.order.Len() > c.maxEntries || c.bytes > c.maxBytes {
		back := c.order.Back()
		if back == nil {
			break
		}
		entry := back.Value.(*thumbEntry)
		delete(c.items, entry.key)
		c.order.Remove(back)
		c.bytes -= int64(len(entry.data))
		c.evictions++
	}
}

func (c *thumbCache) stats() (entries int, bytes int64, evictions int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len(), c.bytes, c.evictions
}

type thumbnailResult struct {
	data []byte
	hit  bool
}

// ImageService serves validated originals and bounded, memory-cached
// thumbnails from one read-only library root. The root is opened with
// os.OpenRoot so symlinks and relative paths cannot escape it even under
// concurrent filesystem changes. No client-supplied path ever reaches it.
type ImageService struct {
	root    *os.Root
	opts    ImageOptions
	sem     chan struct{}
	cache   *thumbCache
	hits    atomic.Int64
	misses  atomic.Int64
	decodes atomic.Int64

	inflight mediaFlights[thumbnailResult]
}

func NewImageService(mediaRoot string, opts ImageOptions) (*ImageService, error) {
	mediaRoot = strings.TrimSpace(mediaRoot)
	if mediaRoot == "" {
		return nil, errors.New("v2 image service: media root is required")
	}
	info, err := os.Stat(mediaRoot)
	if err != nil {
		return nil, fmt.Errorf("stat v2 media root: %w", err)
	}
	if !info.IsDir() {
		return nil, errors.New("v2 image service: media root is not a directory")
	}
	root, err := os.OpenRoot(mediaRoot)
	if err != nil {
		return nil, fmt.Errorf("open v2 media root: %w", err)
	}
	opts = opts.withDefaults()
	return &ImageService{
		root:  root,
		opts:  opts,
		sem:   make(chan struct{}, opts.MaxDecodeConcurrency),
		cache: newThumbCache(opts.CacheMaxBytes, opts.CacheMaxEntries),
	}, nil
}

func (s *ImageService) Close() error {
	if s == nil || s.root == nil {
		return nil
	}
	return s.root.Close()
}

// ClearThumbnails drops completed previews. Readers retain their byte slices
// and in-flight decodes publish normally after the lock is released.
func (s *ImageService) ClearThumbnails() {
	if s == nil || s.cache == nil {
		return
	}
	c := s.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.items)
	c.order.Init()
	c.bytes = 0
}

func (s *ImageService) CacheStats() ImageCacheStats {
	if s == nil || s.cache == nil {
		return ImageCacheStats{}
	}
	entries, bytes, evictions := s.cache.stats()
	return ImageCacheStats{
		Hits:      s.hits.Load(),
		Misses:    s.misses.Load(),
		Evictions: evictions,
		Decodes:   s.decodes.Load(),
		Entries:   entries,
		Bytes:     bytes,
	}
}

func imageContentType(format string) string {
	switch format {
	case "jpeg":
		return "image/jpeg"
	case "png":
		return "image/png"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	default:
		return ""
	}
}

func (s *ImageService) acquire(ctx context.Context) error {
	select {
	case s.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *ImageService) release() {
	<-s.sem
}

func (s *ImageService) open(src *ImageSource) (*os.File, os.FileInfo, error) {
	if s == nil || s.root == nil || src == nil || ValidateRelPath(src.Path) != nil {
		return nil, nil, ErrImageUnavailable
	}
	file, err := openMediaSource(s.root, src.Path, src.phase, src.SizeBytes, src.MtimeNS, src.dev, src.Inode)
	if err != nil {
		return nil, nil, ErrImageUnavailable
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > s.opts.MaxImageBytes {
		file.Close()
		return nil, nil, ErrImageUnavailable
	}
	return file, info, nil
}

// Fully decode even originals to reject truncated or corrupt sources.
func (s *ImageService) load(ctx context.Context, file *os.File) ([]byte, string, image.Image, error) {
	data, err := io.ReadAll(io.LimitReader(file, s.opts.MaxImageBytes+1))
	if err != nil || int64(len(data)) > s.opts.MaxImageBytes || len(data) == 0 {
		return nil, "", nil, ErrImageUnavailable
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", nil, ErrImageUnavailable
	}
	contentType := imageContentType(format)
	if contentType == "" || config.Width <= 0 || config.Height <= 0 {
		return nil, "", nil, ErrImageUnavailable
	}
	if int64(config.Width) > s.opts.MaxImagePixels/int64(config.Height) {
		return nil, "", nil, ErrImageUnavailable
	}
	if ctx.Err() != nil {
		return nil, "", nil, ctx.Err()
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", nil, ErrImageUnavailable
	}
	s.decodes.Add(1)
	return data, contentType, decoded, nil
}

// Original returns the validated original bytes and their content type.
func (s *ImageService) Original(ctx context.Context, src *ImageSource) ([]byte, string, error) {
	if s == nil {
		return nil, "", ErrImageUnavailable
	}
	if err := s.acquire(ctx); err != nil {
		return nil, "", err
	}
	defer s.release()
	file, _, err := s.open(src)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()
	data, contentType, _, err := s.load(ctx, file)
	if err != nil {
		return nil, "", err
	}
	return data, contentType, nil
}

func thumbnailCacheKey(src *ImageSource) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d\x00%d\x00%d", src.ItemID, src.Path, src.SizeBytes, src.MtimeNS, src.Inode)))
	return hex.EncodeToString(sum[:])
}

// Thumbnail returns a bounded JPEG preview. Cache lookup happens only after
// the caller has authenticated and verified item visibility; the key includes
// the item id and source fingerprint so moved or replaced files regenerate.
func (s *ImageService) Thumbnail(ctx context.Context, src *ImageSource) ([]byte, bool, error) {
	return s.thumbnail(ctx, src, false)
}

// SmallThumbnail is the only additional size, keeping variant counts bounded.
func (s *ImageService) SmallThumbnail(ctx context.Context, src *ImageSource) ([]byte, bool, error) {
	return s.thumbnail(ctx, src, true)
}

func (s *ImageService) thumbnail(ctx context.Context, src *ImageSource, small bool) ([]byte, bool, error) {
	if s == nil || src == nil || s.root == nil || ValidateRelPath(src.Path) != nil {
		return nil, false, ErrImageUnavailable
	}
	source := *src
	dimension := s.opts.ThumbnailMaxDimension
	if small {
		dimension = min(256, dimension)
	}
	signature := fmt.Sprintf("%s:%d:%s", thumbnailCacheKey(src), src.dev, src.phase)
	flightKey := fmt.Sprintf("%s:%d", signature, dimension)
	result, err := s.inflight.do(ctx, flightKey, func(ctx context.Context) (thumbnailResult, error) {
		if err := s.acquire(ctx); err != nil {
			return thumbnailResult{}, err
		}
		defer s.release()
		file, info, err := s.open(&source)
		if err != nil {
			return thumbnailResult{}, err
		}
		defer file.Close()
		variantKey := func(size int) string {
			return fmt.Sprintf("%s:%d:%d:%d", signature, info.Size(), info.ModTime().UnixNano(), size)
		}
		key := variantKey(dimension)
		if data, ok := s.cache.get(key); ok {
			s.hits.Add(1)
			return thumbnailResult{data, true}, nil
		}
		s.misses.Add(1)
		// The work header often already decoded the first gallery image.
		var decoded image.Image
		if dimension < s.opts.ThumbnailMaxDimension {
			if cached, ok := s.cache.get(variantKey(s.opts.ThumbnailMaxDimension)); ok {
				decoded, _ = jpeg.Decode(bytes.NewReader(cached))
			}
		}
		if decoded == nil {
			_, _, decoded, err = s.load(ctx, file)
			if err != nil {
				return thumbnailResult{}, err
			}
		}
		if ctx.Err() != nil {
			return thumbnailResult{}, ctx.Err()
		}
		data, err := encodeThumbnail(decoded, dimension, s.opts.ThumbnailQuality)
		if err != nil || len(data) > maxThumbnailBytes {
			return thumbnailResult{}, ErrImageUnavailable
		}
		if ctx.Err() != nil {
			return thumbnailResult{}, ctx.Err()
		}
		s.cache.put(key, data)
		return thumbnailResult{data, false}, nil
	})
	return result.data, result.hit, err
}

func encodeThumbnail(src image.Image, maxDimension, quality int) ([]byte, error) {
	frame := resizeToFit(src, maxDimension)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, frame, &jpeg.Options{Quality: quality}); err != nil {
		return nil, ErrImageUnavailable
	}
	return buf.Bytes(), nil
}

// resizeToFit downscales with bounded box sampling and flattens alpha onto
// white for JPEG output. Sources at or below the limit are only converted.
func resizeToFit(src image.Image, maxDimension int) image.Image {
	bounds := src.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	targetW, targetH := width, height
	if width > maxDimension || height > maxDimension {
		if width >= height {
			targetW = maxDimension
			targetH = max(1, int(int64(height)*int64(maxDimension)/int64(width)))
		} else {
			targetH = maxDimension
			targetW = max(1, int(int64(width)*int64(maxDimension)/int64(height)))
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, targetW, targetH))
	scaleX := float64(width) / float64(targetW)
	scaleY := float64(height) / float64(targetH)
	for ty := 0; ty < targetH; ty++ {
		sy0 := float64(ty) * scaleY
		sy1 := float64(ty+1) * scaleY
		stepsY := sampleSteps(sy1 - sy0)
		for tx := 0; tx < targetW; tx++ {
			sx0 := float64(tx) * scaleX
			sx1 := float64(tx+1) * scaleX
			stepsX := sampleSteps(sx1 - sx0)
			var rSum, gSum, bSum uint64
			var count uint64
			for iy := 0; iy < stepsY; iy++ {
				sy := int(sy0 + (float64(iy)+0.5)*(sy1-sy0)/float64(stepsY))
				if sy < 0 {
					sy = 0
				} else if sy >= height {
					sy = height - 1
				}
				for ix := 0; ix < stepsX; ix++ {
					sx := int(sx0 + (float64(ix)+0.5)*(sx1-sx0)/float64(stepsX))
					if sx < 0 {
						sx = 0
					} else if sx >= width {
						sx = width - 1
					}
					pixel := color.NRGBAModel.Convert(src.At(bounds.Min.X+sx, bounds.Min.Y+sy)).(color.NRGBA)
					alpha := uint64(pixel.A)
					// Composite over white so transparent PNG/GIF pixels stay visible in JPEG.
					rSum += (uint64(pixel.R)*alpha + 255*(255-alpha)) / 255
					gSum += (uint64(pixel.G)*alpha + 255*(255-alpha)) / 255
					bSum += (uint64(pixel.B)*alpha + 255*(255-alpha)) / 255
					count++
				}
			}
			if count == 0 {
				count = 1
			}
			offset := dst.PixOffset(tx, ty)
			dst.Pix[offset] = uint8(rSum / count)
			dst.Pix[offset+1] = uint8(gSum / count)
			dst.Pix[offset+2] = uint8(bSum / count)
			dst.Pix[offset+3] = 255
		}
	}
	return dst
}

func sampleSteps(span float64) int {
	if span <= 1 {
		return 1
	}
	steps := int(span + 0.5)
	if steps < 1 {
		steps = 1
	}
	if steps > 8 {
		steps = 8
	}
	return steps
}
