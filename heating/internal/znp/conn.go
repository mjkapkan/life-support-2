// Package znp talks to a TI Z-Stack 3.x coordinator (CC2652P on the SONOFF
// ZBDongle-P) over its serial Monitor and Test (MT) API. It implements only
// what an on/off controller needs: forming or restoring the network, pairing,
// interviewing devices, and sending ZCL frames.
package znp

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

const (
	typeSREQ = 0x20 // synchronous request; the stick answers with an SRSP
	typeAREQ = 0x40 // asynchronous message, either direction
	typeSRSP = 0x60
)

// Frame is one MT frame: SOF 0xFE, length, CMD0 (type|subsystem), CMD1, data, XOR checksum.
type Frame struct {
	Type, Sub, Cmd byte
	Data           []byte
}

func (f Frame) encode() []byte {
	b := make([]byte, 0, len(f.Data)+5)
	b = append(b, 0xFE, byte(len(f.Data)), f.Type|f.Sub, f.Cmd)
	b = append(b, f.Data...)
	var fcs byte
	for _, v := range b[1:] {
		fcs ^= v
	}
	return append(b, fcs)
}

// readFrame returns the next well-formed frame, skipping noise and frames
// with a bad checksum.
func readFrame(r *bufio.Reader) (Frame, error) {
	for {
		c, err := r.ReadByte()
		if err != nil {
			return Frame{}, err
		}
		if c != 0xFE {
			continue
		}
		n, err := r.ReadByte()
		if err != nil {
			return Frame{}, err
		}
		if n > 250 {
			continue
		}
		buf := make([]byte, int(n)+3)
		if _, err := io.ReadFull(r, buf); err != nil {
			return Frame{}, err
		}
		fcs := n
		for _, v := range buf[:len(buf)-1] {
			fcs ^= v
		}
		if fcs != buf[len(buf)-1] {
			continue
		}
		return Frame{Type: buf[0] & 0xE0, Sub: buf[0] & 0x1F, Cmd: buf[1], Data: buf[2 : 2+n]}, nil
	}
}

// Conn is the MT transport: it matches SRSPs to SREQs, hands AREQs to whoever
// is waiting for them, and queues the rest.
type Conn struct {
	w      io.Writer
	wmu    sync.Mutex
	reqmu  sync.Mutex // the MT API allows one SREQ in flight
	srsp   chan Frame
	mu     sync.Mutex
	waits  []*Waiter
	events chan Frame
	done   chan struct{}
	err    error
}

func newConn(rw io.ReadWriter) *Conn {
	c := &Conn{w: rw, srsp: make(chan Frame, 1), events: make(chan Frame, 32), done: make(chan struct{})}
	go c.readLoop(bufio.NewReader(rw))
	return c
}

func (c *Conn) readLoop(r *bufio.Reader) {
	for {
		f, err := readFrame(r)
		if err != nil {
			c.err = err
			close(c.done)
			return
		}
		switch f.Type {
		case typeSRSP:
			select {
			case c.srsp <- f:
			default: // a late reply to a request that already timed out
			}
		case typeAREQ:
			if !c.deliver(f) {
				select {
				case c.events <- f:
				default: // nobody is draining events; drop rather than stall replies
				}
			}
		}
	}
}

func (c *Conn) write(f Frame) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := c.w.Write(f.encode())
	return err
}

func (c *Conn) writeRaw(b []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := c.w.Write(b)
	return err
}

// Request sends an SREQ and returns the data of its SRSP.
func (c *Conn) Request(sub, cmd byte, data []byte) ([]byte, error) {
	return c.RequestTimeout(sub, cmd, data, 6*time.Second)
}

func (c *Conn) RequestTimeout(sub, cmd byte, data []byte, d time.Duration) ([]byte, error) {
	c.reqmu.Lock()
	defer c.reqmu.Unlock()
	select {
	case <-c.srsp:
	default:
	}
	if err := c.write(Frame{typeSREQ, sub, cmd, data}); err != nil {
		return nil, err
	}
	t := time.NewTimer(d)
	defer t.Stop()
	for {
		select {
		case f := <-c.srsp:
			if f.Sub == 0 && f.Cmd == 0 && len(f.Data) >= 3 { // MT RPC error
				return nil, fmt.Errorf("znp: stick rejected %02x/%02x: RPC error %d", sub, cmd, f.Data[0])
			}
			if f.Sub != sub || f.Cmd != cmd {
				continue
			}
			return f.Data, nil
		case <-t.C:
			return nil, fmt.Errorf("znp: no reply to %02x/%02x", sub, cmd)
		case <-c.done:
			return nil, c.Err()
		}
	}
}

// Send writes an AREQ.
func (c *Conn) Send(sub, cmd byte, data []byte) error {
	return c.write(Frame{typeAREQ, sub, cmd, data})
}

func (c *Conn) Err() error {
	select {
	case <-c.done:
		if c.err == nil {
			return errors.New("znp: connection closed")
		}
		return fmt.Errorf("znp: connection lost: %w", c.err)
	default:
		return nil
	}
}

// Waiter catches one AREQ. Register it before sending the request that
// triggers the AREQ, so a quick answer is not missed.
type Waiter struct {
	sub, cmd byte
	match    func([]byte) bool
	ch       chan []byte
	c        *Conn
}

func (c *Conn) Expect(sub, cmd byte, match func([]byte) bool) *Waiter {
	w := &Waiter{sub: sub, cmd: cmd, match: match, ch: make(chan []byte, 1), c: c}
	c.mu.Lock()
	c.waits = append(c.waits, w)
	c.mu.Unlock()
	return w
}

func (c *Conn) deliver(f Frame) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, w := range c.waits {
		if w.sub == f.Sub && w.cmd == f.Cmd && (w.match == nil || w.match(f.Data)) {
			w.ch <- f.Data
			c.waits = append(c.waits[:i], c.waits[i+1:]...)
			return true
		}
	}
	return false
}

func (w *Waiter) Wait(d time.Duration) ([]byte, error) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case data := <-w.ch:
		return data, nil
	case <-t.C:
		w.Cancel()
		return nil, fmt.Errorf("znp: timed out waiting for %02x/%02x", w.sub, w.cmd)
	case <-w.c.done:
		w.Cancel()
		return nil, w.c.Err()
	}
}

func (w *Waiter) Cancel() {
	c := w.c
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, x := range c.waits {
		if x == w {
			c.waits = append(c.waits[:i], c.waits[i+1:]...)
			return
		}
	}
}
