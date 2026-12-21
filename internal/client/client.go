package client

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"golang.org/x/term"
	"google.golang.org/protobuf/proto"

	"github.com/aard-fi/bdrun/internal/config"
	"github.com/aard-fi/bdrun/internal/protocol"
	"github.com/aard-fi/bdrun/internal/transport"
)

// stdinRead is one result from the shared stdin reader goroutine.
type stdinRead struct {
	data []byte
	err  error
}

// Client represents the container-side client
type Client struct {
	config       *config.ClientConfig
	transport    transport.Transport
	ctx          context.Context
	cancel       context.CancelFunc
	mu           sync.Mutex
	sendMu       sync.Mutex
	sequence     uint64
	recvSequence uint64
	connectionID string
	cleanupHooks []string // Socket paths to cleanup on exit

	stdinReader io.Reader
	stdinOnce   sync.Once
	stdinEvents chan stdinRead
	stdinStop   chan struct{}
	stdinStopMu sync.Once
}

// NewClient creates a new client instance
func NewClient(ctx context.Context, cfg *config.ClientConfig) (*Client, error) {
	if err := config.ValidateClientConfigFeatures(cfg); err != nil {
		return nil, err
	}

	// Run pre-start hooks (e.g., start socat proxy)
	var cleanupHooks []string
	var startedHooks []string
	if len(cfg.Hooks.PreStart) > 0 {
		hooks, started, err := runClientHooks(cfg.Hooks.PreStart, cfg.Transport.Address)
		if err != nil {
			return nil, fmt.Errorf("client pre-start hooks failed: %w", err)
		}
		cleanupHooks = hooks
		startedHooks = started
	}

	// Get transport factory
	factory, err := transport.Get(cfg.Transport.Type)
	if err != nil {
		cleanupHookList(startedHooks)
		return nil, fmt.Errorf("failed to get transport factory: %w", err)
	}

	// Create dialer
	dialer, err := factory.CreateDialer(cfg.Transport.Options)
	if err != nil {
		cleanupHookList(startedHooks)
		return nil, fmt.Errorf("failed to create dialer: %w", err)
	}

	// Connect to daemon
	trans, err := dialer.Dial(ctx, cfg.Transport.Address)
	if err != nil {
		cleanupHookList(startedHooks)
		return nil, fmt.Errorf("failed to connect to daemon: %w", err)
	}

	clientCtx, cancel := context.WithCancel(ctx)

	return &Client{
		config:       cfg,
		transport:    trans,
		ctx:          clientCtx,
		cancel:       cancel,
		sequence:     0,
		recvSequence: 0,
		connectionID: generateConnectionID(),
		cleanupHooks: cleanupHooks,
		stdinReader:  os.Stdin,
		stdinEvents:  make(chan stdinRead),
		stdinStop:    make(chan struct{}),
	}, nil
}

// ListCommands asks the daemon for its configured command rules.
func (c *Client) ListCommands() ([]*protocol.CommandRuleInfo, error) {
	reqData, err := proto.Marshal(&protocol.ListCommandsRequest{})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal list commands request: %w", err)
	}

	msg := &protocol.Message{
		ConnectionId: c.connID(),
		Type:         protocol.MessageType_LIST_COMMANDS_REQUEST,
		Payload:      reqData,
	}
	if err := c.sendMessage(msg); err != nil {
		return nil, fmt.Errorf("failed to send list commands request: %w", err)
	}

	respMsg, err := c.receiveMessage()
	if err != nil {
		return nil, fmt.Errorf("failed to receive list commands response: %w", err)
	}
	if respMsg.Type == protocol.MessageType_ERROR {
		var errProto protocol.Error
		if err := proto.Unmarshal(respMsg.Payload, &errProto); err != nil {
			return nil, fmt.Errorf("received error but failed to unmarshal: %w", err)
		}
		return nil, fmt.Errorf("daemon error: %s", errProto.Message)
	}
	if respMsg.Type != protocol.MessageType_LIST_COMMANDS_RESPONSE {
		return nil, fmt.Errorf("unexpected response type: %v", respMsg.Type)
	}

	var resp protocol.ListCommandsResponse
	if err := proto.Unmarshal(respMsg.Payload, &resp); err != nil {
		return nil, fmt.Errorf("failed to unmarshal list commands response: %w", err)
	}
	return resp.GetCommands(), nil
}

