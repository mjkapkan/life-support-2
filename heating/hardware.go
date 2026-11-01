//go:build !js

package main

import (
	"io"
	"log"
	"time"

	"heating/internal/onewire"
	"heating/internal/serial"
)

func openOneWire(store *Store) func() (onewire.Port, string, error) {
	return func() (onewire.Port, string, error) {
		path, err := findPort(store.Get().OneWirePort, false)
		if err != nil {
			return nil, "", err
		}
		p, err := serial.Open(path, 115200)
		return p, path, err
	}
}

func openStick(store *Store) func() (io.ReadWriteCloser, string, error) {
	return func() (io.ReadWriteCloser, string, error) {
		path, err := findPort(store.Get().ZigbeePort, true)
		if err != nil {
			return nil, "", err
		}
		p, err := serial.Open(path, 115200)
		if err != nil {
			return nil, path, err
		}
		// On the ZBDongle-P, RTS drives the CC2652P's reset and DTR its
		// bootloader pin. Pulse reset with the bootloader pin released so the
		// chip restarts into the Zigbee firmware (zigpy-znp's default sequence).
		for _, rts := range []bool{false, true, false} {
			if err := p.SetModemLines(false, rts); err != nil {
				log.Printf("zigbee: setting RTS: %v", err)
			}
			time.Sleep(150 * time.Millisecond)
		}
		p.Flush()
		return p, path, nil
	}
}
