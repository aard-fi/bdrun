package internal

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/aard-fi/bdrun/internal/client"
	"github.com/aard-fi/bdrun/internal/config"
	"github.com/aard-fi/bdrun/internal/daemon"
	_ "github.com/aard-fi/bdrun/internal/transport/socket"
)

func TestIntegration_ListCommands(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	tmpDir := t.TempDir()
	socketPath := filepath.Join(tmpDir, "commands.sock")

	daemonCfg := &config.DaemonConfig{
		Transport: config.TransportConfig{Type: "socket", Address: socketPath},
		Execution: config.ExecutionConfig{
			WorkingDir: tmpDir,
			Timeout:    30 * time.Second,
			AllowedCommands: []config.CommandRule{
				{
					Command:     "gh",
					Regex:       false,
					AllowedArgs: []string{".*"},
					AllowPTY:    true,
				},
				{
					Command:     "git",
					Regex:       false,
					AllowedArgs: []string{".*"},
					DeniedArgs:  []string{"^push$"},
					AllowPTY:    false,
				},
				{
					Command:  "^podman$",
					Regex:    true,
					AllowPTY: true,
				},
			},
			AllowedEnvVars: []string{"PATH", "HOME", "TERM", "USER"},
			PTY: config.PTYConfig{
				Enabled:     true,
				Term:        "xterm",
				DefaultRows: 24,
				DefaultCols: 80,
			},
		},
		Security: config.SecurityConfig{
			SocketPermissions: config.SocketPermsConfig{
				RequiredMode: 0600,
			},
		},
		Logging: config.LoggingConfig{Level: "error", Format: "text", Output: "stderr"},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	d, err := daemon.NewDaemon(ctx, daemonCfg)
	if err != nil {
		t.Fatalf("Failed to create daemon: %v", err)
	}
	daemonDone := make(chan error, 1)
	go func() { daemonDone <- d.Run() }()
	defer d.Shutdown()
	time.Sleep(100 * time.Millisecond)

	clientCfg := &config.ClientConfig{
		Transport: config.TransportConfig{Type: "socket", Address: socketPath},
		Logging:   config.LoggingConfig{Level: "error", Format: "text", Output: "stderr"},
	}
	c, err := client.NewClient(ctx, clientCfg)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	defer c.Close()

	rules, err := c.ListCommands()
	if err != nil {
		t.Fatalf("ListCommands failed: %v", err)
	}
	if len(rules) != 3 {
		t.Fatalf("Expected 3 command rules, got %d", len(rules))
	}
	if rules[0].GetCommand() != "gh" || rules[0].GetRegex() || !rules[0].GetAllowPty() || rules[0].GetHasDeniedArgs() {
		t.Errorf("Unexpected gh rule: %+v", rules[0])
	}
	if rules[1].GetCommand() != "git" || rules[1].GetRegex() || rules[1].GetAllowPty() || !rules[1].GetHasDeniedArgs() {
		t.Errorf("Unexpected git rule: %+v", rules[1])
	}
	if rules[2].GetCommand() != "^podman$" || !rules[2].GetRegex() || !rules[2].GetAllowPty() || rules[2].GetHasDeniedArgs() {
		t.Errorf("Unexpected regex rule: %+v", rules[2])
	}
}
