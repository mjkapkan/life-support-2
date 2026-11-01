package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type usbTTY struct {
	dev                   string
	vid, pid, serial      string
	manufacturer, product string
}

// listTTYs finds USB serial ports and the USB device behind each.
func listTTYs() []usbTTY {
	var out []usbTTY
	for _, pat := range []string{"/sys/class/tty/ttyUSB*", "/sys/class/tty/ttyACM*"} {
		matches, _ := filepath.Glob(pat)
		for _, m := range matches {
			t := usbTTY{dev: "/dev/" + filepath.Base(m)}
			d, err := filepath.EvalSymlinks(filepath.Join(m, "device"))
			for ; err == nil && d != "/" && d != "."; d = filepath.Dir(d) {
				if _, err := os.Stat(filepath.Join(d, "idVendor")); err == nil {
					read := func(name string) string {
						b, _ := os.ReadFile(filepath.Join(d, name))
						return strings.TrimSpace(string(b))
					}
					t.vid, t.pid, t.serial = read("idVendor"), read("idProduct"), read("serial")
					t.manufacturer, t.product = read("manufacturer"), read("product")
					break
				}
			}
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].dev < out[j].dev })
	return out
}

// isZigbeeStick recognises the SONOFF ZBDongle-P: ITead programs its CP2102N
// with "ITead" / "Sonoff Zigbee 3.0 USB Dongle Plus".
func (t usbTTY) isZigbeeStick() bool {
	s := strings.ToLower(t.manufacturer + " " + t.product)
	return strings.Contains(s, "zigbee") || strings.Contains(s, "itead") || strings.Contains(s, "sonoff")
}

// findPort resolves a port setting: an explicit /dev path, "auto", or
// "usb:VID:PID[:SERIAL]". With "auto" the Zigbee side takes the SONOFF stick
// and the 1-Wire side takes the first other USB serial port.
func findPort(spec string, zigbee bool) (string, error) {
	if strings.HasPrefix(spec, "/") {
		return spec, nil
	}
	ttys := listTTYs()
	if f, ok := strings.CutPrefix(spec, "usb:"); ok {
		p := strings.Split(strings.ToLower(f), ":")
		for _, t := range ttys {
			if len(p) >= 2 && t.vid == p[0] && t.pid == p[1] && (len(p) < 3 || strings.EqualFold(t.serial, p[2])) {
				return t.dev, nil
			}
		}
		return "", fmt.Errorf("no USB serial port matches %q", spec)
	}
	if spec != "auto" {
		return "", fmt.Errorf("bad port setting %q", spec)
	}
	for _, t := range ttys {
		if t.isZigbeeStick() == zigbee {
			return t.dev, nil
		}
	}
	if zigbee {
		return "", fmt.Errorf("no SONOFF Zigbee stick among %d USB serial ports", len(ttys))
	}
	return "", fmt.Errorf("no USB serial port for the 1-Wire adapter (found %d)", len(ttys))
}
