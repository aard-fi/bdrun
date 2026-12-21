package daemon

import (
	"context"
	"testing"
)

func TestNewPTYExecutorStartsCommand(t *testing.T) {
	pe, err := NewPTYExecutor(context.Background(), "/bin/sh", []string{"-c", "exit 7"}, []string{"PATH=/usr/bin:/bin"}, "", nil)
	if err != nil {
		t.Fatalf("NewPTYExecutor: %v", err)
	}
	defer pe.Close()

	code, err := pe.Wait()
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if code != 7 {
		t.Fatalf("exit code = %d, want 7", code)
	}
}
