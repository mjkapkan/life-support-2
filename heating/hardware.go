//go:build !js

package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"time"

	"heating/internal/onewire"
	"heating/internal/serial"
	"heating/internal/znp"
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
	return func() (io.ReadWriteCloser, string, error) { return openStickAt(store.Get().ZigbeePort) }
}

func openStickAt(spec string) (io.ReadWriteCloser, string, error) {
	path, err := findPort(spec, true)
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

// The checks below test the hardware from the command line, before the
// controller relies on it. They print what they find and return an exit code.

func listPorts() int {
	ttys := listTTYs()
	if len(ttys) == 0 {
		fmt.Println("No USB serial ports.")
		return 1
	}
	for _, t := range ttys {
		kind := "could be the 1-Wire adapter"
		if t.isZigbeeStick() {
			kind = "SONOFF Zigbee stick"
		}
		fmt.Printf("%s\n    %s\n", t, kind)
		if id := byID(t.dev); id != "" {
			fmt.Printf("    stable name: %s\n", id)
		}
	}
	return 0
}

// checkBus reads every sensor on the 1-Wire bus for a number of rounds and
// reports good readings and errors per sensor, to prove the wiring.
func checkBus(spec string, rounds, expect int) int {
	path, err := findPort(spec, false)
	if err != nil {
		fmt.Println(err)
		return 2
	}
	p, err := serial.Open(path, 115200)
	if err != nil {
		fmt.Println(err)
		return 2
	}
	defer p.Close()
	fmt.Printf("1-Wire adapter on %s\n", path)
	return busReport(os.Stdout, onewire.New(p), rounds, expect)
}

// busReport does the reading for checkBus. expect > 0 is how many sensors
// should be on the bus.
func busReport(w io.Writer, m *onewire.Master, rounds, expect int) int {
	// The union of a few searches: one misread bit can neither hide a sensor
	// nor list one twice.
	var roms []onewire.ROM
	var err error
	for try := 0; try < 3; try++ {
		found, e := m.Search()
		if e != nil {
			err = e
			continue
		}
		for _, r := range found {
			if !slices.Contains(roms, r) {
				roms = append(roms, r)
			}
		}
	}
	if len(roms) > 0 {
		err = nil
	}
	switch {
	case err != nil:
		fmt.Fprintf(w, "Searching the bus failed: %v\n", err)
		fmt.Fprintln(w, "Check the wiring: data to TX through a Schottky diode (band towards TX) and to RX, the pull-up from data to +V, and ground.")
		return 1
	case len(roms) == 0:
		fmt.Fprintln(w, "No sensor answered. Check that data, +V and ground reach the sensors and that the pull-up is fitted.")
		return 1
	}
	para, _ := m.Parasitic()
	fmt.Fprintf(w, "Found %d sensor(s)", len(roms))
	if expect > 0 && len(roms) != expect {
		fmt.Fprintf(w, ", but %d are connected: check the cable of the missing one", expect)
	}
	if para {
		fmt.Fprint(w, "; at least one runs on parasite power (no +V wire), so they are converted one at a time")
	}
	fmt.Fprintln(w)

	type tally struct {
		ok, crc, silent, other int
		lo, hi                 float64
	}
	stats := make([]tally, len(roms))
	head := "round"
	for i, r := range roms {
		head += fmt.Sprintf("  %d:%s", i+1, r.String()[10:])
	}
	fmt.Fprintln(w, head)
	missed := 0
	for round := 1; round <= rounds; round++ {
		if !para {
			if err := m.ConvertAll(); err != nil {
				fmt.Fprintf(w, "%5d  conversion failed: %v\n", round, err)
				continue
			}
		}
		line := fmt.Sprintf("%5d", round)
		for i, r := range roms {
			if para {
				m.Convert(r)
			}
			t, err := m.ReadTemp(r)
			st := &stats[i]
			switch {
			case err == nil:
				if st.ok == 0 || t < st.lo {
					st.lo = t
				}
				if st.ok == 0 || t > st.hi {
					st.hi = t
				}
				st.ok++
				line += fmt.Sprintf("  %8.2f", t)
			case errors.Is(err, onewire.ErrCRC):
				st.crc++
				line += "       CRC"
			case errors.Is(err, onewire.ErrNoData):
				st.silent++
				line += "    silent"
			default:
				st.other++
				line += "     error"
			}
		}
		if round%10 == 0 { // a search reads many more bits than a temperature, so it shows marginal wiring first
			if found, err := m.Search(); err != nil || len(found) != len(roms) || slices.ContainsFunc(roms, func(r onewire.ROM) bool { return !slices.Contains(found, r) }) {
				missed++
				line += fmt.Sprintf("   search found %d of %d", len(found), len(roms))
			}
		}
		fmt.Fprintln(w, line)
	}

	fmt.Fprintln(w, "\nsensor            good   CRC  silent  other   min     max")
	clean := missed == 0 && (expect == 0 || len(roms) == expect)
	for i, r := range roms {
		st := stats[i]
		fmt.Fprintf(w, "%d:%s  %4d  %4d  %6d  %5d  %6.2f  %6.2f\n", i+1, r, st.ok, st.crc, st.silent, st.other, st.lo, st.hi)
		if st.ok != rounds {
			clean = false
		}
	}
	if clean {
		fmt.Fprintf(w, "\nAll %d sensors read cleanly in all %d rounds.\n", len(roms), rounds)
		return 0
	}
	fmt.Fprintln(w, "\nSome readings failed. Usual causes, in order: no diode or a silicon (not Schottky) diode on TX;")
	fmt.Fprintln(w, "pull-up too weak for the cable length (try 2.2 kOhm); long untwisted cable; a loose joint at the junction.")
	return 1
}

// checkStick wakes the Zigbee stick and reports what it runs and whether it
// already holds a network. It writes nothing to the stick.
func checkStick(spec string) int {
	rw, path, err := openStickAt(spec)
	if err != nil {
		fmt.Println(err)
		return 2
	}
	defer rw.Close()
	fmt.Printf("Zigbee stick on %s\n", path)
	info, err := znp.New(rw, log.Printf).Probe()
	if err != nil {
		fmt.Printf("The stick does not answer: %v\n", err)
		fmt.Println("Unplug it and plug it back in. If it still does not answer, it may not have coordinator firmware (Z-Stack 3.x.0) on it.")
		return 1
	}
	fmt.Printf("Firmware: %s\n", info.Version)
	if info.Product != 1 {
		fmt.Println("Warning: this is not Z-Stack 3.x.0 coordinator firmware, which this controller is written for.")
	}
	fmt.Printf("Address:  %016X\n", info.IEEE)
	if info.Configured {
		ch := 0
		for ; ch < 32 && info.Channels>>ch&1 == 0; ch++ {
		}
		fmt.Printf("It already holds a network: PAN %04X, channel %d. The controller re-forms it with its own settings unless they match.\n", info.PanID, ch)
	} else {
		fmt.Println("No network stored yet; the controller forms one the first time it starts.")
	}
	return 0
}
