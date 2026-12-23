//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// notifyTermination delivers the signals that must stop the modules. A hangup,
// sent when the terminal closes, is left alone if the program was started with
// it ignored (nohup).
func notifyTermination(signals chan<- os.Signal) {
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	if !signal.Ignored(syscall.SIGHUP) {
		signal.Notify(signals, syscall.SIGHUP)
	}
}

// mustQuitOnSignal reports whether the application has to quit itself. Fyne
// quits on interrupt and terminate, but not on hangup.
func mustQuitOnSignal(sig os.Signal) bool {
	return sig == syscall.SIGHUP
}
