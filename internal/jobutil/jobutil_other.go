//go:build !windows

package jobutil

import (
	"fmt"
	"io"
	"os/exec"
	"sync"
	"syscall"
)

// watchdogScript keeps the list of child PIDs it is told about. Its standard
// input is a pipe held by this program, so end of input means the program is
// gone, however it died. Whatever is still listed is then stopped. Each PID is
// signalled as a process group first, for children that lead their own group.
const watchdogScript = `
trap '' HUP INT TERM
pids=""
while read -r op pid; do
	case $op in
	add) pids="$pids $pid" ;;
	del)
		kept=""
		for p in $pids; do
			[ "$p" = "$pid" ] || kept="$kept $p"
		done
		pids=$kept
		;;
	esac
done
[ -n "$pids" ] || exit 0
for p in $pids; do
	kill -s TERM -- "-$p" 2>/dev/null || kill -s TERM "$p" 2>/dev/null
done
sleep 2
for p in $pids; do
	kill -s KILL -- "-$p" 2>/dev/null || kill -s KILL "$p" 2>/dev/null
done
`

var (
	watchdogMu    sync.Mutex
	watchdogInput io.WriteCloser
)

// Init starts the watchdog that stops the assigned child processes if this
// program dies without stopping them itself.
func Init() error {
	watchdogMu.Lock()
	defer watchdogMu.Unlock()
	if watchdogInput != nil {
		return nil
	}

	cmd := exec.Command("/bin/sh", "-c", watchdogScript)
	// Its own process group, so that terminal signals do not reach it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	input, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("watchdog pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start watchdog: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	watchdogInput = input
	return nil
}

// Assign puts a started process under the watchdog.
func Assign(cmd *exec.Cmd) error {
	return tellWatchdog("add", cmd)
}

// Release removes a process that has been waited for, so that its PID cannot be
// signalled after the system has given it to another process.
func Release(cmd *exec.Cmd) error {
	return tellWatchdog("del", cmd)
}

func tellWatchdog(op string, cmd *exec.Cmd) error {
	watchdogMu.Lock()
	defer watchdogMu.Unlock()
	if watchdogInput == nil || cmd == nil || cmd.Process == nil {
		return nil
	}
	if _, err := fmt.Fprintf(watchdogInput, "%s %d\n", op, cmd.Process.Pid); err != nil {
		return fmt.Errorf("watchdog %s %d: %w", op, cmd.Process.Pid, err)
	}
	return nil
}
