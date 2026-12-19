package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/aard-fi/bdrun/internal/protocol"
)

func TestCleanupSessionKillsOwnedExecutions(t *testing.T) {
	daemonCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	d := &Daemon{
		ctx:        daemonCtx,
		executions: make(map[string]*CommandExecution),
		sessions:   make(map[string]*Session),
	}

	sessionCtx, sessionCancel := context.WithCancel(daemonCtx)
	defer sessionCancel()
	session := &Session{
		ConnectionID: "session-owned",
		ctx:          sessionCtx,
		cancel:       sessionCancel,
		SendCh:       make(chan *protocol.Message, 1),
	}

	otherSession := &Session{
		ConnectionID: "session-other",
		ctx:          sessionCtx,
		cancel:       sessionCancel,
		SendCh:       make(chan *protocol.Message, 1),
	}

	exec, err := NewCommandExecution(sessionCtx, "owned-exec", "sleep", []string{"60"}, nil, "", false, nil, 0)
	if err != nil {
		t.Fatalf("NewCommandExecution failed: %v", err)
	}
	exec.owner = session
	d.executions[exec.ExecID] = exec

	otherExec, err := NewCommandExecution(sessionCtx, "other-exec", "sleep", []string{"60"}, nil, "", false, nil, 0)
	if err != nil {
		t.Fatalf("NewCommandExecution (other) failed: %v", err)
	}
	otherExec.owner = otherSession
	d.executions[otherExec.ExecID] = otherExec
	defer otherExec.Kill()

	processPID := exec.Regular.PID()

	d.cleanupSession(session)

	if _, exists := d.executions[exec.ExecID]; exists {
		t.Errorf("owned execution still present in map after cleanup")
	}
	if _, exists := d.executions[otherExec.ExecID]; !exists {
		t.Errorf("unrelated execution was removed from map")
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		err := syscall.Kill(processPID, 0)
		if err == syscall.ESRCH {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("owned process %d was not terminated", processPID)
}

func TestKillTerminatesGrandchildren(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	script := `sleep 60 & echo $! > "$1"; wait`

	exec, err := NewCommandExecution(context.Background(), "pgid-test", "sh", []string{"-c", script, "sh", pidFile}, nil, "", false, nil, 0)
	if err != nil {
		t.Fatalf("NewCommandExecution failed: %v", err)
	}
	defer exec.Kill()

	var childPID int
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(pidFile)
		if err == nil && strings.TrimSpace(string(data)) != "" {
			childPID, err = strconv.Atoi(strings.TrimSpace(string(data)))
			if err == nil {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if childPID == 0 {
		t.Fatalf("grandchild PID file was not written")
	}

	if err := exec.Kill(); err != nil {
		t.Fatalf("Kill failed: %v", err)
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(childPID, 0); err == syscall.ESRCH {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("grandchild process %d survived Kill", childPID)
}
