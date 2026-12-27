package mediaasset

import (
	"image"
	"math"
)

// FrameQuality describes cheap, dependency-free image statistics used to pick
// a representative video cover frame. It is intentionally conservative: the
// thresholds only reject frames that are plainly unusable (near pure black,
// near-uniform/blank, or heavily out of focus), never a merely dark or soft
// real scene when a better candidate exists.
type FrameQuality struct {
	MeanLuma  float64
	StdDev    float64
	P95Luma   float64
	Sharpness float64
	Black     bool
	Blank     bool
	Blurry    bool
}

// Acceptable reports whether a frame is usable as an automatic cover without
// falling back to another candidate.
func (q FrameQuality) Acceptable() bool {
	return !q.Black && !q.Blank && !q.Blurry
}

const (
	// Luma values are 0..255. A frame whose average and 95th percentile are
	// both very low is a black frame (including limited-range black at 16).
	frameBlackMeanLuma = 16.0
	frameBlackP95Luma  = 40.0
	// Near-zero standard deviation means a flat colour screen or blank frame.
	frameBlankStdDev = 5.0
	// Mean absolute neighbouring-pixel luma gradient. A normal video frame at
	// cover width is well above this; a severely blurred frame is near zero.
	frameSharpnessFloor = 1.2
	// Analysis is capped to roughly 200k sampled pixels so a large input can
	// never turn cover selection into an expensive image operation.
	frameQualitySampleCap = 200_000
)

// AnalyzeFrame computes luminance, contrast, blank/black and sharpness
// statistics for one decoded frame. It uses only the standard library and runs
// in a few milliseconds on a 480px-wide cover JPEG.
func AnalyzeFrame(img image.Image) FrameQuality {
	if img == nil {
		return FrameQuality{Black: true, Blank: true, Blurry: true}
	}
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return FrameQuality{Black: true, Blank: true, Blurry: true}
	}

	step := 1
	if pixels := width * height; pixels > frameQualitySampleCap {
		step = int(math.Ceil(math.Sqrt(float64(pixels) / frameQualitySampleCap)))
	}
	gridW := (width + step - 1) / step
	gridH := (height + step - 1) / step
	luma := make([]uint8, gridW*gridH)
	var histogram [256]int
	var sum, sumSquares float64
	for gy := 0; gy < gridH; gy++ {
		y := bounds.Min.Y + gy*step
		row := gy * gridW
		for gx := 0; gx < gridW; gx++ {
			x := bounds.Min.X + gx*step
			r, g, b, _ := img.At(x, y).RGBA()
			// RGBA components are 16-bit; convert to a rounded 0..255 luma.
			value := uint8(((299*r + 587*g + 114*b) / 1000) >> 8)
			luma[row+gx] = value
			histogram[value]++
			sum += float64(value)
			sumSquares += float64(value) * float64(value)
		}
	}
	count := float64(gridW * gridH)
	mean := sum / count
	variance := sumSquares/count - mean*mean
	if variance < 0 {
		variance = 0
	}
	stdDev := math.Sqrt(variance)

	p95 := 0
	target := int(math.Ceil(count * 0.95))
	seen := 0
	for value, n := range histogram {
		seen += n
		if seen >= target {
			p95 = value
			break
		}
	}

	var gradientSum float64
	gradientCount := 0
	for gy := 0; gy < gridH-1; gy++ {
		row := gy * gridW
		next := (gy + 1) * gridW
		for gx := 0; gx < gridW-1; gx++ {
			center := int(luma[row+gx])
			dx := int(luma[row+gx+1]) - center
			if dx < 0 {
				dx = -dx
			}
			dy := int(luma[next+gx]) - center
			if dy < 0 {
				dy = -dy
			}
			gradientSum += float64(dx+dy) / float64(2*step)
			gradientCount++
		}
	}
	sharpness := 0.0
	if gradientCount > 0 {
		sharpness = gradientSum / float64(gradientCount)
	}

	quality := FrameQuality{
		MeanLuma:  mean,
		StdDev:    stdDev,
		P95Luma:   float64(p95),
		Sharpness: sharpness,
	}
	quality.Black = mean <= frameBlackMeanLuma && float64(p95) <= frameBlackP95Luma
	if !quality.Black {
		quality.Blank = stdDev < frameBlankStdDev
	}
	if !quality.Black && !quality.Blank {
		quality.Blurry = sharpness < frameSharpnessFloor
	}
	return quality
}
