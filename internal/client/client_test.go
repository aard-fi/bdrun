package client

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aard-fi/bdrun/internal/config"
)

func TestRunClientHooksSocketTimeout(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	socketPath := filepath.Join(t.TempDir(), "never-created.sock")
	hooks := []config.HookCommand{{
		Command:       "sh",
		Args:          []string{"-c", "sleep 5"},
		Description:   "timeout test",
		CreatesSocket: true,
		SocketTimeout: 200 * time.Millisecond,
	}}

	start := time.Now()
	_, err := runClientHooks(hooks, socketPath)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("Expected timeout error")
	}
	if elapsed > 2*time.Second {
		t.Errorf("Hook timeout took too long: %v", elapsed)
	}

	// Timeout cleanup should remove PID tracking files.
	entries, err := os.ReadDir(filepath.Join(home, ".bdrun", "hooks"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("Failed to read hook tracking dir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("Expected no tracking files after timeout, found %d", len(entries))
	}
}
