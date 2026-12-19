package client

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/aard-fi/bdrun/internal/config"
	"github.com/aard-fi/bdrun/internal/protocol"
	"google.golang.org/protobuf/proto"
)

func TestRunClientHooksSocketTimeout(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	socketPath := filepath.Join(t.TempDir(), "never-created.sock")
	hooks := []config.HookCommand{{
		Command:       "sh",
		Args:          []string{"-c", "sleep 5"},
		Description:   "timeout test",
		CreatesSocket: true,
		SocketTimeout: 200 * time.Millisecond,
	}}

	start := time.Now()
	_, _, err := runClientHooks(hooks, socketPath)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("Expected timeout error")
	}
	if elapsed > 2*time.Second {
		t.Errorf("Hook timeout took too long: %v", elapsed)
	}

	// Timeout cleanup should remove PID tracking files.
	entries, err := os.ReadDir(filepath.Join(home, ".bdrun", "hooks"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("Failed to read hook tracking dir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("Expected no tracking files after timeout, found %d", len(entries))
	}
}

func waitForPIDGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("process %d is still running", pid)
}

func readPIDFile(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil && strings.TrimSpace(string(data)) != "" {
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err == nil {
				return pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("PID file %s was not written", path)
	return 0
}

func TestRunClientHooksCleansEarlierHooksOnFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	dir := t.TempDir()
	socketPath := filepath.Join(dir, "hook.sock")
	pidFile := filepath.Join(dir, "hook.pid")

	hooks := []config.HookCommand{
		{
			Command:       "sh",
			Args:          []string{"-c", `echo $$ > "$1"; touch "$2"; exec sleep 60`, "sh", pidFile, socketPath},
			Description:   "socket hook",
			CreatesSocket: true,
			SocketTimeout: 2 * time.Second,
			CleanupOnExit: true,
		},
		{
			Command:     "sh",
			Args:        []string{"-c", "exit 1"},
			Description: "failing hook",
		},
	}

	_, _, err := runClientHooks(hooks, socketPath)
	if err == nil {
		t.Fatal("expected failure from second hook")
	}

	pid := readPIDFile(t, pidFile)
	waitForPIDGone(t, pid)

	entries, err := os.ReadDir(filepath.Join(home, ".bdrun", "hooks"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read hook tracking dir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("expected tracking files to be cleaned, found %d", len(entries))
	}
}

func TestNewClientCleansHooksWhenDialFails(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	dir := t.TempDir()
	socketPath := filepath.Join(dir, "not-a-real.sock")
	pidFile := filepath.Join(dir, "hook.pid")

	cfg := &config.ClientConfig{
		Transport: config.TransportConfig{
			Type:    "socket",
			Address: socketPath,
		},
		Hooks: config.HooksConfig{
			PreStart: []config.HookCommand{{
				Command:       "sh",
				Args:          []string{"-c", `echo $$ > "$1"; touch "$2"; exec sleep 60`, "sh", pidFile, socketPath},
				Description:   "socket hook",
				CreatesSocket: true,
				SocketTimeout: 2 * time.Second,
				CleanupOnExit: false,
			}},
		},
	}

	if _, err := NewClient(context.Background(), cfg); err == nil {
		t.Fatal("expected dial failure")
	}

	pid := readPIDFile(t, pidFile)
	waitForPIDGone(t, pid)

	if _, err := os.Stat(socketPath); !os.IsNotExist(err) {
		t.Errorf("expected hook socket path to be removed, stat err: %v", err)
	}
}

func TestCleanupTrackedHookRefusesReusedPID(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	socketPath := filepath.Join(t.TempDir(), "stale.sock")
	if err := os.WriteFile(socketPath, nil, 0600); err != nil {
		t.Fatalf("write socket placeholder: %v", err)
	}

	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	dir, err := getPIDTrackingDir()
	if err != nil {
		t.Fatalf("get tracking dir: %v", err)
	}
	hash := socketHash(socketPath)
	if err := os.WriteFile(filepath.Join(dir, hash+".pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0600); err != nil {
		t.Fatalf("write pid file: %v", err)
	}
	info := "socket=" + socketPath + "\ndescription=stale\nstarted=Thu Jan  1 00:00:00 1970\npgid=" + strconv.Itoa(cmd.Process.Pid) + "\n"
	if err := os.WriteFile(filepath.Join(dir, hash+".info"), []byte(info), 0600); err != nil {
		t.Fatalf("write info file: %v", err)
	}

	if err := cleanupTrackedHook(socketPath); err == nil {
		t.Fatal("expected cleanup to refuse mismatched process identity")
	}
	if err := syscall.Kill(cmd.Process.Pid, 0); err != nil {
		t.Fatalf("child process was signalled despite identity mismatch: %v", err)
	}
	if _, err := os.Stat(socketPath); err != nil {
		t.Errorf("socket placeholder should not be removed on identity mismatch: %v", err)
	}
}

func shortClientTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "bdrun-client-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestRunClientHooksReplacesStaleSocket(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	dir := shortClientTempDir(t)
	socketPath := filepath.Join(dir, "stale.sock")
	marker := filepath.Join(dir, "ran")

	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketPath, Net: "unix"})
	if err != nil {
		t.Fatalf("net.ListenUnix: %v", err)
	}
	ln.SetUnlinkOnClose(false)
	if err := ln.Close(); err != nil {
		t.Fatalf("close stale listener: %v", err)
	}

	hooks := []config.HookCommand{{
		Command:       "sh",
		Args:          []string{"-c", `echo ran > "$1"; touch "$2"; exec sleep 60`, "sh", marker, socketPath},
		Description:   "replace stale socket",
		CreatesSocket: true,
		SocketTimeout: 2 * time.Second,
		CleanupOnExit: true,
	}}

	cleanupList, started, err := runClientHooks(hooks, socketPath)
	if err != nil {
		t.Fatalf("runClientHooks failed: %v", err)
	}
	defer cleanupHookList(started)
	if len(cleanupList) != 1 {
		t.Fatalf("expected cleanup entry for started hook, got %d", len(cleanupList))
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("hook did not run after stale socket was removed: %v", err)
	}
}

