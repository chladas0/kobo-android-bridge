// Package adb speaks the adb wire protocol directly to an adbd that does not require auth.
package adb

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	cmdCNXN = 0x4e584e43
	cmdOPEN = 0x4e45504f
	cmdOKAY = 0x59414b4f
	cmdCLSE = 0x45534c43
	cmdWRTE = 0x45545257
	cmdAUTH = 0x48545541

	version = 0x01000001
	maxData = 1 << 20
	// maxWrite stays under the smallest payload any adbd accepts.
	maxWrite = 64 << 10
)

var ErrClosed = errors.New("adb: connection closed")

type message struct {
	cmd, arg0, arg1 uint32
	data            []byte
}

// Client keeps one multiplexed connection to adbd and reconnects when it drops.
type Client struct {
	Addr string

	mu   sync.Mutex
	conn *conn
}

type conn struct {
	nc      net.Conn
	wmu     sync.Mutex
	smu     sync.Mutex
	streams map[uint32]*Stream
	nextID  uint32
	dead    chan struct{}
	err     error
}

// Stream is one adb service stream, for example "exec:screencap".
type Stream struct {
	c      *conn
	local  uint32
	remote uint32
	ready  chan error
	pr     *io.PipeReader
	pw     *io.PipeWriter
	// in carries WRTE payloads in order; adbd keeps at most one unacknowledged.
	in chan []byte
	// acked gets a token for each OKAY to our WRTE; done closes when the stream ends.
	acked   chan struct{}
	done    chan struct{}
	err     error
	endOnce sync.Once
	once    sync.Once
}

func (c *Client) get() (*conn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		select {
		case <-c.conn.dead:
			c.conn = nil
		default:
			return c.conn, nil
		}
	}
	nc, err := net.DialTimeout("tcp", c.Addr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	cn := &conn{nc: nc, streams: map[uint32]*Stream{}, dead: make(chan struct{})}
	if err := cn.write(message{cmd: cmdCNXN, arg0: version, arg1: maxData, data: []byte("host::\x00")}); err != nil {
		nc.Close()
		return nil, err
	}
	nc.SetReadDeadline(time.Now().Add(5 * time.Second))
	m, err := readMessage(nc)
	nc.SetReadDeadline(time.Time{})
	if err != nil {
		nc.Close()
		return nil, err
	}
	if m.cmd == cmdAUTH {
		nc.Close()
		return nil, errors.New("adb: device requires auth (ro.adb.secure=1)")
	}
	if m.cmd != cmdCNXN {
		nc.Close()
		return nil, fmt.Errorf("adb: unexpected handshake reply %08x", m.cmd)
	}
	go cn.readLoop()
	c.conn = cn
	return cn, nil
}

// Open starts a service stream.
func (c *Client) Open(service string) (*Stream, error) {
	cn, err := c.get()
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	cn.smu.Lock()
	cn.nextID++
	s := &Stream{c: cn, local: cn.nextID, ready: make(chan error, 1), pr: pr, pw: pw, in: make(chan []byte, 4), acked: make(chan struct{}, 1), done: make(chan struct{})}
	cn.streams[s.local] = s
	cn.smu.Unlock()
	go s.pump()
	if err := cn.write(message{cmd: cmdOPEN, arg0: s.local, data: append([]byte(service), 0)}); err != nil {
		return nil, err
	}
	select {
	case err := <-s.ready:
		if err != nil {
			return nil, err
		}
	case <-cn.dead:
		return nil, cn.err
	case <-time.After(10 * time.Second):
		s.Close()
		return nil, fmt.Errorf("adb: open %q timed out", service)
	}
	return s, nil
}

// Exec runs a command without a pty and returns its output.
func (c *Client) Exec(cmd string) ([]byte, error) {
	s, err := c.Open("exec:" + cmd)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return io.ReadAll(s)
}

func (s *Stream) Read(p []byte) (int, error) { return s.pr.Read(p) }

// Write sends p to the service's input; adbd takes one WRTE at a time and acknowledges each with OKAY.
func (s *Stream) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		chunk := p[:min(len(p), maxWrite)]
		if err := s.c.write(message{cmd: cmdWRTE, arg0: s.local, arg1: s.remote, data: chunk}); err != nil {
			return n, err
		}
		select {
		case <-s.acked:
		case <-s.done:
			return n, ErrClosed
		case <-time.After(10 * time.Second):
			return n, errors.New("adb: write not acknowledged")
		}
		n += len(chunk)
		p = p[len(chunk):]
	}
	return n, nil
}

