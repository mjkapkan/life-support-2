package main

import "syscall"

// clockSynced reports whether the kernel's clock is kept in step by NTP.
// After a reboot it stays unsynchronised until NTP has set it.
func clockSynced() bool {
	var tx syscall.Timex // Modes 0: read only
	state, err := syscall.Adjtimex(&tx)
	const timeError, staUnsync = 5, 0x40
	return err == nil && state != timeError && tx.Status&staUnsync == 0
}
