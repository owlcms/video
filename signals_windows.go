//go:build windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// notifyTermination delivers the signals that must stop the modules.
func notifyTermination(signals chan<- os.Signal) {
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
}

// mustQuitOnSignal reports whether the application has to quit itself. Fyne
// already quits on the signals delivered here.
func mustQuitOnSignal(os.Signal) bool {
	return false
}
