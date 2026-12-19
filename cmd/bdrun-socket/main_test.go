package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsMainBinaryName(t *testing.T) {
	for _, name := range []string{"bdrun-socket", "bdrun-relay", "bdrun-research"} {
		if !isMainBinaryName(name) {
			t.Errorf("Expected %q to be a main binary", name)
		}
	}
	for _, name := range []string{"podman", "bdrun-ssh", "bdrun-prod", "ls"} {
		if isMainBinaryName(name) {
			t.Errorf("Expected %q to use multi-call mode", name)
		}
	}
}

func TestLoadDefaultClientConfigRejectsMissingExplicitConfig(t *testing.T) {
	t.Setenv("BDRUN_CONFIG", filepath.Join(t.TempDir(), "does-not-exist.yaml"))
	t.Setenv("BDRUN_CLIENT_CONFIG", "")

	if _, err := loadDefaultClientConfig(); err == nil {
		t.Fatal("Expected error for explicitly configured missing file")
	}
}

func TestLoadDefaultClientConfigExtensionlessExplicitConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "client-config")
	content := "transport:\n  type: socket\n  address: /tmp/explicit.sock\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}
	t.Setenv("BDRUN_CONFIG", path)
	t.Setenv("BDRUN_CLIENT_CONFIG", "")

	cfg, err := loadDefaultClientConfig()
	if err != nil {
		t.Fatalf("Failed to load explicit config: %v", err)
	}
	if cfg.Transport.Address != "/tmp/explicit.sock" {
		t.Errorf("Unexpected address: %s", cfg.Transport.Address)
	}
}

func TestParseClientArgs(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		configPath string
		cmd        string
		cmdArgs    []string
		wantErr    bool
	}{
		{
			name:    "command only",
			args:    []string{"echo", "hello"},
			cmd:     "echo",
			cmdArgs: []string{"hello"},
		},
		{
			name:       "config short",
			args:       []string{"-c", "/tmp/client.yaml", "echo", "hi"},
			configPath: "/tmp/client.yaml",
			cmd:        "echo",
			cmdArgs:    []string{"hi"},
		},
		{
			name:       "config long equals",
			args:       []string{"--config=/tmp/client.yaml", "git", "status"},
			configPath: "/tmp/client.yaml",
			cmd:        "git",
			cmdArgs:    []string{"status"},
		},
		{
			name:    "flags after command are command args",
			args:    []string{"git", "--config", "x"},
			cmd:     "git",
			cmdArgs: []string{"--config", "x"},
		},
		{
			name:    "double dash terminates flags",
			args:    []string{"--", "--config", "x"},
			cmd:     "--config",
			cmdArgs: []string{"x"},
		},
		{
			name:    "missing command",
			args:    []string{"--config", "/tmp/client.yaml"},
			wantErr: true,
		},
		{
			name:    "missing config value",
			args:    []string{"--config"},
			wantErr: true,
		},
		{
			name:    "no args",
			args:    nil,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, cmd, args, err := parseClientArgs(tc.args)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got config=%q cmd=%q args=%v", cfg, cmd, args)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg != tc.configPath || cmd != tc.cmd || strings.Join(args, "\x00") != strings.Join(tc.cmdArgs, "\x00") {
				t.Fatalf("got config=%q cmd=%q args=%v, want config=%q cmd=%q args=%v", cfg, cmd, args, tc.configPath, tc.cmd, tc.cmdArgs)
			}
		})
	}
}
