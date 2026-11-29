// Package visual provides zero-dependency, pure-Go perceptual image hashing
// (dHash) and color-palette similarity so Horus can compare official brand
// screenshots against suspicious candidate pages at zero external API cost.
package visual

import (
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"math/bits"
	"os"
)

// Result holds perceptual hash and color comparison metrics between two images.
type Result struct {
	OfficialHash    string
	CandidateHash   string
	HammingDistance int
	HashSimilarity  float64
	ColorSimilarity float64
	Combined        float64
}

// CompareFiles decodes two PNG/JPEG images from disk and returns perceptual
// dHash + average color similarity in [0,1].
func CompareFiles(officialPath, candidatePath string) (Result, error) {
	imgA, err := decodeImage(officialPath)
	if err != nil {
		return Result{}, fmt.Errorf("official image: %w", err)
	}
	imgB, err := decodeImage(candidatePath)
	if err != nil {
		return Result{}, fmt.Errorf("candidate image: %w", err)
	}
	return CompareImages(imgA, imgB), nil
}

// CompareImages computes dHash (64-bit) and 4x4 grid color similarity directly
// from decoded Go images.
func CompareImages(a, b image.Image) Result {
	ha := dHash64(a)
	hb := dHash64(b)
	dist := bits.OnesCount64(ha ^ hb)
	hashSim := 1.0 - float64(dist)/64.0
	if hashSim < 0 {
		hashSim = 0
	}

	colSim := gridColorSimilarity(a, b)
	combined := 0.70*hashSim + 0.30*colSim
	return Result{
		OfficialHash:    fmt.Sprintf("%016x", ha),
		CandidateHash:   fmt.Sprintf("%016x", hb),
		HammingDistance: dist,
		HashSimilarity:  hashSim,
		ColorSimilarity: colSim,
		Combined:        combined,
	}
}

func decodeImage(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	return img, err
}

// dHash64 computes a 64-bit difference hash (32 horizontal + 32 vertical
// luminance comparisons) with a 0.5 tolerance so flat regions do not jitter.
func dHash64(img image.Image) uint64 {
	grayH := sampleGrid(img, 9, 4)
	grayV := sampleGrid(img, 8, 5)
	var h uint64
	var bit uint
	for y := 0; y < 4; y++ {
		for x := 0; x < 8; x++ {
			if grayH[y*9+x]-grayH[y*9+x+1] > 0.5 {
				h |= 1 << bit
			}
			bit++
		}
	}
	for y := 0; y < 4; y++ {
		for x := 0; x < 8; x++ {
			if grayV[y*8+x]-grayV[(y+1)*8+x] > 0.5 {
				h |= 1 << bit
			}
			bit++
		}
	}
	return h
}

func sampleGrid(img image.Image, w, h int) []float64 {
	b := img.Bounds()
	out := make([]float64, w*h)
	dx := b.Dx()
	dy := b.Dy()
	if dx <= 0 || dy <= 0 {
		return out
	}
	for gy := 0; gy < h; gy++ {
		y0 := b.Min.Y + gy*dy/h
		y1 := b.Min.Y + (gy+1)*dy/h
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for gx := 0; gx < w; gx++ {
			x0 := b.Min.X + gx*dx/w
			x1 := b.Min.X + (gx+1)*dx/w
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var sum float64
			var cnt int
			// Stride by step so huge 1920x1080 PNGs stay sub-20ms.
			stepX := max1((x1 - x0) / 12)
			stepY := max1((y1 - y0) / 12)
			for y := y0; y < y1; y += stepY {
				for x := x0; x < x1; x += stepX {
					r, g, bl, _ := img.At(x, y).RGBA()
					lum := 0.299*float64(r>>8) + 0.587*float64(g>>8) + 0.114*float64(bl>>8)
					sum += lum
					cnt++
				}
			}
			if cnt > 0 {
				out[gy*w+gx] = sum / float64(cnt)
			}
		}
	}
	return out
}

func gridColorSimilarity(a, b image.Image) float64 {
	ga := sampleRGBGrid(a, 4, 4)
	gb := sampleRGBGrid(b, 4, 4)
	if len(ga) == 0 || len(ga) != len(gb) {
		return 0
	}
	var diff float64
	for i := range ga {
		diff += math.Abs(ga[i] - gb[i])
	}
	avgDiff := diff / float64(len(ga)) // in [0, 255]
	sim := 1.0 - (avgDiff / 255.0)
	if sim < 0 {
		return 0
	}
	return sim
}

func sampleRGBGrid(img image.Image, w, h int) []float64 {
	b := img.Bounds()
	out := make([]float64, w*h*3)
	dx := b.Dx()
	dy := b.Dy()
	if dx <= 0 || dy <= 0 {
		return out
	}
	for gy := 0; gy < h; gy++ {
		y0 := b.Min.Y + gy*dy/h
		y1 := b.Min.Y + (gy+1)*dy/h
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for gx := 0; gx < w; gx++ {
			x0 := b.Min.X + gx*dx/w
			x1 := b.Min.X + (gx+1)*dx/w
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var sr, sg, sb float64
			var cnt int
			stepX := max1((x1 - x0) / 8)
			stepY := max1((y1 - y0) / 8)
			for y := y0; y < y1; y += stepY {
				for x := x0; x < x1; x += stepX {
					r, g, bl, _ := img.At(x, y).RGBA()
					sr += float64(r >> 8)
					sg += float64(g >> 8)
					sb += float64(bl >> 8)
					cnt++
				}
			}
			idx := (gy*w + gx) * 3
			if cnt > 0 {
				out[idx] = sr / float64(cnt)
				out[idx+1] = sg / float64(cnt)
				out[idx+2] = sb / float64(cnt)
			}
		}
	}
	return out
}

func max1(n int) int {
	if n < 1 {
		return 1
	}
	return n
}