// ExecuteCommand executes a command on the daemon
func (c *Client) ExecuteCommand(cmd string, args []string) (int, error) {
	// Detect if we're running in a terminal
	isTerminal := term.IsTerminal(int(os.Stdin.Fd()))

	// Get terminal size if in terminal
	var termSize *protocol.TerminalSize
	if isTerminal {
		width, height, err := term.GetSize(int(os.Stdin.Fd()))
		if err == nil {
			termSize = &protocol.TerminalSize{
				Rows: uint32(height),
				Cols: uint32(width),
			}
		}
	}

	// Build command request
	req := &protocol.CommandRequest{
		Command:     cmd,
		Args:        args,
		Env:         make(map[string]string),
		AllocatePty: isTerminal,
		PtySize:     termSize,
	}

	// Add environment variables (selective)
	for _, key := range []string{"PATH", "HOME", "USER", "TERM"} {
		if val := os.Getenv(key); val != "" {
			req.Env[key] = val
		}
	}

	// Marshal request
	reqData, err := proto.Marshal(req)
	if err != nil {
		return -1, fmt.Errorf("failed to marshal request: %w", err)
	}

	// Create message
	msg := &protocol.Message{
		ConnectionId: c.connID(),
		Type:         protocol.MessageType_COMMAND_REQUEST,
		Payload:      reqData,
	}

	// Send request
	if err := c.sendMessage(msg); err != nil {
		return -1, fmt.Errorf("failed to send request: %w", err)
	}

	// Receive response
	respMsg, err := c.receiveMessage()
	if err != nil {
		return -1, fmt.Errorf("failed to receive response: %w", err)
	}

	if respMsg.Type == protocol.MessageType_ERROR {
		var errProto protocol.Error
		if err := proto.Unmarshal(respMsg.Payload, &errProto); err != nil {
			return -1, fmt.Errorf("received error but failed to unmarshal: %w", err)
		}
		return -1, fmt.Errorf("daemon error: %s", errProto.Message)
	}

	if respMsg.Type != protocol.MessageType_COMMAND_RESPONSE {
		return -1, fmt.Errorf("unexpected response type: %v", respMsg.Type)
	}

	var resp protocol.CommandResponse
	if err := proto.Unmarshal(respMsg.Payload, &resp); err != nil {
		return -1, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	if !resp.Success {
		return -1, fmt.Errorf("command failed: %s", resp.ErrorMessage)
	}

	// Set up terminal if needed
	var oldState *term.State
	if isTerminal {
		// Put terminal in raw mode
		oldState, err = term.MakeRaw(int(os.Stdin.Fd()))
		if err != nil {
			slog.Warn("Failed to set raw mode", "error", err)
		}
		defer func() {
			if oldState != nil {
				term.Restore(int(os.Stdin.Fd()), oldState)
			}
		}()
	}

	// Create context for stdin forwarder and terminal resize forwarder
	stdinCtx, stdinCancel := context.WithCancel(c.ctx)
	defer stdinCancel()

	// Start terminal resize forwarder when running in a terminal
	if isTerminal {
		winchCh := make(chan os.Signal, 1)
		signal.Notify(winchCh, syscall.SIGWINCH)
		defer signal.Stop(winchCh)
		go func() {
			for {
				select {
				case <-stdinCtx.Done():
					return
				case <-winchCh:
					cols, rows, err := term.GetSize(int(os.Stdin.Fd()))
					if err != nil {
						continue
					}
					resizeProto := &protocol.PTYResize{
						ExecId: resp.ExecId,
						Size: &protocol.TerminalSize{
							Rows: uint32(rows),
							Cols: uint32(cols),
						},
					}
					payload, err := proto.Marshal(resizeProto)
					if err != nil {
						continue
					}
					msg := &protocol.Message{
						ConnectionId: c.connID(),
						Type:         protocol.MessageType_PTY_RESIZE,
						Payload:      payload,
					}
					if err := c.sendMessageCtx(stdinCtx, msg); err != nil {
						return
					}
				}
			}
		}()
	}

	// Start shared stdin reader and per-command forwarder
	c.startStdinPump()
	stdinDone := make(chan struct{})
	go func() {
		defer close(stdinDone)
		c.forwardStdin(stdinCtx, resp.ExecId)
	}()

	// Handle output and wait for exit
	exitCode, err := c.handleOutput(resp.ExecId)

	// Cancel stdin forwarder and give it a moment to clean up
	stdinCancel()

	// Don't block forever waiting for stdin - use a timeout
	select {
	case <-stdinDone:
		// Stdin forwarder finished cleanly
	case <-time.After(100 * time.Millisecond):
		// Stdin forwarder didn't finish in time (e.g. a blocked send)
	}

	return exitCode, err
}

// startStdinPump starts a single shared goroutine reading local stdin. Keeping
// one reader per client avoids accumulating blocked os.Stdin.Read goroutines
// across sequential ExecuteCommand calls; forwardStdin only sends data using
// the current command context and exec ID.
func (c *Client) startStdinPump() {
	reader := c.stdinReader
	if reader == nil {
		reader = os.Stdin
	}

	c.stdinOnce.Do(func() {
		if c.stdinEvents == nil {
			c.stdinEvents = make(chan stdinRead)
		}
		if c.stdinStop == nil {
			c.stdinStop = make(chan struct{})
		}
		go func() {
			buf := make([]byte, 32*1024)
			for {
				n, err := reader.Read(buf)
				if n > 0 || err != nil {
					ev := stdinRead{err: err}
					if n > 0 {
						ev.data = append([]byte(nil), buf[:n]...)
					}
					select {
					case c.stdinEvents <- ev:
					case <-c.stdinStop:
						return
					}
				}
				if err != nil {
					return
				}
			}
		}()
	})
}

// forwardStdin forwards local stdin events to the current remote command.
func (c *Client) forwardStdin(ctx context.Context, execID string) {
	c.startStdinPump()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-c.stdinEvents:
			if len(ev.data) > 0 {
				stdinData := &protocol.StreamData{
					ExecId: execID,
					Stream: protocol.StreamType_STREAM_STDIN,
					Data:   ev.data,
				}
				payload, _ := proto.Marshal(stdinData)
				msg := &protocol.Message{
					ConnectionId: c.connID(),
					Type:         protocol.MessageType_STDIN_DATA,
					Payload:      payload,
				}
				if err := c.sendMessageCtx(ctx, msg); err != nil {
					if ctx.Err() == nil {
						slog.Warn("Failed to send stdin", "error", err)
					}
					return
				}
			}

			if ev.err != nil {
				if ev.err == io.EOF {
					stdinData := &protocol.StreamData{
						ExecId: execID,
						Stream: protocol.StreamType_STREAM_STDIN,
						Eof:    true,
					}
					payload, _ := proto.Marshal(stdinData)
					msg := &protocol.Message{
						ConnectionId: c.connID(),
						Type:         protocol.MessageType_STDIN_DATA,
						Payload:      payload,
					}
					if err := c.sendMessageCtx(ctx, msg); err != nil && ctx.Err() == nil {
						slog.Warn("Failed to send stdin EOF", "error", err)
					}
				}
				return
			}
		}
	}
}

