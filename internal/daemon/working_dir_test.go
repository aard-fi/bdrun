package daemon

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveWorkingDir(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	link := filepath.Join(root, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}

	if got, err := resolveWorkingDir(root, ""); err != nil || got != root {
		t.Fatalf("empty request = %q, %v; want %q, nil", got, err, root)
	}
	if got, err := resolveWorkingDir(root, sub); err != nil {
		t.Fatalf("subdir request: %v", err)
	} else if realSub, _ := filepath.EvalSymlinks(sub); got != realSub {
		t.Fatalf("subdir = %q, want %q", got, realSub)
	}

	badCases := []struct {
		name       string
		defaultDir string
		requested  string
	}{
		{"empty default", "", sub},
		{"relative", root, "sub"},
		{"outside", root, outside},
		{"symlink escape", root, link},
		{"file", root, file},
		{"missing", root, filepath.Join(root, "missing")},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := resolveWorkingDir(tc.defaultDir, tc.requested); err == nil {
				t.Fatalf("expected error, got %q", got)
			}
		})
	}
}
