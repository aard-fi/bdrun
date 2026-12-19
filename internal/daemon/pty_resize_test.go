package daemon

import (
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/aard-fi/bdrun/internal/protocol"
)

func TestHandlePTYResizeRejectsMissingSize(t *testing.T) {
	d := &Daemon{
		executions: map[string]*CommandExecution{
			"exec-1": {ExecID: "exec-1"},
		},
	}

	payload, err := proto.Marshal(&protocol.PTYResize{ExecId: "exec-1"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	if _, err := d.handlePTYResize(&protocol.Message{Payload: payload}); err == nil {
		t.Fatalf("expected error for missing terminal size")
	}
}

func TestHandlePTYResizeRejectsNonPTYExecution(t *testing.T) {
	d := &Daemon{
		executions: map[string]*CommandExecution{
			"exec-1": {ExecID: "exec-1", UsesPTY: false},
		},
	}

	payload, err := proto.Marshal(&protocol.PTYResize{
		ExecId: "exec-1",
		Size:   &protocol.TerminalSize{Rows: 24, Cols: 80},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	if _, err := d.handlePTYResize(&protocol.Message{Payload: payload}); err == nil {
		t.Fatalf("expected error for non-PTY execution")
	}
}
