package socket

import (
	"os"
	"path/filepath"
	"testing"
)

func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "bdrun-sock-")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestCreateListenerAppliesPermissions(t *testing.T) {
	tests := []struct {
		name  string
		perms interface{}
	}{
		{"int from viper", int(0600)},
		{"os.FileMode", os.FileMode(0600)},
		{"octal string", "0600"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			address := filepath.Join(shortTempDir(t), "t.sock")
			sf := &socketFactory{}
			listener, err := sf.CreateListener(map[string]interface{}{
				"address":     address,
				"permissions": tt.perms,
			})
			if err != nil {
				t.Fatalf("CreateListener failed: %v", err)
			}
			defer listener.Close()

			info, err := os.Stat(address)
			if err != nil {
				t.Fatalf("Failed to stat socket: %v", err)
			}
			if info.Mode().Perm() != 0600 {
				t.Errorf("Expected permissions 0600, got %04o", info.Mode().Perm())
			}
			if err := CheckSocketPermissions(address, 0600); err != nil {
				t.Errorf("CheckSocketPermissions rejected secure socket: %v", err)
			}
		})
	}
}

func TestCreateListenerRejectsInvalidPermissions(t *testing.T) {
	address := filepath.Join(shortTempDir(t), "t.sock")
	sf := &socketFactory{}
	if _, err := sf.CreateListener(map[string]interface{}{
		"address":     address,
		"permissions": true,
	}); err == nil {
		t.Fatal("Expected error for invalid permissions type")
	}
	if _, err := os.Stat(address); !os.IsNotExist(err) {
		t.Errorf("Socket file should not remain after listener failure, stat err: %v", err)
	}
}

func TestCheckSocketPermissions(t *testing.T) {
	address := filepath.Join(shortTempDir(t), "t.sock")
	sf := &socketFactory{}
	listener, err := sf.CreateListener(map[string]interface{}{
		"address": address,
	})
	if err != nil {
		t.Fatalf("CreateListener failed: %v", err)
	}
	defer listener.Close()

	if err := os.Chmod(address, 0666); err != nil {
		t.Fatalf("Failed to chmod socket: %v", err)
	}
	if err := CheckSocketPermissions(address, 0600); err == nil {
		t.Error("Expected insecure mode 0666 to be rejected")
	}
	if err := os.Chmod(address, 0600); err != nil {
		t.Fatalf("Failed to chmod socket: %v", err)
	}
	if err := CheckSocketPermissions(address, 0600); err != nil {
		t.Errorf("Expected mode 0600 to be accepted: %v", err)
	}
}
