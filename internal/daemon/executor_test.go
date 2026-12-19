package daemon

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
)

func TestExecutorWaitClosesStdin(t *testing.T) {
	e, err := NewExecutor(context.Background(), "sh", []string{"-c", "exit 0"}, os.Environ(), t.TempDir())
	if err != nil {
		t.Fatalf("NewExecutor: %v", err)
	}
	defer e.closeStdout()
	defer e.closeStderr()

	if _, err := e.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if _, err := e.WriteStdin([]byte("late")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("WriteStdin after Wait error = %v, want io.ErrClosedPipe", err)
	}
	if err := e.CloseStdin(); err != nil {
		t.Fatalf("second CloseStdin: %v", err)
	}
}
