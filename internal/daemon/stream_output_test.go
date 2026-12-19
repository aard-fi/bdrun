package daemon

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/aard-fi/bdrun/internal/protocol"
)

func TestStreamOutputSendsAllDataAndEOFsBeforeExit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sessionCtx, sessionCancel := context.WithCancel(ctx)
	defer sessionCancel()
	session := &Session{
		ConnectionID: "stream-test",
		ctx:          sessionCtx,
		cancel:       sessionCancel,
		SendCh:       make(chan *protocol.Message, 100),
	}

	d := &Daemon{
		ctx:        ctx,
		executions: make(map[string]*CommandExecution),
	}

	// Output enough data to exercise multiple reads and both streams.
	payload := strings.Repeat("x", 40*1024)
	exec, err := NewCommandExecution(sessionCtx, "stream-exec", "sh", []string{"-c", "printf '%s' '" + payload + "'; printf 'trailing-stderr' >&2"}, nil, "", false, nil, 0)
	if err != nil {
		t.Fatalf("NewCommandExecution failed: %v", err)
	}
	d.executions[exec.ExecID] = exec

	d.streamOutput(session, exec)

	var stdoutData, stderrData string
	stdoutEOF := false
	stderrEOF := false
	exitSeen := false
	for {
		select {
		case msg := <-session.SendCh:
			switch msg.Type {
			case protocol.MessageType_STDOUT_DATA:
				var sd protocol.StreamData
				if err := proto.Unmarshal(msg.Payload, &sd); err != nil {
					t.Fatalf("unmarshal stdout: %v", err)
				}
				if sd.Eof {
					stdoutEOF = true
				} else {
					stdoutData += string(sd.Data)
				}
			case protocol.MessageType_STDERR_DATA:
				var sd protocol.StreamData
				if err := proto.Unmarshal(msg.Payload, &sd); err != nil {
					t.Fatalf("unmarshal stderr: %v", err)
				}
				if sd.Eof {
					stderrEOF = true
				} else {
					stderrData += string(sd.Data)
				}
			case protocol.MessageType_EXIT_CODE:
				if !stdoutEOF || !stderrEOF || stdoutData != payload || stderrData != "trailing-stderr" {
					t.Fatalf("EXIT_CODE received before all output/EOFs: stdoutEOF=%v stderrEOF=%v stdoutLen=%d stderr=%q",
						stdoutEOF, stderrEOF, len(stdoutData), stderrData)
				}
				exitSeen = true
			}
		default:
			if exitSeen {
				return
			}
			t.Fatalf("streamOutput returned without sending EXIT_CODE")
		}
		if exitSeen {
			return
		}
	}
}