// handleOutput handles stdout/stderr and waits for exit code
func (c *Client) handleOutput(execID string) (int, error) {
	for {
		msg, err := c.receiveMessage()
		if err != nil {
			return -1, fmt.Errorf("failed to receive message: %w", err)
		}

		switch msg.Type {
		case protocol.MessageType_STDOUT_DATA:
			var streamData protocol.StreamData
			if err := proto.Unmarshal(msg.Payload, &streamData); err != nil {
				continue
			}
			if len(streamData.Data) > 0 {
				os.Stdout.Write(streamData.Data)
			}

		case protocol.MessageType_STDERR_DATA:
			var streamData protocol.StreamData
			if err := proto.Unmarshal(msg.Payload, &streamData); err != nil {
				continue
			}
			if len(streamData.Data) > 0 {
				os.Stderr.Write(streamData.Data)
			}

		case protocol.MessageType_EXIT_CODE:
			var exitCode protocol.ExitCode
			if err := proto.Unmarshal(msg.Payload, &exitCode); err != nil {
				return -1, fmt.Errorf("failed to unmarshal exit code: %w", err)
			}
			return int(exitCode.Code), nil

		case protocol.MessageType_ERROR:
			var errProto protocol.Error
			if err := proto.Unmarshal(msg.Payload, &errProto); err != nil {
				return -1, fmt.Errorf("received error: unknown")
			}
			return -1, fmt.Errorf("daemon error: %s", errProto.Message)
		}
	}
}

