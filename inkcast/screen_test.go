package main

import (
	"image"
	"testing"
)

// solidFrame builds a w×h RGB frame filled with one gray value.
func solidFrame(w, h int, v byte) *frame {
	f := &frame{w: w, h: h, stride: w * 3, rgb: make([]byte, w*h*3)}
	for i := range f.rgb {
		f.rgb[i] = v
	}
	return f
}

func (f *frame) set(x, y int, v byte) {
	i := y*f.stride + 3*x
	f.rgb[i], f.rgb[i+1], f.rgb[i+2] = v, v, v
}

func TestToGray16(t *testing.T) {
	f := solidFrame(4, 6, 0)
	f.set(1, 4, 255)
	img := toGray16(f, 2, 5)
	if img.Rect != image.Rect(0, 0, 4, 5) {
		t.Fatalf("size %v, want 4x5 cut to HEIGHT", img.Rect)
	}
	for y := 0; y < 2; y++ {
		for x := 0; x < 4; x++ {
			if got := img.ColorIndexAt(x, y); got != 15 {
				t.Errorf("blanked row %d: index %d, want 15 (white)", y, got)
			}
		}
	}
	if got := img.ColorIndexAt(0, 3); got != 0 {
		t.Errorf("black pixel: index %d, want 0", got)
	}
	if got := img.ColorIndexAt(1, 4); got != 15 {
		t.Errorf("white pixel: index %d, want 15", got)
	}
}

func TestDiffBox(t *testing.T) {
	a := toGray16(solidFrame(10, 10, 255), 0, 0)
	if box := diffBox(a, a); !box.Empty() {
		t.Errorf("same image: box %v, want empty", box)
	}
	if box := diffBox(nil, a); box != a.Rect {
		t.Errorf("no previous image: box %v, want full %v", box, a.Rect)
	}
	f := solidFrame(10, 10, 255)
	f.set(2, 3, 0)
	f.set(6, 7, 0)
	if box := diffBox(a, toGray16(f, 0, 0)); box != image.Rect(2, 3, 7, 8) {
		t.Errorf("two changed pixels: box %v, want (2,3)-(7,8)", box)
	}
}

func TestBandChanged(t *testing.T) {
	a := toGray16(solidFrame(10, 10, 255), 0, 0)
	f := solidFrame(10, 10, 255)
	f.set(5, 8, 0)
	b := toGray16(f, 0, 0)
	if bandChanged(a, b, 0, 8) {
		t.Error("rows 0..8 changed, want unchanged")
	}
	if !bandChanged(a, b, 8, 10) {
		t.Error("rows 8..10 unchanged, want changed")
	}
}
