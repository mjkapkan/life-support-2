//go:build !linux

package main

// clockSynced: in the browser the simulator keeps its own clock.
func clockSynced() bool { return true }
