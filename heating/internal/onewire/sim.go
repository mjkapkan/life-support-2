package onewire

import (
	"math"
	"os"
	"sync"
	"time"
)

// SimPort emulates the adapter with DS18B20 sensors on the bus, slot by slot,
// including the wired-AND during a ROM search. It backs the tests and -sim.
type SimPort struct {
	mu      sync.Mutex
	baud    int
	echo    []byte
	devices []*simDevice
}

type simDevice struct {
	rom    ROM
	temp   float64
	absent bool
	sp     [9]byte
	state  int
	n      int
	cmd    byte
	match  bool
	tx     []byte
}

const (
	stIdle = iota
	stROMCmd
	stSearch
	stMatch
	stFunc
	stSend
)

func NewSimPort() *SimPort { return &SimPort{baud: 115200} }

// SimROM builds a valid DS18B20 ROM from a serial number.
func SimROM(serial uint64) ROM {
	r := ROM{0x28}
	for i := 1; i < 7; i++ {
		r[i] = byte(serial >> (8 * (i - 1)))
	}
	r[7] = crc8(r[:7])
	return r
}

// AddDevice attaches a sensor. Until its first conversion it reports the 85 °C
// power-on value, as real parts do.
func (p *SimPort) AddDevice(rom ROM, temp float64) {
	d := &simDevice{rom: rom, temp: temp}
	d.load(85)
	p.mu.Lock()
	p.devices = append(p.devices, d)
	p.mu.Unlock()
}

func (p *SimPort) SetTemp(rom ROM, t float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if d := p.find(rom); d != nil {
		d.temp = t
	}
}

// SetPresent connects or disconnects a sensor, as if its wire were cut.
func (p *SimPort) SetPresent(rom ROM, present bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if d := p.find(rom); d != nil {
		d.absent = !present
	}
}

func (p *SimPort) find(rom ROM) *simDevice {
	for _, d := range p.devices {
		if d.rom == rom {
			return d
		}
	}
	return nil
}

func (d *simDevice) load(t float64) {
	raw := int16(math.Round(t * 16))
	d.sp = [9]byte{byte(raw), byte(raw >> 8), 0x4B, 0x46, 0x7F, 0xFF, 0x0C, 0x10}
	d.sp[8] = crc8(d.sp[:8])
}

func (p *SimPort) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range b {
		if p.baud == 9600 {
			p.echo = append(p.echo, p.reset(c))
		} else {
			p.echo = append(p.echo, p.slot(c == 0xFF))
		}
	}
	return len(b), nil
}

func (p *SimPort) reset(c byte) byte {
	if c != 0xF0 {
		return c
	}
	present := false
	for _, d := range p.devices {
		d.state, d.n, d.cmd = stIdle, 0, 0
		if !d.absent {
			d.state = stROMCmd
			present = true
		}
	}
	if present {
		return 0xE0
	}
	return 0xF0
}

func (p *SimPort) slot(release bool) byte {
	bus := release
	for _, d := range p.devices {
		if d.state != stIdle && !d.drive() {
			bus = false
		}
	}
	for _, d := range p.devices {
		if d.state != stIdle {
			d.clock(bus)
		}
	}
	switch {
	case bus:
		return 0xFF
	case release:
		return 0xFE // a device pulled the line low early in a read slot
	default:
		return 0x00
	}
}

// drive is the level the device leaves on the bus in this slot (false = pulls low).
func (d *simDevice) drive() bool {
	switch d.state {
	case stSearch:
		i := d.n / 3
		bit := d.rom[i/8]>>(i%8)&1 == 1
		switch d.n % 3 {
		case 0:
			return bit
		case 1:
			return !bit
		}
	case stSend:
		return d.tx[d.n] == 1
	}
	return true
}

func (d *simDevice) clock(bus bool) {
	var b byte
	if bus {
		b = 1
	}
	switch d.state {
	case stROMCmd, stFunc:
		d.cmd |= b << d.n
		if d.n++; d.n < 8 {
			return
		}
		cmd, rom := d.cmd, d.state == stROMCmd
		d.n, d.cmd, d.state = 0, 0, stIdle
		switch {
		case rom && cmd == 0xF0:
			d.state = stSearch
		case rom && cmd == 0x55:
			d.state, d.match = stMatch, true
		case rom && cmd == 0xCC:
			d.state = stFunc
		case !rom && cmd == 0x44:
			d.load(d.temp)
		case !rom && cmd == 0xBE:
			d.send(d.sp[:])
		case !rom && cmd == 0xB4:
			d.send([]byte{0xFF}) // externally powered
		}
	case stSearch:
		i := d.n / 3
		if d.n%3 == 2 && b != d.rom[i/8]>>(i%8)&1 {
			d.state = stIdle
			return
		}
		if d.n++; d.n == 64*3 {
			d.state, d.n = stFunc, 0
		}
	case stMatch:
		if b != d.rom[d.n/8]>>(d.n%8)&1 {
			d.match = false
		}
		if d.n++; d.n == 64 {
			d.n, d.state = 0, stIdle
			if d.match {
				d.state = stFunc
			}
		}
	case stSend:
		if d.n++; d.n == len(d.tx) {
			d.state, d.n = stIdle, 0
		}
	}
}

func (d *simDevice) send(data []byte) {
	d.tx = d.tx[:0]
	for _, v := range data {
		for i := 0; i < 8; i++ {
			d.tx = append(d.tx, v>>i&1)
		}
	}
	d.state, d.n = stSend, 0
}

func (p *SimPort) Read(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.echo) == 0 {
		return 0, os.ErrDeadlineExceeded
	}
	n := copy(b, p.echo)
	p.echo = p.echo[n:]
	return n, nil
}

func (p *SimPort) SetBaud(baud int) error {
	p.mu.Lock()
	p.baud = baud
	p.mu.Unlock()
	return nil
}

func (p *SimPort) Flush() error {
	p.mu.Lock()
	p.echo = p.echo[:0]
	p.mu.Unlock()
	return nil
}

func (p *SimPort) SetReadDeadline(time.Time) error { return nil }
func (p *SimPort) Close() error                    { return nil }
