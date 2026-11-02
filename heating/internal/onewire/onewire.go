// Package onewire is a 1-Wire bus master for a USB-serial adapter wired as in
// Maxim application note 214 (TX through a diode onto the data line, RX on the
// data line, one pull-up to +V). This is the passive "DS9097" adapter that
// digitemp_DS9097 drives. A reset is 0xF0 sent at 9600 baud; every bit slot is
// one byte at 115200 baud, 0xFF to write a 1 or read, 0x00 to write a 0. The
// UART echo of each byte tells what the bus carried.
package onewire

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// Port is the serial device the bus hangs off.
type Port interface {
	io.ReadWriter
	SetBaud(baud int) error
	SetReadDeadline(t time.Time) error
	Flush() error
}

var (
	ErrNoPresence = errors.New("onewire: no device answered the reset")
	ErrShorted    = errors.New("onewire: data line held low (short circuit or missing pull-up)")
	ErrCRC        = errors.New("onewire: CRC mismatch")
	ErrNoData     = errors.New("onewire: device did not answer")
	// ErrSearchLost: partway through a search no device answered a bit, so a
	// bit was misread or a device dropped off. The next search usually works.
	ErrSearchLost = errors.New("onewire: search lost track of the devices")
)

// BusFault reports whether err describes the state of the bus or a device,
// as opposed to the adapter itself failing.
func BusFault(err error) bool {
	return errors.Is(err, ErrNoPresence) || errors.Is(err, ErrShorted) ||
		errors.Is(err, ErrCRC) || errors.Is(err, ErrNoData) || errors.Is(err, ErrSearchLost)
}

// ROM is a device's 64-bit registration number, family code first.
type ROM [8]byte

func (r ROM) String() string { return strings.ToUpper(hex.EncodeToString(r[:])) }

func ParseROM(s string) (ROM, error) {
	var r ROM
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 8 {
		return r, fmt.Errorf("onewire: bad ROM %q", s)
	}
	copy(r[:], b)
	if crc8(r[:7]) != r[7] {
		return r, fmt.Errorf("onewire: bad ROM %q: %w", s, ErrCRC)
	}
	return r, nil
}

// Master drives one bus. It is not safe for concurrent use.
type Master struct {
	port  Port
	slots []byte
	// ConvertWait is how long a temperature conversion takes: 750 ms at the
	// DS18B20's default 12-bit resolution.
	ConvertWait time.Duration
}

func New(p Port) *Master { return &Master{port: p, ConvertWait: 800 * time.Millisecond} }

// exchange writes b, then reads the adapter's echo back into b.
func (m *Master) exchange(b []byte) ([]byte, error) {
	if _, err := m.port.Write(b); err != nil {
		return nil, err
	}
	// USB-serial chips hand the echo over in chunks after a latency timer of
	// up to 16 ms, so allow for that on top of the time on the wire.
	m.port.SetReadDeadline(time.Now().Add(250*time.Millisecond + time.Duration(len(b))*100*time.Microsecond))
	if _, err := io.ReadFull(m.port, b); err != nil {
		return nil, fmt.Errorf("onewire: adapter echo: %w", err)
	}
	return b, nil
}

func (m *Master) reset() error {
	if err := m.port.SetBaud(9600); err != nil {
		return err
	}
	if err := m.port.Flush(); err != nil {
		return err
	}
	echo, err := m.exchange([]byte{0xF0})
	if err2 := m.port.SetBaud(115200); err == nil {
		err = err2
	}
	if err != nil {
		return err
	}
	switch echo[0] {
	case 0xF0:
		return ErrNoPresence
	case 0x00:
		return ErrShorted
	}
	return nil
}

// touch runs one time slot per element of bits (0 = write 0, 1 = write 1 or
// read) and replaces each element with the bit the bus carried.
func (m *Master) touch(bits []byte) error {
	for i, b := range bits {
		if b != 0 {
			bits[i] = 0xFF
		}
	}
	echo, err := m.exchange(bits)
	if err != nil {
		return err
	}
	for i, e := range echo {
		// The UART samples bit 0 about 13 µs into the slot, inside the
		// window where a device's 0 is guaranteed valid.
		bits[i] = e & 1
	}
	return nil
}

// slotsFor lays out the slots that write cmd and then read n bytes.
func (m *Master) slotsFor(cmd []byte, n int) []byte {
	s := m.slots[:0]
	for _, b := range cmd {
		for i := 0; i < 8; i++ {
			s = append(s, b>>i&1)
		}
	}
	for i := 0; i < n*8; i++ {
		s = append(s, 1)
	}
	m.slots = s
	return s
}

func pack(bits []byte) []byte {
	out := make([]byte, len(bits)/8)
	for i, b := range bits {
		out[i/8] |= b << (i % 8)
	}
	return out
}

// transact resets the bus, writes cmd and reads n bytes back, all in one
// round trip to the adapter.
func (m *Master) transact(cmd []byte, n int) ([]byte, error) {
	if err := m.reset(); err != nil {
		return nil, err
	}
	s := m.slotsFor(cmd, n)
	if err := m.touch(s); err != nil {
		return nil, err
	}
	return pack(s[len(cmd)*8:]), nil
}