// sendMessage sends a protocol message using the client context
func (c *Client) sendMessage(msg *protocol.Message) error {
	return c.sendMessageCtx(c.ctx, msg)
}

// sendMessageCtx assigns the next per-connection sequence number under sendMu
// and writes the frame. Sequence numbers are assigned here rather than by
// callers so concurrent senders (stdin, resize, commands) cannot reorder them.
func (c *Client) sendMessageCtx(ctx context.Context, msg *protocol.Message) error {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	prev := msg.Sequence
	next := c.sequence + 1
	msg.Sequence = next
	data, err := proto.Marshal(msg)
	if err != nil {
		msg.Sequence = prev
		return fmt.Errorf("failed to marshal message: %w", err)
	}
	if err := ctx.Err(); err != nil {
		msg.Sequence = prev
		return err
	}
	if err := c.transport.Send(ctx, data); err != nil {
		msg.Sequence = prev
		return err
	}
	c.sequence = next
	return nil
}

// receiveMessage receives and validates a protocol message. Daemon messages
// are expected to carry consecutive sequence numbers starting at 1.
func (c *Client) receiveMessage() (*protocol.Message, error) {
	data, err := c.transport.Receive(c.ctx)
	if err != nil {
		return nil, err
	}

	var msg protocol.Message
	if err := proto.Unmarshal(data, &msg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal message: %w", err)
	}

	c.mu.Lock()
	// Older daemons do not assign response sequence numbers and always send
	// Sequence 0. Accept that form until the first sequenced response arrives,
	// so a newly built client keeps working against a host daemon that has not
	// been upgraded yet.
	if msg.Sequence == 0 && c.recvSequence == 0 {
		c.mu.Unlock()
		return &msg, nil
	}
	expected := c.recvSequence + 1
	if msg.Sequence != expected {
		c.mu.Unlock()
		return nil, fmt.Errorf("unexpected message sequence %d (want %d)", msg.Sequence, expected)
	}
	c.recvSequence = msg.Sequence
	c.mu.Unlock()

	return &msg, nil
}

func generateConnectionID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("client-%d-%d", os.Getpid(), time.Now().UnixNano())
	}
	return "client-" + hex.EncodeToString(buf)
}

func (c *Client) connID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.connectionID == "" {
		c.connectionID = generateConnectionID()
	}
	return c.connectionID
}

// Close closes the client connection
func (c *Client) Close() error {
	c.cancel()
	if c.stdinStop != nil {
		c.stdinStopMu.Do(func() { close(c.stdinStop) })
	}

	// Clean up hooks marked for cleanup on exit
	cleanupHookList(c.cleanupHooks)

	return c.transport.Close()
}

func cleanupHookList(socketPaths []string) {
	for _, socketPath := range socketPaths {
		if err := cleanupTrackedHook(socketPath); err != nil {
			slog.Warn("Failed to cleanup hook", "socket", socketPath, "error", err)
		}
	}
}

// stopHookProcess terminates a started hook process group and waits for it to
// be reaped so timeout and startup-failure paths do not leak children.
func stopHookProcess(cmd *exec.Cmd, done <-chan error) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	select {
	case <-done:
		return
	default:
	}

	pid := cmd.Process.Pid
	kill := func(sig syscall.Signal) {
		if err := syscall.Kill(-pid, sig); err != nil {
			_ = cmd.Process.Kill()
		}
	}

	kill(syscall.SIGTERM)
	select {
	case <-done:
		return
	case <-time.After(time.Second):
	}

	kill(syscall.SIGKILL)
	select {
	case <-done:
	case <-time.After(time.Second):
	}
}

// socketPathLive reports whether path is a socket with a live listener. A
// stale socket (connection refused) or vanished path is removed if necessary
// so a socket-creating hook can start. Non-socket paths are left untouched.
func socketPathLive(path string) (bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return false, fmt.Errorf("refusing to remove non-socket path: %s", path)
	}

	conn, err := net.DialTimeout("unix", path, 200*time.Millisecond)
	if err == nil {
		conn.Close()
		return true, nil
	}
	if !errors.Is(err, syscall.ECONNREFUSED) && !errors.Is(err, syscall.ENOENT) {
		return false, fmt.Errorf("failed to probe existing socket %s: %w", path, err)
	}
	if errors.Is(err, syscall.ENOENT) {
		return false, nil
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return false, fmt.Errorf("failed to remove stale socket %s: %w", path, err)
	}
	return false, nil
}