func (s *Stream) Close() error {
	s.once.Do(func() {
		s.c.smu.Lock()
		delete(s.c.streams, s.local)
		s.end(nil)
		s.c.smu.Unlock()
		if s.remote != 0 {
			s.c.write(message{cmd: cmdCLSE, arg0: s.local, arg1: s.remote})
		}
		s.pr.Close()
	})
	return nil
}

// end stops the inbound queue; callers hold c.smu.
func (s *Stream) end(err error) {
	s.endOnce.Do(func() {
		s.err = err
		close(s.in)
		close(s.done)
	})
}

func (s *Stream) pump() {
	for data := range s.in {
		if _, err := s.pw.Write(data); err == nil {
			s.c.write(message{cmd: cmdOKAY, arg0: s.local, arg1: s.remote})
		}
	}
	if s.err != nil {
		s.pw.CloseWithError(s.err)
	} else {
		s.pw.Close()
	}
}

func (cn *conn) readLoop() {
	var err error
	defer func() {
		cn.err = fmt.Errorf("%w: %v", ErrClosed, err)
		close(cn.dead)
		cn.nc.Close()
		cn.smu.Lock()
		for _, s := range cn.streams {
			s.end(cn.err)
			select {
			case s.ready <- cn.err:
			default:
			}
		}
		cn.smu.Unlock()
	}()
	for {
		var m message
		if m, err = readMessage(cn.nc); err != nil {
			return
		}
		cn.smu.Lock()
		s := cn.streams[m.arg1]
		if s != nil && m.cmd == cmdWRTE {
			select {
			case s.in <- m.data:
			default:
			}
		}
		cn.smu.Unlock()
		if s == nil {
			if m.cmd == cmdWRTE {
				cn.write(message{cmd: cmdCLSE, arg0: m.arg1, arg1: m.arg0})
			}
			continue
		}
		switch m.cmd {
		case cmdOKAY:
			if s.remote == 0 {
				s.remote = m.arg0
				s.ready <- nil
			} else {
				select {
				case s.acked <- struct{}{}:
				default:
				}
			}
		case cmdCLSE:
			if s.remote == 0 {
				s.ready <- errors.New("adb: service refused")
			}
			cn.smu.Lock()
			delete(cn.streams, s.local)
			s.end(nil)
			cn.smu.Unlock()
		}
	}
}

func (cn *conn) write(m message) error {
	var sum uint32
	for _, b := range m.data {
		sum += uint32(b)
	}
	var h [24]byte
	binary.LittleEndian.PutUint32(h[0:], m.cmd)
	binary.LittleEndian.PutUint32(h[4:], m.arg0)
	binary.LittleEndian.PutUint32(h[8:], m.arg1)
	binary.LittleEndian.PutUint32(h[12:], uint32(len(m.data)))
	binary.LittleEndian.PutUint32(h[16:], sum)
	binary.LittleEndian.PutUint32(h[20:], m.cmd^0xffffffff)
	cn.wmu.Lock()
	defer cn.wmu.Unlock()
	_, err := (&net.Buffers{h[:], m.data}).WriteTo(cn.nc)
	return err
}

func readMessage(r io.Reader) (message, error) {
	var h [24]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return message{}, err
	}
	m := message{
		cmd:  binary.LittleEndian.Uint32(h[0:]),
		arg0: binary.LittleEndian.Uint32(h[4:]),
		arg1: binary.LittleEndian.Uint32(h[8:]),
	}
	if binary.LittleEndian.Uint32(h[20:]) != m.cmd^0xffffffff {
		return message{}, errors.New("adb: bad magic")
	}
	if n := binary.LittleEndian.Uint32(h[12:]); n > 0 {
		if n > maxData {
			return message{}, errors.New("adb: payload too large")
		}
		m.data = make([]byte, n)
		if _, err := io.ReadFull(r, m.data); err != nil {
			return message{}, err
		}
	}
	return m, nil
}

// Quote wraps s for /system/bin/sh.
//
// @example Quote("it's")
// // Returns: 'it'\”s'
func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
