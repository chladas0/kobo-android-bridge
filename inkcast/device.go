package main

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/chladas0/kobo-android-bridge/inkcast/internal/adb"
)

// Device wraps the Android commands the bridge needs.
type Device struct {
	adb   *adb.Client
	app   string
	touch *touch
}

func (d *Device) sh(format string, args ...any) (string, error) {
	out, err := d.adb.Exec(fmt.Sprintf(format, args...))
	return string(out), err
}

func (d *Device) Tap(x, y int) error {
	if d.touch.do(time.Second, "tap %d %d", x, y) == nil {
		return nil
	}
	_, err := d.sh("input tap %d %d", x, y)
	return err
}

func (d *Device) Hold(x, y int) error {
	if d.touch.do(2*time.Second, "hold %d %d 800", x, y) == nil {
		return nil
	}
	_, err := d.sh("input swipe %d %d %d %d 800", x, y, x, y)
	return err
}

func (d *Device) Swipe(x1, y1, x2, y2, ms int) error {
	if d.touch.do(time.Second+time.Duration(ms)*time.Millisecond, "swipe %d %d %d %d %d", x1, y1, x2, y2, ms) == nil {
		return nil
	}
	_, err := d.sh("input swipe %d %d %d %d %d", x1, y1, x2, y2, ms)
	return err
}

// keys maps key names to Android key codes for `input` and to Linux key codes for kab-touch.
var keys = map[string]struct {
	android string
	linux   int
}{
	"back":  {"KEYCODE_BACK", 158},
	"home":  {"KEYCODE_HOME", 172},
	"enter": {"KEYCODE_ENTER", 28},
	"del":   {"KEYCODE_DEL", 14},
	"tab":   {"KEYCODE_TAB", 15},
}

func (d *Device) Key(name string) error {
	k, ok := keys[name]
	if !ok {
		return fmt.Errorf("unknown key %q", name)
	}
	if d.touch.do(time.Second, "key %d", k.linux) == nil {
		return nil
	}
	_, err := d.sh("input keyevent %s", k.android)
	return err
}

// Text types s; `input text` reads %s as a space.
func (d *Device) Text(s string) error {
	_, err := d.sh("input text %s", adb.Quote(strings.ReplaceAll(s, " ", "%s")))
	return err
}

var (
	focusRe     = regexp.MustCompile(`mCurrentFocus=Window\{\S+ \S+ ([^/}\s]+)`)
	statusBarRe = regexp.MustCompile(`ITYPE_STATUS_BAR frame=\[0,0\]\[\d+,(\d+)\] visible=(true|false)`)
)

// WindowState is what the bridge needs to know about Android's windows after an input.
type WindowState struct {
	// Focus is the package of the focused window, or "" when nothing has focus.
	Focus string
	// StatusBar is the height of the status bar while it is shown, 0 while an app hides it.
	StatusBar int
}

func (d *Device) State() (WindowState, error) {
	out, err := d.sh("dumpsys window displays | grep -E 'mCurrentFocus|ITYPE_STATUS_BAR frame'")
	if err != nil {
		return WindowState{}, err
	}
	return parseWindowState(out), nil
}

// parseWindowState reads the focused package and the shown status bar from `dumpsys window displays`.
//
// @example parseWindowState("mCurrentFocus=Window{be275e u0 cz.albatros.palmknihy/.MainActivity}\nInsetsSource type=ITYPE_STATUS_BAR frame=[0,0][1264,51] visible=false")
// // Returns: WindowState{Focus: "cz.albatros.palmknihy", StatusBar: 0}
func parseWindowState(out string) WindowState {
	var st WindowState
	if m := focusRe.FindStringSubmatch(out); m != nil {
		st.Focus = m[1]
	}
	if m := statusBarRe.FindStringSubmatch(out); m != nil && m[2] == "true" {
		st.StatusBar, _ = strconv.Atoi(m[1])
	}
	return st
}

func (d *Device) LaunchApp() error {
	_, err := d.sh("am start -n $(cmd package resolve-activity --brief %s | tail -n 1)", d.app)
	return err
}

func (d *Device) GoHome() error {
	_, err := d.sh("am start -W -a android.intent.action.MAIN -c android.intent.category.HOME")
	return err
}

func (d *Device) OpenStorePage() error {
	_, err := d.sh("am start -a android.intent.action.VIEW -d market://details?id=%s", d.app)
	return err
}

func (d *Device) AppInstalled() bool {
	out, _ := d.sh("pm path %s", d.app)
	return strings.HasPrefix(out, "package:")
}

func (d *Device) Ready() bool {
	out, err := d.sh("getprop sys.boot_completed")
	return err == nil && strings.TrimSpace(out) == "1"
}

// Provision applies the settings that make Android behave on e-ink; every call is idempotent.
func (d *Device) Provision() error {
	_, err := d.sh("%s", strings.Join([]string{
		"settings put global window_animation_scale 0",
		"settings put global transition_animation_scale 0",
		"settings put global animator_duration_scale 0",
		"settings put secure immersive_mode_confirmations confirmed",
		"settings put system screen_off_timeout 2147483647",
		"svc power stayon true",
	}, " && "))
	return err
}

// asRoot restarts adbd as root unless it runs as root already; adbd starts as shell after every Android boot.
func asRoot(c *adb.Client) error {
	sent := false
	for i := 0; i < 20; i++ {
		out, err := c.Exec("id -u")
		if err == nil && strings.TrimSpace(string(out)) == "0" {
			return nil
		}
		if err == nil && !sent {
			if s, err := c.Open("root:"); err == nil {
				io.ReadAll(s)
				s.Close()
				sent = true
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("adbd did not restart as root")
}

// GSFID returns the Google Services Framework id needed to register the device at google.com/android/uncertified.
func (d *Device) GSFID() (string, error) {
	asRoot(d.adb)
	out, err := d.sh("%s", `sqlite3 /data/data/com.google.android.gsf/databases/gservices.db "select value from main where name='android_id'"`)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}
