package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"log"
	"sync"
	"time"

	"github.com/chladas0/kobo-android-bridge/inkcast/internal/adb"
)

// frame is one raw RGB888 frame from screenrecord.
type frame struct {
	seq    uint64
	at     time.Time
	w, h   int
	stride int
	rgb    []byte
}

// Screen keeps a screenrecord frame stream open while someone uses it; the stream emits a frame only when the display changes.
type Screen struct {
	adb  *adb.Client
	idle time.Duration

	mu      sync.Mutex
	cond    *sync.Cond
	cur     *frame
	seq     uint64
	lastUse time.Time
	stream  *adb.Stream
	once    sync.Once
}

func NewScreen(c *adb.Client) *Screen {
	s := &Screen{adb: c, idle: 2 * time.Minute}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *Screen) touch() {
	s.once.Do(func() {
		go s.loop()
		go s.reaper()
	})
	s.mu.Lock()
	s.lastUse = time.Now()
	s.cond.Broadcast()
	s.mu.Unlock()
}

func (s *Screen) active() bool { return time.Since(s.lastUse) < s.idle }

func (s *Screen) loop() {
	for {
		s.mu.Lock()
		for !s.active() {
			s.cond.Wait()
		}
		s.mu.Unlock()
		if err := s.record(); err != nil && !errors.Is(err, io.EOF) {
			log.Printf("screen: %v", err)
			time.Sleep(time.Second)
		}
	}
}

// reaper stops the stream when nobody has asked for the screen for a while.
func (s *Screen) reaper() {
	for range time.Tick(10 * time.Second) {
		s.mu.Lock()
		if !s.active() && s.stream != nil {
			s.stream.Close()
			s.stream = nil
			s.cur = nil
		}
		s.mu.Unlock()
	}
}

func (s *Screen) record() error {
	st, err := s.adb.Open("exec:screenrecord --output-format=frames --time-limit=180 -")
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.stream = st
	s.mu.Unlock()
	defer st.Close()
	r := bufio.NewReaderSize(st, 1<<20)
	var hdr [20]byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return err
		}
		n := binary.LittleEndian.Uint32(hdr[0:])
		f := &frame{
			at:     time.Now(),
			w:      int(binary.LittleEndian.Uint32(hdr[4:])),
			h:      int(binary.LittleEndian.Uint32(hdr[8:])),
			stride: int(binary.LittleEndian.Uint32(hdr[12:])),
		}
		if format := binary.LittleEndian.Uint32(hdr[16:]); format != 3 || n < 16 {
			return fmt.Errorf("unexpected frame format %d", format)
		}
		f.rgb = make([]byte, n-16)
		if _, err := io.ReadFull(r, f.rgb); err != nil {
			return err
		}
		// screenrecord sends a frame again unchanged a moment after a change; taking it for a change would make every
		// input wait for the screen to go still a second time.
		s.mu.Lock()
		last := s.cur
		s.mu.Unlock()
		if last != nil && last.w == f.w && last.h == f.h && bytes.Equal(last.rgb, f.rgb) {
			continue
		}
		s.mu.Lock()
		s.seq++
		f.seq = s.seq
		s.cur = f
		s.cond.Broadcast()
		s.mu.Unlock()
	}
}

// waitNewer returns the first frame with seq > after, or nil when none comes in time.
func (s *Screen) waitNewer(after uint64, timeout time.Duration) *frame {
	deadline := time.Now().Add(timeout)
	t := time.AfterFunc(timeout, func() {
		s.mu.Lock()
		s.cond.Broadcast()
		s.mu.Unlock()
	})
	defer t.Stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	for (s.cur == nil || s.cur.seq <= after) && time.Now().Before(deadline) {
		s.cond.Wait()
	}
	if s.cur == nil || s.cur.seq <= after {
		return nil
	}
	return s.cur
}

// Current returns the latest frame, waiting for the first one after the stream starts.
func (s *Screen) Current() (*frame, error) {
	s.touch()
	if f := s.waitNewer(0, 5*time.Second); f != nil {
		return f, nil
	}
	return nil, errors.New("no frame from screenrecord")
}

// Seq is the sequence number of the latest frame.
func (s *Screen) Seq() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil {
		return 0
	}
	return s.cur.seq
}

// Settle waits until the display reacts to an input made after frame `before` and then stays still; onChange runs once at the first new frame.
func (s *Screen) Settle(before uint64, onChange func()) (*frame, error) {
	s.touch()
	f := s.waitNewer(before, 1500*time.Millisecond)
	if f == nil {
		return s.Current()
	}
	if onChange != nil {
		onChange()
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		next := s.waitNewer(f.seq, 180*time.Millisecond)
		if next == nil {
			return f, nil
		}
		f = next
	}
	return f, nil
}

var grayPalette = func() color.Palette {
	p := make(color.Palette, 16)
	for i := range p {
		p[i] = color.Gray{Y: uint8(i * 17)}
	}
	return p
}()

// toGray16 converts a frame to the 16 gray levels of an e-ink panel, painting the top `blank` rows white and keeping `height` rows (0 keeps all).
func toGray16(f *frame, blank, height int) *image.Paletted {
	h := f.h
	if height > 0 && height < h {
		h = height
	}
	img := image.NewPaletted(image.Rect(0, 0, f.w, h), grayPalette)
	for y := 0; y < h; y++ {
		src := f.rgb[y*f.stride:]
		dst := img.Pix[y*img.Stride:]
		if y < blank {
			for x := range dst[:f.w] {
				dst[x] = 15
			}
			continue
		}
		for x := 0; x < f.w; x++ {
			r, g, b := uint32(src[3*x]), uint32(src[3*x+1]), uint32(src[3*x+2])
			lum := (r*77 + g*150 + b*29) >> 8
			dst[x] = uint8((lum*15 + 127) / 255)
		}
	}
	return img
}

// diffBox returns the bounding box of pixels that differ between two same-sized images.
//
// @example diffBox(img, img)
// // Returns: image.Rectangle{} (empty)
func diffBox(a, b *image.Paletted) image.Rectangle {
	if a == nil || a.Rect != b.Rect {
		return b.Rect
	}
	box := image.Rectangle{}
	w := b.Rect.Dx()
	for y := 0; y < b.Rect.Dy(); y++ {
		ra, rb := a.Pix[y*a.Stride:y*a.Stride+w], b.Pix[y*b.Stride:y*b.Stride+w]
		if bytes.Equal(ra, rb) {
			continue
		}
		x0, x1 := 0, w-1
		for x0 < w && ra[x0] == rb[x0] {
			x0++
		}
		for x1 > x0 && ra[x1] == rb[x1] {
			x1--
		}
		box = box.Union(image.Rect(x0, y, x1+1, y+1))
	}
	return box
}

// bandChanged reports whether rows y0..y1 differ between two same-sized images.
func bandChanged(a, b *image.Paletted, y0, y1 int) bool {
	w := b.Rect.Dx()
	for y := y0; y < y1 && y < b.Rect.Dy(); y++ {
		if !bytes.Equal(a.Pix[y*a.Stride:y*a.Stride+w], b.Pix[y*b.Stride:y*b.Stride+w]) {
			return true
		}
	}
	return false
}
