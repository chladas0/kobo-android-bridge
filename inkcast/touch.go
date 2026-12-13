package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/chladas0/kobo-android-bridge/inkcast/internal/adb"
)

// touchPath is where kab-touch lives inside Android.
const touchPath = "/data/local/tmp/kab-touch"

var (
	errNoTouch = errors.New("kab-touch is not running")
	wmSizeRe   = regexp.MustCompile(`(\d+)x(\d+)`)
)

// touch drives kab-touch, a uinput touchscreen inside Android, over one adb stream. An input through it takes about a
// millisecond; `input` starts a Java process each time and takes 50–70 ms.
type touch struct {
	adb *adb.Client
	bin []byte

	mu       sync.Mutex
	s        *adb.Stream
	lines    chan string
	failedAt time.Time
}

// newTouch reads kab-touch from path; it returns nil, and the bridge uses `input`, when the file is not there.
func newTouch(c *adb.Client, path string) *touch {
	bin, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return &touch{adb: c, bin: bin}
}

// install copies kab-touch into Android unless the copy there is already the same.
func (t *touch) install() error {
	sum := sha256.Sum256(t.bin)
	want := hex.EncodeToString(sum[:])
	same := func(path string) bool {
		out, _ := t.adb.Exec("sha256sum " + path)
		return strings.HasPrefix(string(out), want)
	}
	if same(touchPath) {
		return nil
	}
	s, err := t.adb.Open("exec:cat > " + touchPath + ".new")
	if err != nil {
		return err
	}
	_, err = s.Write(t.bin)
	s.Close()
	if err != nil {
		return err
	}
	// cat may still be writing the last piece when the stream closes.
	for i := 0; !same(touchPath + ".new"); i++ {
		if i == 10 {
			return errors.New("the copy in Android does not match")
		}
		time.Sleep(200 * time.Millisecond)
	}
	// A copy, not a rename: cat can still hold the file open, and Linux runs no file open for writing.
	_, err = t.adb.Exec(fmt.Sprintf("rm -f %[1]s && cp %[1]s.new %[1]s && chmod 755 %[1]s && rm %[1]s.new", touchPath))
	return err
}

func (t *touch) start() error {
	// Creating the event node needs root.
	if err := asRoot(t.adb); err != nil {
		return err
	}
	if err := t.install(); err != nil {
		return err
	}
	out, err := t.adb.Exec("wm size")
	if err != nil {
		return err
	}
	m := wmSizeRe.FindStringSubmatch(string(out))
	if m == nil {
		return fmt.Errorf("no screen size in %q", out)
	}
	s, err := t.adb.Open(fmt.Sprintf("exec:%s %s %s", touchPath, m[1], m[2]))
	if err != nil {
		return err
	}
	lines := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(s)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	t.s, t.lines = s, lines
	if line, err := t.answer(5 * time.Second); err != nil || line != "ready" {
		t.stop()
		return fmt.Errorf("kab-touch did not start: %q %v", line, err)
	}
	// Android ignores a device whose node it could not open.
	if out, _ := t.adb.Exec("dumpsys input | grep -c 'Device [0-9]*: kab-touch'"); strings.TrimSpace(string(out)) == "0" {
		t.stop()
		return errors.New("Android did not take the kab-touch device")
	}
	return nil
}

func (t *touch) answer(timeout time.Duration) (string, error) {
	select {
	case line, ok := <-t.lines:
		if !ok {
			return "", errNoTouch
		}
		return line, nil
	case <-time.After(timeout):
		return "", errors.New("kab-touch did not answer")
	}
}

func (t *touch) stop() {
	if t.s != nil {
		t.s.Close()
	}
	t.s, t.lines = nil, nil
}

// do sends one command and waits for kab-touch to carry it out. It starts kab-touch on first use, and again after it
// stops, at most once a minute.
func (t *touch) do(timeout time.Duration, format string, args ...any) error {
	if t == nil {
		return errNoTouch
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.s == nil {
		if time.Since(t.failedAt) < time.Minute {
			return errNoTouch
		}
		if err := t.start(); err != nil {
			t.failedAt = time.Now()
			log.Printf("kab-touch: %v; using input", err)
			return err
		}
		log.Print("kab-touch ready")
	}
	if _, err := t.s.Write([]byte(fmt.Sprintf(format, args...) + "\n")); err != nil {
		t.stop()
		return err
	}
	line, err := t.answer(timeout)
	if err != nil {
		t.stop()
		return err
	}
	if line != "ok" {
		return errors.New(line)
	}
	return nil
}
