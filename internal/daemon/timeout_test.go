package daemon

import (
	"context"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCommandExecutionEnforcesTimeout(t *testing.T) {
	dir := t.TempDir()
	pidFile := dir + "/child.pid"

	exec, err := NewCommandExecution(context.Background(), "timeout-test", "sh",
		[]string{"-c", `echo $$ > "$1"; sleep 60`, "sh", pidFile},
		nil, "", false, nil, 150*time.Millisecond)
	if err != nil {
		t.Fatalf("NewCommandExecution failed: %v", err)
	}

	select {
	case code := <-exec.ExitCh:
		if code != 124 {
			t.Fatalf("expected timeout exit code 124, got %d", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for execution timeout")
	}

	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read child pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("parse child pid: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("child process %d survived timeout", pid)
}

func TestCommandExecutionTimeoutDisabled(t *testing.T) {
	exec, err := NewCommandExecution(context.Background(), "no-timeout-test", "sh",
		[]string{"-c", "exit 7"}, nil, "", false, nil, 0)
	if err != nil {
		t.Fatalf("NewCommandExecution failed: %v", err)
	}
	select {
	case code := <-exec.ExitCh:
		if code != 7 {
			t.Fatalf("expected exit code 7, got %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for command")
	}
}
