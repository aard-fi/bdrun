package main

import (
	"os"
	"path/filepath"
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
