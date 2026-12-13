package adb

import (
	"os"
	"testing"
	"time"
)

// TestLive runs against a real device when ADB_LIVE=host:port is set.
func TestLive(t *testing.T) {
	addr := os.Getenv("ADB_LIVE")
	if addr == "" {
		t.Skip()
	}
	c := &Client{Addr: addr}
	for _, cmd := range []string{"getprop sys.boot_completed", "id -u", "echo hi; echo there", "dumpsys window displays | grep mCurrentFocus"} {
		s := time.Now()
		out, err := c.Exec(cmd)
		t.Logf("%q -> %q err=%v (%v)", cmd, out, err, time.Since(s))
	}
}
