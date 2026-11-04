// Package serial opens a Linux tty in raw 8N1 mode using only the standard library.
package serial

import (
	"errors"
	"os"
	"syscall"
	"time"
	"unsafe"
)

// Not exported by package syscall on every architecture. These values are the
// same on x86, arm and mips.
const (
	cbaud     = 0x100f
	crtscts   = 0x80000000
	tcioflush = 2
)

// Port is an open serial device. Reads honour SetReadDeadline.
type Port struct {
	f  *os.File
	rc syscall.RawConn
}

// Open opens path at the given baud rate (9600 or 115200).
func Open(path string, baud int) (*Port, error) {
	// O_NONBLOCK keeps open() from waiting for carrier detect and lets the
	// runtime poller implement read deadlines.
	f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	rc, err := f.SyscallConn()
	if err != nil {
		f.Close()
		return nil, err
	}
	p := &Port{f: f, rc: rc}
	if err := p.SetBaud(baud); err != nil {
		f.Close()
		return nil, err
	}
	return p, nil
}

func (p *Port) Read(b []byte) (int, error)        { return p.f.Read(b) }
func (p *Port) Write(b []byte) (int, error)       { return p.f.Write(b) }
func (p *Port) SetReadDeadline(t time.Time) error { return p.f.SetReadDeadline(t) }
func (p *Port) Close() error                      { return p.f.Close() }
func (p *Port) Name() string                      { return p.f.Name() }

func (p *Port) ioctl(fn func(fd uintptr) syscall.Errno) error {
	var errno syscall.Errno
	if err := p.rc.Control(func(fd uintptr) { errno = fn(fd) }); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}

// SetBaud switches the line speed and (re)applies raw mode.
func (p *Port) SetBaud(baud int) error {
	var speed uint32
	switch baud {
	case 9600:
		speed = syscall.B9600
	case 115200:
		speed = syscall.B115200
	default:
		return errors.New("serial: unsupported baud rate")
	}
	t := new(syscall.Termios)
	if err := p.ioctl(func(fd uintptr) syscall.Errno {
		_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(syscall.TCGETS), uintptr(unsafe.Pointer(t)))
		return e
	}); err != nil {
		return err
	}
	// Raw mode as cfmakeraw(3) sets it, 8N1, no flow control. The speed lives in
	// the CBAUD bits of c_cflag; that works with TCSETS on every architecture.
	t.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP |
		syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON | syscall.IXOFF | syscall.IXANY
	t.Oflag &^= syscall.OPOST
	t.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	t.Cflag &^= syscall.CSIZE | syscall.PARENB | syscall.CSTOPB | crtscts | cbaud
	t.Cflag |= syscall.CS8 | syscall.CREAD | syscall.CLOCAL | speed
	t.Cc[syscall.VMIN] = 1
	t.Cc[syscall.VTIME] = 0
	return p.ioctl(func(fd uintptr) syscall.Errno {
		_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(syscall.TCSETS), uintptr(unsafe.Pointer(t)))
		return e
	})
}

// Flush discards anything received but not read and anything written but not sent.
func (p *Port) Flush() error {
	return p.ioctl(func(fd uintptr) syscall.Errno {
		_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, tcflsh, tcioflush)
		return e
	})
}

// SetModemLines drives the DTR and RTS outputs (true = asserted).
func (p *Port) SetModemLines(dtr, rts bool) error {
	set, clear := new(int32), new(int32)
	for _, l := range []struct {
		on  bool
		bit int32
	}{{dtr, syscall.TIOCM_DTR}, {rts, syscall.TIOCM_RTS}} {
		if l.on {
			*set |= l.bit
		} else {
			*clear |= l.bit
		}
	}
	return p.ioctl(func(fd uintptr) syscall.Errno {
		if *set != 0 {
			if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(syscall.TIOCMBIS), uintptr(unsafe.Pointer(set))); e != 0 {
				return e
			}
		}
		if *clear != 0 {
			_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(syscall.TIOCMBIC), uintptr(unsafe.Pointer(clear)))
			return e
		}
		return 0
	})
}
