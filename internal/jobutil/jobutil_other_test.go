//go:build !windows

package jobutil

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const watchdogHelperEnv = "JOBUTIL_WATCHDOG_HELPER"

// TestWatchdogHelperProcess is the program that gets killed. It starts two
// children, assigns both, releases the second, and then waits.
func TestWatchdogHelperProcess(t *testing.T) {
	if os.Getenv(watchdogHelperEnv) == "" {
		t.Skip("run by TestWatchdogStopsAssignedChildren")
	}
	if err := Init(); err != nil {
		t.Fatal(err)
	}
	var pids []string
	var cmds []*exec.Cmd
	for i := 0; i < 2; i++ {
		cmd := exec.Command("sleep", "60")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: i == 0}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if err := Assign(cmd); err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, cmd)
		pids = append(pids, strconv.Itoa(cmd.Process.Pid))
	}
	if err := Release(cmds[1]); err != nil {
		t.Fatal(err)
	}
	fmt.Println("PIDS " + strings.Join(pids, " "))
	time.Sleep(time.Minute)
}

func TestWatchdogStopsAssignedChildren(t *testing.T) {
	helper := exec.Command(os.Args[0], "-test.run=^TestWatchdogHelperProcess$")
	helper.Env = append(os.Environ(), watchdogHelperEnv+"=1")
	out, err := helper.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = helper.Process.Kill(); _ = helper.Wait() }()

	var assigned, released int
	scanner := bufio.NewScanner(out)
	for scanner.Scan() {
		if _, err := fmt.Sscanf(scanner.Text(), "PIDS %d %d", &assigned, &released); err == nil {
			break
		}
	}
	if assigned == 0 || released == 0 {
		t.Fatal("helper did not report its children")
	}
	defer func() { _ = syscall.Kill(released, syscall.SIGKILL) }()

	if err := helper.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = helper.Wait()

	deadline := time.Now().Add(5 * time.Second)
	for processStillRunning(assigned) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(assigned, syscall.SIGKILL)
			t.Fatalf("assigned child %d survived its parent", assigned)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !processStillRunning(released) {
		t.Fatalf("released child %d was stopped", released)
	}
}
