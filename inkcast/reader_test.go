package main

import "testing"

func TestToolbarShown(t *testing.T) {
	const w, h = 200, 300
	// The reader's toolbar: a light gray shadow low on the screen with white edges.
	toolbar := solidFrame(w, h, 255)
	for x := 15; x < 185; x++ {
		toolbar.set(x, 294, 220)
	}
	// The library's bottom bar: gray across the full width, higher up.
	library := solidFrame(w, h, 255)
	for x := 0; x < w; x++ {
		library.set(x, 250, 220)
	}
	// A page of text: dark strokes, never a mostly gray row.
	text := solidFrame(w, h, 255)
	for y := 20; y < h; y += 6 {
		for x := 10; x < 190; x += 3 {
			text.set(x, y, 30)
		}
	}
	// The same shadow, but touching the screen edges, is not the floating card.
	edges := solidFrame(w, h, 255)
	for x := 0; x < w; x++ {
		edges.set(x, 294, 220)
	}
	for name, tt := range map[string]struct {
		f    *frame
		want bool
	}{"toolbar": {toolbar, true}, "library": {library, false}, "text": {text, false}, "edges": {edges, false}} {
		if got := toolbarShown(toGray16(tt.f, 0, 0)); got != tt.want {
			t.Errorf("%s: toolbarShown=%v, want %v", name, got, tt.want)
		}
	}
}

func TestReaderLayout(t *testing.T) {
	const w, h = 1072, 1448
	for _, tt := range []struct {
		x, y int
		want bool
	}{
		{10, 700, true},     // left edge
		{1060, 700, true},   // right edge
		{536, 700, false},   // middle of the page
		{10, 100, false},    // top toolbar
		{1060, 1400, false}, // bottom toolbar
	} {
		if got := edgeTap(tt.x, tt.y, w, h); got != tt.want {
			t.Errorf("edgeTap(%d, %d) = %v, want %v", tt.x, tt.y, got, tt.want)
		}
	}
	if got := pageTapX("prev", w); got != w*8/100 {
		t.Errorf("prev at %d, want %d", got, w*8/100)
	}
	if got := pageTapX("next", w); got != w*92/100 {
		t.Errorf("next at %d, want %d", got, w*92/100)
	}
	if !reading(WindowState{}) || reading(WindowState{StatusBar: 51}) {
		t.Error("reading should mean no status bar")
	}
}
