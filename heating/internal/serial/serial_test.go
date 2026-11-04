package serial

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// openPTY returns the master side of a new pseudo-terminal and the path of its slave.
func openPTY(t *testing.T) (*os.File, string) {
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no /dev/ptmx:", err)
	}
	t.Cleanup(func() { m.Close() })
	var unlock int32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, m.Fd(), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); e != 0 {
		t.Fatal(e)
	}
	var n uint32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, m.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n))); e != 0 {
		t.Fatal(e)
	}
	return m, fmt.Sprintf("/dev/pts/%d", n)
}

func TestRawReadWriteAndDeadline(t *testing.T) {
	m, path := openPTY(t)
	p, err := Open(path, 115200)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	// Raw mode: bytes arrive without waiting for a newline and are not translated.
	in := []byte{0xFE, 0x0D, 0x00, 0x03}
	if _, err := m.Write(in); err != nil {
		t.Fatal(err)
	}
	p.SetReadDeadline(time.Now().Add(time.Second))
	got := make([]byte, len(in))
	if _, err := io.ReadFull(p, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != string(in) {
		t.Fatalf("read %x, want %x", got, in)
	}

	p.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	if _, err := p.Read(got); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("read with nothing pending: %v, want deadline exceeded", err)
	}

	if err := p.SetBaud(9600); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Write([]byte{0xF0}); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 1)
	if _, err := io.ReadFull(m, b); err != nil || b[0] != 0xF0 {
		t.Fatalf("master read %x, %v", b, err)
	}
}
