package main

import (
	"image"
	"time"
)

// The reader's layout, as fractions of the screen. The rules in this file come from Palmknihy's reader; reading apps
// that hide the status bar while a book is open and turn pages on an edge tap behave the same.
const (
	// A tap in the outer fifth of the width turns the page.
	edgeWidth = 0.2
	// Only the page between the toolbars counts as an edge; the toolbars' own buttons sit at the edges too.
	pageTop, pageBottom = 0.12, 0.85
	// Where a page button taps.
	nextPageX, prevPageX = 0.92, 0.08
)

// frac returns the fraction f of v, rounded down.
//
// @example frac(1448, pageTop)
// // Returns: 173
func frac(v int, f float64) int { return int(float64(v) * f) }

// reading reports whether a book is open: the app hides the status bar only then.
func reading(st WindowState) bool { return st.StatusBar == 0 }

// edgeTap reports whether a tap at x, y on a w×h screen turns the page.
//
// @example edgeTap(10, 700, 1072, 1448)
// // Returns: true
func edgeTap(x, y, w, h int) bool {
	return (x < frac(w, edgeWidth) || x > frac(w, 1-edgeWidth)) && y > frac(h, pageTop) && y < frac(h, pageBottom)
}

// pageTapX returns where along the width a page button taps; dir is "prev" or "next".
//
// @example pageTapX("prev", 1072)
// // Returns: 85
func pageTapX(dir string, w int) int {
	if dir == "prev" {
		return frac(w, prevPageX)
	}
	return frac(w, nextPageX)
}

// hideToolbars taps the middle of the page once when the reader's toolbars are showing, waiting up to `wait` for
// them to appear; a tap in the middle never turns a page. It returns the frame on screen afterwards.
func (s *server) hideToolbars(f *frame, wait time.Duration) *frame {
	for deadline := time.Now().Add(wait); ; {
		if toolbarShown(toGray16(f, 0, s.height)) {
			break
		}
		if !time.Now().Before(deadline) {
			return f
		}
		time.Sleep(150 * time.Millisecond)
		cur, err := s.screen.Current()
		if err != nil {
			return f
		}
		f = cur
	}
	if s.dev.Tap(f.w/2, f.h/2) != nil {
		return f
	}
	// The toolbars go away a few hundred ms after the tap; an edge tap sent before that would only hide them.
	for deadline := time.Now().Add(1500 * time.Millisecond); time.Now().Before(deadline); {
		time.Sleep(100 * time.Millisecond)
		cur, err := s.screen.Current()
		if err != nil {
			return f
		}
		if f = cur; !toolbarShown(toGray16(f, 0, s.height)) {
			break
		}
	}
	next, err := s.screen.Settle(f.seq, nil)
	if err != nil {
		return f
	}
	return next
}

// toolbarShown reports whether the reader's bottom toolbar is on screen: its floating card casts a light gray
// shadow across most of the width in the bottom 5% of the screen, with white at both edges. No page of text
// does that, and the full-width bar of the app's library sits higher.
func toolbarShown(img *image.Paletted) bool {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	for y := h * 95 / 100; y < h; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+w]
		if row[0] != 15 || row[w-1] != 15 {
			continue
		}
		gray := 0
		for _, v := range row {
			if v >= 9 && v <= 14 {
				gray++
			}
		}
		if gray > w*6/10 {
			return true
		}
	}
	return false
}
