package internal

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aard-fi/bdrun/internal/config"
	"github.com/aard-fi/bdrun/internal/daemon"
	_ "github.com/aard-fi/bdrun/internal/transport/socket"
)

func permissionTestDaemonConfig(socketPath string, perms int, warnOnly bool) *config.DaemonConfig {
	return &config.DaemonConfig{
		Transport: config.TransportConfig{
			Type:    "socket",
			Address: socketPath,
			Options: map[string]interface{}{
				"permissions": perms,
			},
		},
		Execution: config.ExecutionConfig{
			AllowedCommands: []config.CommandRule{{Command: "echo", AllowedArgs: []string{".*"}}},
			AllowedEnvVars:  []string{"PATH", "HOME", "USER", "TERM"},
		},
		Security: config.SecurityConfig{
			SocketPermissions: config.SocketPermsConfig{
				RequiredMode: 0600,
				WarnOnly:     warnOnly,
			},
		},
		Logging: config.LoggingConfig{Level: "error", Format: "text", Output: "stderr"},
	}
}

func TestIntegration_SocketPermissionsEnforced(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	dir, err := os.MkdirTemp("", "bdrun-perm-")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(dir)
	socketPath := filepath.Join(dir, "t.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := daemon.NewDaemon(ctx, permissionTestDaemonConfig(socketPath, 0666, false)); err == nil {
		t.Fatal("Expected daemon creation to fail on insecure socket permissions")
	}
	if _, err := os.Stat(socketPath); !os.IsNotExist(err) {
		t.Errorf("Socket should be removed after permission failure, stat err: %v", err)
	}

	d, err := daemon.NewDaemon(ctx, permissionTestDaemonConfig(socketPath, 0666, true))
	if err != nil {
		t.Fatalf("Expected warn-only permissions to allow daemon creation: %v", err)
	}
	defer d.Shutdown()
	info, err := os.Stat(socketPath)
	if err != nil {
		t.Fatalf("Failed to stat socket: %v", err)
	}
	if info.Mode().Perm() != 0666 {
		t.Errorf("Expected configured permissions 0666 to be applied, got %04o", info.Mode().Perm())
	}
}
