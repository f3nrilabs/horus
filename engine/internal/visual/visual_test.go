package visual

import (
	"image"
	"image/color"
	"testing"
)

func makeStriped(c1, c2 color.RGBA, vertical bool) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 128, 96))
	for y := 0; y < 96; y++ {
		for x := 0; x < 128; x++ {
			cond := y < 48
			if vertical {
				cond = x < 64
			}
			if cond {
				img.Set(x, y, c1)
			} else {
				img.Set(x, y, c2)
			}
		}
	}
	return img
}

func TestCompareImages(t *testing.T) {
	dark := color.RGBA{11, 7, 16, 255}
	amber := color.RGBA{255, 184, 107, 255}
	white := color.RGBA{245, 245, 245, 255}
	blue := color.RGBA{30, 90, 220, 255}

	a := makeStriped(dark, amber, false)
	same := makeStriped(color.RGBA{14, 9, 20, 255}, color.RGBA{250, 180, 100, 255}, false)
	diff := makeStriped(white, blue, true)

	rSame := CompareImages(a, same)
	if rSame.Combined < 0.88 {
		t.Fatalf("expected high similarity for cloned layout, got %+v", rSame)
	}

	rDiff := CompareImages(a, diff)
	if rDiff.Combined >= rSame.Combined {
		t.Fatalf("expected different layout/colors (%v) to score lower than clone (%v)", rDiff.Combined, rSame.Combined)
	}
}