func TestRunClientHooksSkipsLiveSocket(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	dir := shortClientTempDir(t)
	socketPath := filepath.Join(dir, "live.sock")
	marker := filepath.Join(dir, "ran")

	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketPath, Net: "unix"})
	if err != nil {
		t.Fatalf("net.ListenUnix: %v", err)
	}
	defer ln.Close()

	hooks := []config.HookCommand{{
		Command:       "sh",
		Args:          []string{"-c", `echo ran > "$1"; sleep 60`, "sh", marker},
		Description:   "should be skipped",
		CreatesSocket: true,
		SocketTimeout: 2 * time.Second,
		CleanupOnExit: true,
	}}

	cleanupList, _, err := runClientHooks(hooks, socketPath)
	if err != nil {
		t.Fatalf("runClientHooks failed: %v", err)
	}
	if len(cleanupList) != 0 {
		t.Fatalf("expected no cleanup entry for skipped hook, got %d", len(cleanupList))
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("socket-creating hook should have been skipped, marker stat err: %v", err)
	}
}

type recordingTransport struct {
	sent chan *protocol.Message
}

func (t *recordingTransport) Send(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var msg protocol.Message
	if err := proto.Unmarshal(data, &msg); err != nil {
		return err
	}
	t.sent <- &msg
	return nil
}

func (t *recordingTransport) Receive(ctx context.Context) ([]byte, error) {
	return nil, errors.New("not implemented")
}
func (t *recordingTransport) Close() error       { return nil }
func (t *recordingTransport) LocalAddr() string  { return "" }
func (t *recordingTransport) RemoteAddr() string { return "" }

func nextStdinMessage(t *testing.T, sent <-chan *protocol.Message) (string, []byte) {
	t.Helper()
	select {
	case msg := <-sent:
		if msg.Type != protocol.MessageType_STDIN_DATA {
			t.Fatalf("expected STDIN_DATA, got %v", msg.Type)
		}
		var data protocol.StreamData
		if err := proto.Unmarshal(msg.Payload, &data); err != nil {
			t.Fatalf("unmarshal StreamData: %v", err)
		}
		return data.ExecId, data.Data
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for stdin message")
		return "", nil
	}
}

func TestForwardStdinDoesNotLeakReaderOrSendStaleExecID(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	defer pr.Close()

	trans := &recordingTransport{sent: make(chan *protocol.Message, 8)}
	c := &Client{
		ctx:         context.Background(),
		transport:   trans,
		stdinReader: pr,
		stdinEvents: make(chan stdinRead),
		stdinStop:   make(chan struct{}),
	}

	ctx1, cancel1 := context.WithCancel(c.ctx)
	done1 := make(chan struct{})
	go func() {
		defer close(done1)
		c.forwardStdin(ctx1, "exec-1")
	}()

	if _, err := pw.Write([]byte("one")); err != nil {
		t.Fatalf("write first input: %v", err)
	}
	if execID, data := nextStdinMessage(t, trans.sent); execID != "exec-1" || string(data) != "one" {
		t.Fatalf("got %q/%q, want exec-1/one", execID, data)
	}

	cancel1()
	select {
	case <-done1:
	case <-time.After(time.Second):
		t.Fatal("first stdin forwarder did not stop after cancellation")
	}

	if _, err := pw.Write([]byte("two")); err != nil {
		t.Fatalf("write second input: %v", err)
	}

	ctx2, cancel2 := context.WithCancel(c.ctx)
	defer cancel2()
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		c.forwardStdin(ctx2, "exec-2")
	}()
	if execID, data := nextStdinMessage(t, trans.sent); execID != "exec-2" || string(data) != "two" {
		t.Fatalf("got %q/%q, want exec-2/two", execID, data)
	}

	cancel2()
	select {
	case <-done2:
	case <-time.After(time.Second):
		t.Fatal("second stdin forwarder did not stop after cancellation")
	}
	select {
	case msg := <-trans.sent:
		t.Fatalf("unexpected stale stdin message after cancellation: %v", msg.Type)
	default:
	}
}

func TestClientConnectionIDsAreUnique(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 100; i++ {
		id := generateConnectionID()
		if id == "" {
			t.Fatal("empty connection ID")
		}
		if seen[id] {
			t.Fatalf("duplicate connection ID %q", id)
		}
		seen[id] = true
	}

	c1 := &Client{}
	c2 := &Client{}
	id1 := c1.connID()
	if id1 == "" || c1.connID() != id1 {
		t.Fatal("client connection ID is empty or not stable")
	}
	if id2 := c2.connID(); id2 == "" || id2 == id1 {
		t.Fatalf("client connection IDs not unique: %q %q", id1, id2)
	}
}
