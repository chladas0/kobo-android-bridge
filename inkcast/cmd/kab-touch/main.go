// Command kab-touch is a virtual touchscreen and key device for Android, run inside the container by the bridge. It
// prints "ready" once Android can use it, then reads one command per line on stdin: "tap X Y", "hold X Y MS",
// "swipe X1 Y1 X2 Y2 MS", "key CODE" (Linux key code), and prints "ok" or "error: ..." after each.
package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	evSyn, evKey, evAbs = 0, 1, 3
	btnTouch            = 0x14a
	keyBack, keyHome    = 158, 172
	keyEnter            = 28
	keyBackspace        = 14
	keyTab              = 15
	absX, absY          = 0x00, 0x01
	absMTSlot           = 0x2f
	absMTX, absMTY      = 0x35, 0x36
	absMTTracking       = 0x39
	propDirect          = 1
	inputGID            = 1004 // Android's "input" group, which system_server reads devices as

	uiDevCreate  = 0x5501
	uiSetEvBit   = 0x40045564
	uiSetKeyBit  = 0x40045565
	uiSetAbsBit  = 0x40045567
	uiSetPropBit = 0x4004556e
	uiGetSysname = 0x8040552c // _IOC(_IOC_READ, 'U', 44, 64)
)

type device struct {
	f    *os.File
	buf  []byte
	id   int32
	node string
}

// makeNode creates /dev/input/eventN for the new device: the container's /dev does not get new device nodes.
func makeNode(f *os.File) (string, error) {
	name := make([]byte, 64)
	if err := ioctl(f, uiGetSysname, uintptr(unsafe.Pointer(&name[0]))); err != nil {
		return "", err
	}
	sys := "/sys/devices/virtual/input/" + strings.TrimRight(string(name), "\x00")
	for i := 0; i < 100; i++ {
		events, _ := filepath.Glob(sys + "/event*/dev")
		if len(events) == 1 {
			b, err := os.ReadFile(events[0])
			if err != nil {
				return "", err
			}
			var major, minor uint32
			fmt.Sscanf(string(b), "%d:%d", &major, &minor)
			node := "/dev/input/" + filepath.Base(filepath.Dir(events[0]))
			os.MkdirAll("/dev/input", 0755)
			os.Remove(node)
			return node, mknodInput(node, int(major<<8|minor))
		}
		time.Sleep(10 * time.Millisecond)
	}
	return "", fmt.Errorf("no event node under %s", sys)
}

// mknodInput creates the node already readable by Android's input group: Android opens a new node the moment it
// appears and does not try again, so a chown or chmod afterwards comes too late.
func mknodInput(node string, dev int) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	// The file system group applies to this thread only, which LockOSThread keeps for this call.
	syscall.RawSyscall(syscall.SYS_SETFSGID, inputGID, 0, 0)
	defer syscall.RawSyscall(syscall.SYS_SETFSGID, 0, 0, 0)
	return syscall.Mknod(node, syscall.S_IFCHR|0660, dev)
}

func ioctl(f *os.File, req, arg uintptr) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, arg); e != 0 {
		return e
	}
	return nil
}

