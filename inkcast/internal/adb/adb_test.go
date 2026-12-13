package adb

import (
	"io"
	"net"
	"strings"
	"testing"
)

// fakeADBD accepts one connection and answers every OPEN with `reply`, sent in `chunks` WRTE messages, each only
// after the previous one is acknowledged, and closes the stream right after the last one.
func fakeADBD(t *testing.T, reply string, chunks int, refuse bool) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		w := &conn{nc: c}
		if m, err := readMessage(c); err != nil || m.cmd != cmdCNXN {
			return
		}
		w.write(message{cmd: cmdCNXN, arg0: version, arg1: maxData, data: []byte("device::\x00")})
		var remote uint32 = 100
		for {
			m, err := readMessage(c)
			if err != nil {
				return
			}
			if m.cmd != cmdOPEN {
				continue
			}
			remote++
			local := m.arg0
			if refuse {
				w.write(message{cmd: cmdCLSE, arg0: 0, arg1: local})
				continue
			}
			w.write(message{cmd: cmdOKAY, arg0: remote, arg1: local})
			size := (len(reply) + chunks - 1) / chunks
			for i := 0; i < len(reply); i += size {
				end := min(i+size, len(reply))
				w.write(message{cmd: cmdWRTE, arg0: remote, arg1: local, data: []byte(reply[i:end])})
				if end < len(reply) {
					if ack, err := readMessage(c); err != nil || ack.cmd != cmdOKAY {
						return
					}
				}
			}
			// CLSE right behind the last WRTE, before its OKAY: the case that once dropped output.
			w.write(message{cmd: cmdCLSE, arg0: remote, arg1: local})
		}
	}()
	return ln.Addr().String()
}

func TestExecKeepsOutputWhenCloseFollowsData(t *testing.T) {
	c := &Client{Addr: fakeADBD(t, "0\n", 1, false)}
	for i := range 50 {
		out, err := c.Exec("id -u")
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != "0\n" {
			t.Fatalf("run %d: got %q, want %q", i, out, "0\n")
		}
	}
}

func TestExecReassemblesChunks(t *testing.T) {
	want := strings.Repeat("frame data ", 5000)
	c := &Client{Addr: fakeADBD(t, want, 7, false)}
	out, err := c.Exec("screencap")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != want {
		t.Fatalf("got %d bytes, want %d", len(out), len(want))
	}
}

func TestOpenRefused(t *testing.T) {
	c := &Client{Addr: fakeADBD(t, "", 1, true)}
	if _, err := c.Exec("nope"); err == nil {
		t.Fatal("got no error for a refused service")
	}
}

// fakeEcho accepts one connection, opens every stream, acknowledges each WRTE and sends its data back.
func fakeEcho(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		w := &conn{nc: c}
		if m, err := readMessage(c); err != nil || m.cmd != cmdCNXN {
			return
		}
		w.write(message{cmd: cmdCNXN, arg0: version, arg1: maxData, data: []byte("device::\x00")})
		for {
			m, err := readMessage(c)
			if err != nil {
				return
			}
			switch m.cmd {
			case cmdOPEN:
				w.write(message{cmd: cmdOKAY, arg0: 7, arg1: m.arg0})
			case cmdWRTE:
				w.write(message{cmd: cmdOKAY, arg0: 7, arg1: m.arg0})
				w.write(message{cmd: cmdWRTE, arg0: 7, arg1: m.arg0, data: m.data})
			}
		}
	}()
	return ln.Addr().String()
}

func TestStreamWrite(t *testing.T) {
	c := &Client{Addr: fakeEcho(t)}
	s, err := c.Open("exec:cat")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	want := strings.Repeat("x", 3*maxWrite+5)
	go func() {
		if _, err := s.Write([]byte(want)); err != nil {
			t.Error(err)
		}
	}()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(s, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("got %d bytes back, want %d", len(got), len(want))
	}
}

func TestQuote(t *testing.T) {
	if got := Quote("it's a test"); got != `'it'\''s a test'` {
		t.Errorf("got %s", got)
	}
}