// Search returns the ROM of every device on the bus (Maxim application note
// 187). An empty bus returns no ROMs and no error.
func (m *Master) Search() ([]ROM, error) {
	var roms []ROM
	var prev ROM
	last := -1 // bit where the previous pass took the 0 branch last
	for pass := 1; ; pass++ {
		if err := m.reset(); err != nil {
			if errors.Is(err, ErrNoPresence) && len(roms) == 0 {
				return nil, nil
			}
			return roms, err
		}
		if err := m.touch(m.slotsFor([]byte{0xF0}, 0)); err != nil {
			return roms, err
		}
		var rom ROM
		zero := -1
		dir := -1 // direction chosen for the previous bit, written with the next reads
		for i := 0; i < 64; i++ {
			s := m.slots[:0]
			if dir >= 0 {
				s = append(s, byte(dir))
			}
			s = append(s, 1, 1)
			if err := m.touch(s); err != nil {
				return roms, err
			}
			id, cmp := s[len(s)-2], s[len(s)-1]
			switch {
			case id == 1 && cmp == 1:
				return roms, ErrSearchLost
			case id != cmp:
				dir = int(id)
			default: // devices disagree on this bit
				switch {
				case i < last:
					dir = int(prev[i/8] >> (i % 8) & 1)
				case i == last:
					dir = 1
				default:
					dir = 0
				}
				if dir == 0 {
					zero = i
				}
			}
			rom[i/8] |= byte(dir) << (i % 8)
		}
		if err := m.touch(append(m.slots[:0], byte(dir))); err != nil {
			return roms, err
		}
		if crc8(rom[:7]) != rom[7] {
			return roms, fmt.Errorf("onewire: search read %s: %w", rom, ErrCRC)
		}
		// A misread bit on a noisy bus can steer a pass down a path already
		// taken: never report a device twice.
		if !slices.Contains(roms, rom) {
			roms = append(roms, rom)
		}
		prev, last = rom, zero
		if last < 0 || len(roms) >= 64 || pass >= 128 {
			return roms, nil
		}
	}
}

// ConvertAll starts a temperature conversion on every device at once and
// waits for it to finish.
func (m *Master) ConvertAll() error {
	if _, err := m.transact([]byte{0xCC, 0x44}, 0); err != nil {
		return err
	}
	time.Sleep(m.ConvertWait)
	return nil
}

// Convert starts a conversion on one device and waits for it. Parasite-powered
// devices need this: the adapter cannot supply the current for all at once.
func (m *Master) Convert(rom ROM) error {
	if _, err := m.transact(append(append([]byte{0x55}, rom[:]...), 0x44), 0); err != nil {
		return err
	}
	time.Sleep(m.ConvertWait)
	return nil
}

// Parasitic reports whether any device on the bus runs on parasite power.
func (m *Master) Parasitic() (bool, error) {
	b, err := m.transact([]byte{0xCC, 0xB4}, 1)
	if err != nil {
		return false, err
	}
	return b[0]&1 == 0, nil
}

// ReadTemp reads the result of the last conversion from one device, in °C.
func (m *Master) ReadTemp(rom ROM) (float64, error) {
	sp, err := m.transact(append(append([]byte{0x55}, rom[:]...), 0xBE), 9)
	if err != nil {
		return 0, err
	}
	return decode(rom[0], sp)
}

func decode(family byte, sp []byte) (float64, error) {
	if same(sp, 0x00) || same(sp, 0xFF) {
		return 0, ErrNoData
	}
	if crc8(sp[:8]) != sp[8] {
		return 0, ErrCRC
	}
	raw := int16(uint16(sp[0]) | uint16(sp[1])<<8)
	switch family {
	case 0x10: // DS18S20: half degrees, refined with COUNT_REMAIN and COUNT_PER_C
		if sp[7] == 0 {
			return 0, ErrCRC
		}
		return float64(raw>>1) - 0.25 + float64(int(sp[7])-int(sp[6]))/float64(sp[7]), nil
	case 0x22, 0x28, 0x3B: // DS1822, DS18B20, DS1825
		// Below 12-bit resolution the lowest bits are undefined.
		res := sp[4] >> 5 & 3
		raw &^= int16(1)<<(3-res) - 1
	}
	return float64(raw) / 16, nil
}

func same(b []byte, v byte) bool {
	for _, x := range b {
		if x != v {
			return false
		}
	}
	return true
}

// crc8 is the Dallas/Maxim CRC (x^8 + x^5 + x^4 + 1, reflected).
func crc8(b []byte) byte {
	var crc byte
	for _, v := range b {
		for i := 0; i < 8; i++ {
			mix := (crc ^ v) & 1
			crc >>= 1
			if mix != 0 {
				crc ^= 0x8C
			}
			v >>= 1
		}
	}
	return crc
}