func open(w, h int) (*device, error) {
	f, err := os.OpenFile("/dev/uinput", os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	set := func(req uintptr, vals ...uintptr) {
		for _, v := range vals {
			if err == nil {
				err = ioctl(f, req, v)
			}
		}
	}
	set(uiSetEvBit, evSyn, evKey, evAbs)
	// Only the keys the bridge sends: with letter keys Android takes the device for a hardware keyboard and hides the
	// on-screen one.
	set(uiSetKeyBit, btnTouch, keyBack, keyHome, keyEnter, keyBackspace, keyTab)
	set(uiSetAbsBit, absX, absY, absMTSlot, absMTX, absMTY, absMTTracking)
	set(uiSetPropBit, propDirect)
	if err != nil {
		return nil, err
	}
	// struct uinput_user_dev: name[80], input_id (4×u16), ff_effects_max u32, then absmax/absmin/absfuzz/absflat [64]s32.
	dev := make([]byte, 80+8+4+4*64*4)
	copy(dev, "kab-touch")
	binary.LittleEndian.PutUint16(dev[80:], 0x06) // BUS_VIRTUAL
	binary.LittleEndian.PutUint16(dev[82:], 0x1)
	binary.LittleEndian.PutUint16(dev[84:], 0x1)
	absmax, absmin := 92, 92+64*4
	for code, max := range map[int]int{absX: w - 1, absY: h - 1, absMTX: w - 1, absMTY: h - 1, absMTSlot: 9, absMTTracking: 65535} {
		binary.LittleEndian.PutUint32(dev[absmax+4*code:], uint32(max))
		binary.LittleEndian.PutUint32(dev[absmin+4*code:], 0)
	}
	if _, err := f.Write(dev); err != nil {
		return nil, err
	}
	if err := ioctl(f, uiDevCreate, 0); err != nil {
		return nil, err
	}
	node, err := makeNode(f)
	if err != nil {
		return nil, err
	}
	return &device{f: f, node: node}, nil
}

// emit queues one input_event (timeval, type, code, value); flush writes the queue in one syscall.
func (d *device) emit(typ, code uint16, val int32) {
	var e [24]byte
	binary.LittleEndian.PutUint16(e[16:], typ)
	binary.LittleEndian.PutUint16(e[18:], code)
	binary.LittleEndian.PutUint32(e[20:], uint32(val))
	d.buf = append(d.buf, e[:]...)
}

func (d *device) flush() error {
	d.emit(evSyn, 0, 0)
	_, err := d.f.Write(d.buf)
	d.buf = d.buf[:0]
	return err
}

func (d *device) down(x, y int) error {
	d.id++
	d.emit(evAbs, absMTSlot, 0)
	d.emit(evAbs, absMTTracking, d.id)
	d.move(x, y)
	d.emit(evKey, btnTouch, 1)
	return d.flush()
}

func (d *device) move(x, y int) {
	d.emit(evAbs, absMTX, int32(x))
	d.emit(evAbs, absMTY, int32(y))
	d.emit(evAbs, absX, int32(x))
	d.emit(evAbs, absY, int32(y))
}

func (d *device) up() error {
	d.emit(evAbs, absMTTracking, -1)
	d.emit(evKey, btnTouch, 0)
	return d.flush()
}

func (d *device) swipe(x1, y1, x2, y2 int, dur time.Duration) error {
	if err := d.down(x1, y1); err != nil {
		return err
	}
	const step = 8 * time.Millisecond
	n := int(dur / step)
	for i := 1; i <= n; i++ {
		time.Sleep(step)
		d.move(x1+(x2-x1)*i/n, y1+(y2-y1)*i/n)
		if err := d.flush(); err != nil {
			return err
		}
	}
	return d.up()
}

func (d *device) key(code int) error {
	d.emit(evKey, uint16(code), 1)
	if err := d.flush(); err != nil {
		return err
	}
	d.emit(evKey, uint16(code), 0)
	return d.flush()
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: kab-touch WIDTH HEIGHT")
		os.Exit(2)
	}
	w, _ := strconv.Atoi(os.Args[1])
	h, _ := strconv.Atoi(os.Args[2])
	d, err := open(w, h)
	if err != nil {
		fmt.Println("error: uinput:", err)
		os.Exit(1)
	}
	// Android's input reader picks the new node up a moment after it appears.
	time.Sleep(500 * time.Millisecond)
	fmt.Println("ready")
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		f := strings.Fields(in.Text())
		n := make([]int, len(f))
		for i := 1; i < len(f); i++ {
			n[i], _ = strconv.Atoi(f[i])
		}
		switch {
		case len(f) == 3 && f[0] == "tap":
			err = d.down(n[1], n[2])
			if err == nil {
				err = d.up()
			}
		case len(f) == 4 && f[0] == "hold":
			err = d.down(n[1], n[2])
			time.Sleep(time.Duration(n[3]) * time.Millisecond)
			if err == nil {
				err = d.up()
			}
		case len(f) == 6 && f[0] == "swipe":
			err = d.swipe(n[1], n[2], n[3], n[4], time.Duration(n[5])*time.Millisecond)
		case len(f) == 2 && f[0] == "key":
			err = d.key(n[1])
		default:
			err = fmt.Errorf("bad command %q", in.Text())
		}
		if err != nil {
			fmt.Println("error:", err)
		} else {
			fmt.Println("ok")
		}
	}
	os.Remove(d.node)
}
