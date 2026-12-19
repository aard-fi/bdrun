package client

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

func deadPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}
	pid := cmd.Process.Pid
	if err := cmd.Wait(); err != nil {
		t.Fatalf("wait helper: %v", err)
	}
	return pid
}

func TestCleanupAllTrackedHooksHandlesMissingInfoAndMalformedPID(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".bdrun", "hooks")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}

	// Malformed PID file should be removed rather than leaving stale state.
	malformedHash := socketHash("/tmp/malformed.sock")
	if err := os.WriteFile(filepath.Join(dir, malformedHash+".pid"), []byte("not-a-pid"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, malformedHash+".info"), []byte("socket=/tmp/malformed.sock\n"), 0600); err != nil {
		t.Fatal(err)
	}

	// Valid PID file with no .info: cleanup must still remove tracking files.
	socketPath := filepath.Join(t.TempDir(), "hook.sock")
	if err := os.WriteFile(socketPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	noInfoHash := socketHash(socketPath)
	if err := os.WriteFile(filepath.Join(dir, noInfoHash+".pid"), []byte(strconv.Itoa(deadPID(t))), 0600); err != nil {
		t.Fatal(err)
	}

	// Complete tracking entry: both tracking files and the socket are removed.
	completeSocket := filepath.Join(t.TempDir(), "complete.sock")
	if err := os.WriteFile(completeSocket, nil, 0600); err != nil {
		t.Fatal(err)
	}
	completeHash := socketHash(completeSocket)
	if err := os.WriteFile(filepath.Join(dir, completeHash+".pid"), []byte(strconv.Itoa(deadPID(t))), 0600); err != nil {
		t.Fatal(err)
	}
	info := "socket=" + completeSocket + "\nstarted=dead\n"
	if err := os.WriteFile(filepath.Join(dir, completeHash+".info"), []byte(info), 0600); err != nil {
		t.Fatal(err)
	}

	if err := CleanupAllTrackedHooks(); err != nil {
		t.Fatalf("CleanupAllTrackedHooks: %v", err)
	}

	for _, path := range []string{
		filepath.Join(dir, malformedHash+".pid"),
		filepath.Join(dir, malformedHash+".info"),
		filepath.Join(dir, noInfoHash+".pid"),
		filepath.Join(dir, noInfoHash+".info"),
		filepath.Join(dir, completeHash+".pid"),
		filepath.Join(dir, completeHash+".info"),
		completeSocket,
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("expected %s to be removed, stat err=%v", path, err)
		}
	}
	// Without an info file the socket path is unknown; the tracking files are
	// still cleaned up, but the socket itself cannot be unlinked.
	if _, err := os.Stat(socketPath); err != nil {
		t.Errorf("no-info socket should remain untouched, stat err=%v", err)
	}
}
