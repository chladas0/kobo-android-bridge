package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"strconv"
	"time"
)

func (s *server) isAllowed(pkg string) bool {
	if pkg == "" {
		return true
	}
	for _, a := range s.allowed {
		if pkg == a {
			return true
		}
	}
	return false
}

// state reads the window state and, for the Kobo, brings the app back when something else has focus; left reports that it had to.
func (s *server) state(client string) (st WindowState, left bool) {
	st, err := s.dev.State()
	if err == nil {
		s.last = st
	}
	if err != nil || client != "kobo" || s.isAllowed(st.Focus) {
		return st, false
	}
	s.dev.LaunchApp()
	return st, true
}

func (s *server) frame(w http.ResponseWriter, r *http.Request) {
	client := s.client(r)
	if since := r.URL.Query().Get("since"); since != "" && since == strconv.FormatUint(s.screen.Seq(), 10) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	f, err := s.screen.Current()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	st, left := s.state(client)
	// diff=1 is the Kobo checking for changes that came after its last input, like a page still loading.
	if r.URL.Query().Get("diff") == "1" {
		if left {
			s.remember(client, nil)
			w.Header().Set("X-Exit", "1")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		img := toGray16(f, st.StatusBar, s.height)
		if box := s.remember(client, img); !box.Empty() {
			s.sendPNG(w, img, box, f.seq)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if left {
		if f, err = s.screen.Settle(f.seq, nil); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		st, _ = s.state(client)
	}
	img := toGray16(f, st.StatusBar, s.height)
	s.remember(client, img)
	s.sendPNG(w, img, img.Rect, f.seq)
}

func (s *server) input(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	n := func(k string) int { v, _ := strconv.Atoi(q.Get(k)); return v }
	client := s.client(r)

	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	base, err := s.screen.Current()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	// The white band over a shown status bar, and the top edge where a swipe pulls down the notification shade, take no input.
	shade := max(24, s.last.StatusBar)
	wasReading := reading(s.last)
	// With the toolbars showing, the app's first edge tap only hides them; hide them first so the tap turns the page.
	edge := (q.Get("action") == "tap" && edgeTap(n("x"), n("y"), base.w, base.h)) || q.Get("action") == "page"
	if client == "kobo" && wasReading && edge {
		base = s.hideToolbars(base, 0)
	}
	switch q.Get("action") {
	case "tap":
		if n("y") >= shade {
			err = s.dev.Tap(n("x"), n("y"))
		}
	case "hold":
		if n("y") >= shade {
			err = s.dev.Hold(n("x"), n("y"))
		}
	case "swipe":
		x1, y1, x2, y2 := n("x1"), n("y1"), n("x2"), n("y2")
		// Page turns in readers react only to a fast fling; vertical swipes scroll lists, so they go slower.
		ms := 300
		if abs(x2-x1) > abs(y2-y1) {
			ms = 60
		}
		if y1 >= shade {
			err = s.dev.Swipe(x1, y1, x2, y2, ms)
		}
	case "page":
		// The app has no key for page turns; it turns pages on an edge tap. It hides the status bar only while reading, so elsewhere the page buttons do nothing.
		if wasReading {
			err = s.dev.Tap(pageTapX(q.Get("dir"), base.w), base.h/2)
		}
	case "key":
		err = s.dev.Key(q.Get("key"))
	case "text":
		err = s.dev.Text(q.Get("text"))
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	// The window state is read while the screen settles; it changes together with the first new frame.
	type stateResult struct {
		st   WindowState
		left bool
	}
	stateCh := make(chan stateResult, 1)
	f, err := s.screen.Settle(base.seq, func() {
		go func() {
			st, left := s.state(client)
			stateCh <- stateResult{st, left}
		}()
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	var st WindowState
	var left bool
	select {
	case res := <-stateCh:
		st, left = res.st, res.left
	default:
		if f.seq == base.seq {
			// Nothing changed on screen, so onChange never ran.
			st, left = s.state(client)
		} else {
			res := <-stateCh
			st, left = res.st, res.left
		}
	}
	// Leaving the app (back on its main screen, home, a link to another app) means leaving the bridge.
	if left {
		s.remember(client, nil)
		w.Header().Set("X-Exit", "1")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// The app shows its toolbars over a book it has just opened; hide them so the first page is clean.
	if client == "kobo" && !wasReading && reading(st) {
		f = s.hideToolbars(f, 2*time.Second)
	}
	img := toGray16(f, st.StatusBar, s.height)
	box := s.remember(client, img)
	if box.Empty() {
		w.Header().Set("X-Seq", strconv.FormatUint(f.seq, 10))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if client != "kobo" {
		box = img.Rect
	}
	s.sendPNG(w, img, box, f.seq)
}

// remember stores what a client now shows and returns the area that changed since its last frame.
func (s *server) remember(client string, img *image.Paletted) image.Rectangle {
	s.sentMu.Lock()
	defer s.sentMu.Unlock()
	prev := s.lastSent[client]
	s.lastSent[client] = img
	if img == nil {
		return image.Rectangle{}
	}
	return diffBox(prev, img)
}

var pngEnc = png.Encoder{CompressionLevel: png.BestSpeed}

func (s *server) sendPNG(w http.ResponseWriter, img *image.Paletted, box image.Rectangle, seq uint64) {
	var buf bytes.Buffer
	if err := pngEnc.Encode(&buf, img.SubImage(box)); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/png")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Screen", fmt.Sprintf("%d,%d", img.Rect.Dx(), img.Rect.Dy()))
	h.Set("X-Region", fmt.Sprintf("%d,%d,%d,%d", box.Min.X, box.Min.Y, box.Dx(), box.Dy()))
	h.Set("X-Seq", strconv.FormatUint(seq, 10))
	h.Set("Content-Length", strconv.Itoa(buf.Len()))
	w.Write(buf.Bytes())
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