// runClientHooks runs client-side hooks. It returns the socket paths to clean
// up on normal client exit (cleanup_on_exit true) and all socket paths started
// by this invocation (for cleanup if client initialization fails).
func runClientHooks(hooks []config.HookCommand, socketPath string) ([]string, []string, error) {
	ctx := context.Background()
	var cleanupList []string
	var startedHooks []string

	fail := func(err error) ([]string, []string, error) {
		cleanupHookList(startedHooks)
		return nil, nil, err
	}

	for _, hook := range hooks {
		// If this hook creates the socket, skip it only when a live listener is
		// already present. Stale socket files are removed so the hook can start.
		if hook.CreatesSocket {
			live, err := socketPathLive(socketPath)
			if err != nil {
				return fail(fmt.Errorf("failed to check socket %s: %w", socketPath, err))
			}
			if live {
				slog.Info("Socket already has a live listener, skipping socket-creating hook", "socket", socketPath, "hook", hook.Description)
				continue
			}
		}

		desc := hook.Description
		if desc == "" {
			desc = hook.Command
		}

		slog.Info("Running client pre-start hook", "hook", desc)

		cmd := exec.CommandContext(ctx, hook.Command, hook.Args...)

		// Set working directory
		if hook.WorkingDir != "" {
			cmd.Dir = hook.WorkingDir
		}

		// Set environment
		cmd.Env = os.Environ()

		// Add BDRUN_EXECUTABLE so hooks can access the current binary path
		if exePath, err := os.Executable(); err == nil {
			cmd.Env = append(cmd.Env, "BDRUN_EXECUTABLE="+exePath)
		}

		if len(hook.Env) > 0 {
			cmd.Env = append(cmd.Env, hook.Env...)
		}

		// For socket-creating hooks, run in background and wait for socket
		if hook.CreatesSocket {
			// Redirect output
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr

			// Set process group
			cmd.SysProcAttr = &syscall.SysProcAttr{
				Setpgid: true,
			}

			if err := cmd.Start(); err != nil {
				return fail(fmt.Errorf("failed to start socket-creating hook '%s': %w", desc, err))
			}

			hookDone := make(chan error, 1)
			go func() {
				hookDone <- cmd.Wait()
			}()

			slog.Info("Socket-creating hook started", "pid", cmd.Process.Pid, "hook", desc)
			slog.Info("Waiting for socket to be created", "socket", socketPath)

			// Track the PID for later cleanup
			if err := trackSocketHook(socketPath, cmd.Process.Pid, desc); err != nil {
				stopHookProcess(cmd, hookDone)
				_ = cleanupTrackedHook(socketPath)
				return fail(fmt.Errorf("failed to track socket-creating hook '%s': %w", desc, err))
			}
			startedHooks = append(startedHooks, socketPath)

			// Wait for socket to appear (configurable timeout, default 10s)
			timeout := hook.SocketTimeout
			if timeout <= 0 {
				timeout = 10 * time.Second
			}
			deadline := time.Now().Add(timeout)
			for {
				if _, err := os.Stat(socketPath); err == nil {
					slog.Info("Socket created successfully", "socket", socketPath)

					// Add to cleanup list if cleanup_on_exit is true
					if hook.CleanupOnExit {
						cleanupList = append(cleanupList, socketPath)
					}

					// Continue to next hook (don't return - there may be more hooks)
					break
				}
				if time.Now().After(deadline) {
					// Timeout waiting for socket; kill the hook process group and wait.
					stopHookProcess(cmd, hookDone)
					_ = cleanupTrackedHook(socketPath)
					return fail(fmt.Errorf("timeout waiting for socket %s from hook '%s'", socketPath, desc))
				}
				select {
				case waitErr := <-hookDone:
					_ = cleanupTrackedHook(socketPath)
					return fail(fmt.Errorf("hook '%s' exited before creating socket %s: %v", desc, socketPath, waitErr))
				default:
				}
				time.Sleep(100 * time.Millisecond)
			}
		} else {
			// Non-socket-creating hook: run synchronously
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr

			if err := cmd.Run(); err != nil {
				return fail(fmt.Errorf("hook '%s' failed: %w", desc, err))
			}

			slog.Info("Client pre-start hook completed", "hook", desc)
		}
	}

	return cleanupList, startedHooks, nil
}
