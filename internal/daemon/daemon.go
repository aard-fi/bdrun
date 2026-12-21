package daemon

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
	"sync"

	"google.golang.org/protobuf/proto"

	"github.com/aard-fi/bdrun/internal/config"
	"github.com/aard-fi/bdrun/internal/protocol"
	"github.com/aard-fi/bdrun/internal/transport"
	"github.com/aard-fi/bdrun/internal/transport/socket"
)

// Session represents a client connection session
type Session struct {
	ConnectionID string
	Transport    transport.Transport
	SendCh       chan *protocol.Message
	ctx          context.Context
	cancel       context.CancelFunc
	sendSequence uint64
	recvSequence uint64
}

// Daemon represents the host-side daemon
type Daemon struct {
	config      *config.DaemonConfig
	validator   *CommandValidator
	listener    transport.Listener
	hookManager *HookManager
	sessions    map[string]*Session
	sessionMu   sync.RWMutex
	executions  map[string]*CommandExecution
	execMu      sync.RWMutex
	ctx         context.Context
	cancel      context.CancelFunc

	connMu       sync.Mutex
	connections  map[*Session]struct{}
	shuttingDown bool
}

// NewDaemon creates a new daemon instance
func NewDaemon(ctx context.Context, cfg *config.DaemonConfig) (*Daemon, error) {
	if err := config.ValidateDaemonConfigFeatures(cfg); err != nil {
		return nil, err
	}

	daemonCtx, cancel := context.WithCancel(ctx)

	// Create hook manager
	hookManager := NewHookManager(daemonCtx)

	// Run pre-start hooks (before creating listener)
	if len(cfg.Hooks.PreStart) > 0 {
		slog.Info("Running pre-start hooks", "count", len(cfg.Hooks.PreStart))
		if err := hookManager.RunPreStartHooks(cfg.Hooks.PreStart); err != nil {
			cancel()
			return nil, fmt.Errorf("pre-start hooks failed: %w", err)
		}
	}

	// Create validator
	validator, err := NewCommandValidator(cfg.Execution.AllowedCommands)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("failed to create validator: %w", err)
	}

	// Get transport factory
	factory, err := transport.Get(cfg.Transport.Type)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("failed to get transport factory: %w", err)
	}

	// Create listener config
	listenerConfig := map[string]interface{}{
		"address": cfg.Transport.Address,
	}
	// Add socket permissions if configured
	if cfg.Security.SocketPermissions.RequiredMode != 0 {
		listenerConfig["permissions"] = cfg.Security.SocketPermissions.RequiredMode
	}
	// Merge transport-specific options
	for k, v := range cfg.Transport.Options {
		listenerConfig[k] = v
	}

	// Create listener
	listener, err := factory.CreateListener(listenerConfig)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("failed to create listener: %w", err)
	}

	// Verify socket permissions after creating the listener so the configured
	// required_mode is actually enforced (or warned about when warn_only is set).
	network := "unix"
	if v, ok := cfg.Transport.Options["network"].(string); ok && v != "" {
		network = v
	}
	if cfg.Transport.Type == "socket" && network == "unix" && cfg.Security.SocketPermissions.RequiredMode != 0 {
		if err := socket.CheckSocketPermissions(cfg.Transport.Address, cfg.Security.SocketPermissions.RequiredMode); err != nil {
			if cfg.Security.SocketPermissions.WarnOnly {
				slog.Warn("Socket permission warning", "error", err)
			} else {
				listener.Close()
				cancel()
				return nil, fmt.Errorf("socket permission check failed: %w", err)
			}
		}
	}

	// Run post-start hooks (after listener is created)
	if len(cfg.Hooks.PostStart) > 0 {
		slog.Info("Running post-start hooks", "count", len(cfg.Hooks.PostStart))
		if err := hookManager.RunPostStartHooks(cfg.Hooks.PostStart); err != nil {
			listener.Close()
			cancel()
			return nil, fmt.Errorf("post-start hooks failed: %w", err)
		}
	}

	return &Daemon{
		config:      cfg,
		validator:   validator,
		listener:    listener,
		hookManager: hookManager,
		sessions:    make(map[string]*Session),
		executions:  make(map[string]*CommandExecution),
		connections: make(map[*Session]struct{}),
		ctx:         daemonCtx,
		cancel:      cancel,
	}, nil
}

// Run starts the daemon and accepts connections
func (d *Daemon) Run() error {
	slog.Info("Daemon listening", "address", d.listener.Addr())

	// Monitor hook process exits in background
	go func() {
		select {
		case <-d.hookManager.ShutdownSignal():
			slog.Info("Hook manager signaled shutdown")
			d.Shutdown()
		case <-d.ctx.Done():
		}
	}()

	for {
		select {
		case <-d.ctx.Done():
			return nil
		default:
		}

		// Accept connection
		trans, err := d.listener.Accept(d.ctx)
		if err != nil {
			if d.ctx.Err() != nil {
				return nil
			}
			slog.Error("Failed to accept connection", "error", err)
			continue
		}

		if d.ctx.Err() != nil {
			trans.Close()
			return nil
		}
		// Handle connection in goroutine
		go d.handleConnection(trans)
	}
}

// isNormalDisconnect reports whether a receive error just means the client
// went away (EOF, closed connection, or session cancellation).
func isNormalDisconnect(err error, sessionCtx context.Context) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	return sessionCtx != nil && sessionCtx.Err() != nil
}

// trackConnection registers a session so Shutdown can close its transport and
// unblock a pending Receive. It returns false if shutdown has already begun.
func (d *Daemon) trackConnection(session *Session) bool {
	d.connMu.Lock()
	defer d.connMu.Unlock()
	if d.shuttingDown {
		return false
	}
	if d.connections == nil {
		d.connections = make(map[*Session]struct{})
	}
	d.connections[session] = struct{}{}
	return true
}

func (d *Daemon) untrackConnection(session *Session) {
	d.connMu.Lock()
	delete(d.connections, session)
	d.connMu.Unlock()
}

// closeConnections marks the daemon as shutting down and closes every active
// session transport so blocked reads return even if a transport ignores
// context cancellation.
func (d *Daemon) closeConnections() {
	d.connMu.Lock()
	d.shuttingDown = true
	sessions := make([]*Session, 0, len(d.connections))
	for session := range d.connections {
		sessions = append(sessions, session)
	}
	d.connMu.Unlock()

	for _, session := range sessions {
		session.cancel()
		_ = session.Transport.Close()
	}
}

// handleConnection handles a single client connection
func (d *Daemon) handleConnection(trans transport.Transport) {
	slog.Debug("New connection", "remote", trans.RemoteAddr())

	// Create session
	sessionCtx, sessionCancel := context.WithCancel(d.ctx)
	session := &Session{
		Transport: trans,
		SendCh:    make(chan *protocol.Message, 100),
		ctx:       sessionCtx,
		cancel:    sessionCancel,
	}
	if !d.trackConnection(session) {
		sessionCancel()
		_ = trans.Close()
		return
	}
	defer func() {
		d.untrackConnection(session)
		_ = trans.Close()
	}()

	// Start sender goroutine
	senderDone := make(chan struct{})
	go func() {
		defer close(senderDone)
		d.sessionSender(session)
	}()

	// Receive loop
	for {
		select {
		case <-session.ctx.Done():
			session.cancel()
			<-senderDone
			d.cleanupSession(session)
			return
		default:
		}

		// Receive message using the session context so a single session's
		// disconnect or cancellation does not depend on daemon-wide state.
		data, err := trans.Receive(session.ctx)
		if err != nil {
			if isNormalDisconnect(err, session.ctx) {
				slog.Debug("Client disconnected", "remote", trans.RemoteAddr(), "error", err)
			} else {
				slog.Error("Failed to receive message", "error", err)
			}
			session.cancel()
			<-senderDone
			d.cleanupSession(session)
			return
		}

		// Parse message
		var msg protocol.Message
		if err := proto.Unmarshal(data, &msg); err != nil {
			slog.Error("Failed to unmarshal message", "error", err)
			continue
		}

		if err := session.validateIncomingSequence(&msg); err != nil {
			slog.Error("Protocol sequence error", "error", err)
			session.cancel()
			<-senderDone
			d.cleanupSession(session)
			return
		}

		// Register session using the client-supplied ID from the first message,
		// falling back to a server-generated ID when it is empty or already in use.
		if session.ConnectionID == "" {
			d.registerSession(session, msg.ConnectionId)
		}

		// Handle message
		response, err := d.handleMessage(session, &msg)
		if err != nil {
			slog.Error("Failed to handle message", "error", err)
			// Send error response
			errorMsg := d.createErrorMessage(session.ConnectionID, err.Error())
			select {
			case session.SendCh <- errorMsg:
			case <-session.ctx.Done():
				return
			}
			continue
		}

		// Send response if any
		if response != nil {
			select {
			case session.SendCh <- response:
			case <-session.ctx.Done():
				return
			}
		}
	}
}

// validateIncomingSequence checks that a client message carries the next
// sequence number for this connection.
func (s *Session) validateIncomingSequence(msg *protocol.Message) error {
	// Older clients do not assign request sequence numbers and always send
	// Sequence 0. Accept that until the first sequenced request arrives so an
	// upgraded daemon can still talk to box clients that have not been refreshed.
	if msg.Sequence == 0 && s.recvSequence == 0 {
		return nil
	}
	expected := s.recvSequence + 1
	if msg.Sequence != expected {
		return fmt.Errorf("unexpected message sequence %d (want %d)", msg.Sequence, expected)
	}
	s.recvSequence = msg.Sequence
	return nil
}

// sessionSender sends messages from the send channel to the transport and
// assigns consecutive daemon-to-client sequence numbers in wire order.
func (d *Daemon) sessionSender(session *Session) {
	for {
		select {
		case msg, ok := <-session.SendCh:
			if !ok {
				return
			}
			next := session.sendSequence + 1
			msg.Sequence = next
			data, err := proto.Marshal(msg)
			if err != nil {
				slog.Error("Failed to marshal message", "error", err)
				continue
			}
			if err := session.Transport.Send(session.ctx, data); err != nil {
				slog.Error("Failed to send message", "error", err)
				return
			}
			session.sendSequence = next
		case <-session.ctx.Done():
			return
		}
	}
}

// registerSession registers a session under the requested connection ID. Empty
// or duplicate IDs are replaced with a unique server-generated ID so concurrent
// clients cannot overwrite each other's session entries.
func (d *Daemon) registerSession(session *Session, requestedID string) {
	d.sessionMu.Lock()
	id := requestedID
	for id == "" || d.sessions[id] != nil {
		id = "client-" + generateExecID()
	}
	session.ConnectionID = id
	d.sessions[id] = session
	d.sessionMu.Unlock()
	if requestedID != "" && requestedID != id {
		slog.Debug("Session registered", "session", id, "requested", requestedID)
	} else {
		slog.Debug("Session registered", "session", id)
	}
}

// cleanupSession removes session and kills its executions
func (d *Daemon) cleanupSession(session *Session) {
	if session.ConnectionID != "" {
		d.sessionMu.Lock()
		// Only remove the map entry if it still points to this session;
		// another connection may have reused the same client-supplied ID.
		if d.sessions[session.ConnectionID] == session {
			delete(d.sessions, session.ConnectionID)
		}
		d.sessionMu.Unlock()
		slog.Debug("Session cleaned up", "session", session.ConnectionID)
	}

	// Remove and terminate executions owned by this session.
	var owned []*CommandExecution
	d.execMu.Lock()
	for execID, exec := range d.executions {
		if exec.owner == session {
			delete(d.executions, execID)
			owned = append(owned, exec)
		}
	}
	d.execMu.Unlock()

	for _, exec := range owned {
		if err := exec.Kill(); err != nil {
			slog.Error("Failed to kill execution for session", "exec", exec.ExecID, "session", session.ConnectionID, "error", err)
		}
	}
}

// handleMessage processes a protocol message
func (d *Daemon) handleMessage(session *Session, msg *protocol.Message) (*protocol.Message, error) {
	switch msg.Type {
	case protocol.MessageType_COMMAND_REQUEST:
		return d.handleCommandRequest(session, msg)
	case protocol.MessageType_LIST_COMMANDS_REQUEST:
		return d.handleListCommandsRequest()
	case protocol.MessageType_STDIN_DATA:
		return d.handleStdinData(msg)
	case protocol.MessageType_PTY_RESIZE:
		return d.handlePTYResize(msg)
	default:
		return nil, fmt.Errorf("unsupported message type: %v", msg.Type)
	}
}

// handleListCommandsRequest returns the daemon's configured command rules.
// Only metadata is exposed; argument regexes and denied patterns stay private.
func (d *Daemon) handleListCommandsRequest() (*protocol.Message, error) {
	resp := &protocol.ListCommandsResponse{
		Commands: make([]*protocol.CommandRuleInfo, 0, len(d.config.Execution.AllowedCommands)),
	}
	for _, rule := range d.config.Execution.AllowedCommands {
		resp.Commands = append(resp.Commands, &protocol.CommandRuleInfo{
			Command:       rule.Command,
			Regex:         rule.Regex,
			AllowPty:      rule.AllowPTY,
			HasDeniedArgs: len(rule.DeniedArgs) > 0,
		})
	}
	payload, err := proto.Marshal(resp)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal list commands response: %w", err)
	}
	return &protocol.Message{
		Type:    protocol.MessageType_LIST_COMMANDS_RESPONSE,
		Payload: payload,
	}, nil
}

// handleCommandRequest handles a command execution request
func (d *Daemon) handleCommandRequest(session *Session, msg *protocol.Message) (*protocol.Message, error) {
	var req protocol.CommandRequest
	if err := proto.Unmarshal(msg.Payload, &req); err != nil {
		return nil, fmt.Errorf("failed to unmarshal command request: %w", err)
	}

	// Validate PTY request against global PTY configuration.
	if err := validatePTYRequest(d.config.Execution.PTY, req.AllocatePty); err != nil {
		return nil, fmt.Errorf("PTY validation failed: %w", err)
	}

	// Validate command
	if err := d.validator.Validate(req.Command, req.Args, req.AllocatePty); err != nil {
		return nil, fmt.Errorf("command validation failed: %w", err)
	}

	// Validate environment variables
	if err := ValidateEnv(req.Env, d.config.Execution.AllowedEnvVars); err != nil {
		return nil, fmt.Errorf("environment validation failed: %w", err)
	}

	// Generate execution ID
	execID := generateExecID()

	// Prepare environment: filter the daemon environment through the same
	// allowlist so host secrets are not inherited by proxied commands.
	env, err := buildCommandEnv(os.Environ(), req.Env, d.config.Execution.AllowedEnvVars)
	if err != nil {
		return nil, fmt.Errorf("environment validation failed: %w", err)
	}

	// Determine and validate working directory.
	workingDir, err := resolveWorkingDir(d.config.Execution.WorkingDir, req.WorkingDir)
	if err != nil {
		return nil, fmt.Errorf("working directory validation failed: %w", err)
	}

	// Apply PTY defaults (size and terminal type) when allocating a PTY.
	var ptySize *PTYSize
	if req.AllocatePty {
		ptySize = resolvePTYSize(d.config.Execution.PTY, req.PtySize)
		env = applyPTYTermDefault(d.config.Execution.PTY, req.Env, env)
	}

	// Create execution owned by this session so disconnects can terminate it.
	exec, err := NewCommandExecution(session.ctx, execID, req.Command, req.Args, env, workingDir, req.AllocatePty, ptySize, d.config.Execution.Timeout)
	if err != nil {
		return nil, fmt.Errorf("failed to create execution: %w", err)
	}
	exec.owner = session

	// Store execution
	d.execMu.Lock()
	d.executions[execID] = exec
	d.execMu.Unlock()

	// Create response
	resp := &protocol.CommandResponse{
		ExecId:  execID,
		Success: true,
	}
	respData, err := proto.Marshal(resp)
	if err != nil {
		return nil, err
	}
	respMsg := &protocol.Message{
		ConnectionId: session.ConnectionID,
		Type:         protocol.MessageType_COMMAND_RESPONSE,
		Payload:      respData,
	}

	// Queue the response before starting output streaming. streamOutput emits
	// stdout/stderr (including EOF markers) immediately, and the client expects
	// COMMAND_RESPONSE before any stream data on the same connection.
	select {
	case session.SendCh <- respMsg:
	case <-session.ctx.Done():
		return nil, session.ctx.Err()
	}

	// Start output streaming (in background)
	go d.streamOutput(session, exec)

	return nil, nil
}

// handleStdinData handles stdin data for a running command
func (d *Daemon) handleStdinData(msg *protocol.Message) (*protocol.Message, error) {
	var stdinData protocol.StreamData
	if err := proto.Unmarshal(msg.Payload, &stdinData); err != nil {
		return nil, fmt.Errorf("failed to unmarshal stdin data: %w", err)
	}

	// Get execution
	d.execMu.RLock()
	exec, exists := d.executions[stdinData.ExecId]
	d.execMu.RUnlock()

	if !exists {
		return nil, fmt.Errorf("execution not found: %s", stdinData.ExecId)
	}

	// Write to stdin
	if len(stdinData.Data) > 0 {
		if err := exec.WriteStdin(stdinData.Data); err != nil {
			return nil, fmt.Errorf("failed to write stdin: %w", err)
		}
	}

	// Close stdin if EOF
	if stdinData.Eof {
		if !exec.UsesPTY {
			exec.Regular.CloseStdin()
		}
	}

	return nil, nil
}

// handlePTYResize handles PTY resize request
func (d *Daemon) handlePTYResize(msg *protocol.Message) (*protocol.Message, error) {
	var resize protocol.PTYResize
	if err := proto.Unmarshal(msg.Payload, &resize); err != nil {
		return nil, fmt.Errorf("failed to unmarshal PTY resize: %w", err)
	}

	// Get execution
	d.execMu.RLock()
	exec, exists := d.executions[resize.ExecId]
	d.execMu.RUnlock()

	if !exists {
		return nil, fmt.Errorf("execution not found: %s", resize.ExecId)
	}

	if resize.Size == nil {
		return nil, fmt.Errorf("PTY resize missing terminal size")
	}
	if !exec.UsesPTY {
		return nil, fmt.Errorf("execution %s is not using a PTY", resize.ExecId)
	}

	// Resize PTY
	ptySize := &PTYSize{
		Rows: uint16(resize.Size.Rows),
		Cols: uint16(resize.Size.Cols),
		X:    uint16(resize.Size.WidthPx),
		Y:    uint16(resize.Size.HeightPx),
	}

	if err := exec.Resize(ptySize); err != nil {
		return nil, fmt.Errorf("failed to resize PTY: %w", err)
	}

	return nil, nil
}

// streamOutput streams command output back to client
func (d *Daemon) streamOutput(session *Session, exec *CommandExecution) {
	defer func() {
		// Clean up execution
		d.execMu.Lock()
		delete(d.executions, exec.ExecID)
		d.execMu.Unlock()
	}()

	// Stream stdout
	var streamWG sync.WaitGroup
	streamWG.Add(1)
	go func() {
		defer streamWG.Done()
		for data := range exec.StdoutCh {
			streamData := &protocol.StreamData{
				ExecId: exec.ExecID,
				Stream: protocol.StreamType_STREAM_STDOUT,
				Data:   data,
			}
			payload, _ := proto.Marshal(streamData)

			msg := &protocol.Message{
				ConnectionId: session.ConnectionID,
				Type:         protocol.MessageType_STDOUT_DATA,
				Payload:      payload,
			}

			select {
			case session.SendCh <- msg:
			case <-session.ctx.Done():
				return
			}
		}

		// Send EOF for stdout
		streamData := &protocol.StreamData{
			ExecId: exec.ExecID,
			Stream: protocol.StreamType_STREAM_STDOUT,
			Eof:    true,
		}
		payload, _ := proto.Marshal(streamData)
		msg := &protocol.Message{
			ConnectionId: session.ConnectionID,
			Type:         protocol.MessageType_STDOUT_DATA,
			Payload:      payload,
		}
		select {
		case session.SendCh <- msg:
		case <-session.ctx.Done():
		}
	}()

	// Stream stderr (only for non-PTY)
	if !exec.UsesPTY {
		streamWG.Add(1)
		go func() {
			defer streamWG.Done()
			for data := range exec.StderrCh {
				streamData := &protocol.StreamData{
					ExecId: exec.ExecID,
					Stream: protocol.StreamType_STREAM_STDERR,
					Data:   data,
				}
				payload, _ := proto.Marshal(streamData)

				msg := &protocol.Message{
					ConnectionId: session.ConnectionID,
					Type:         protocol.MessageType_STDERR_DATA,
					Payload:      payload,
				}

				select {
				case session.SendCh <- msg:
				case <-session.ctx.Done():
					return
				}
			}

			// Send EOF for stderr
			streamData := &protocol.StreamData{
				ExecId: exec.ExecID,
				Stream: protocol.StreamType_STREAM_STDERR,
				Eof:    true,
			}
			payload, _ := proto.Marshal(streamData)
			msg := &protocol.Message{
				ConnectionId: session.ConnectionID,
				Type:         protocol.MessageType_STDERR_DATA,
				Payload:      payload,
			}
			select {
			case session.SendCh <- msg:
			case <-session.ctx.Done():
			}
		}()
	}

	// Wait for exit, then let the stream goroutines drain and emit their EOF
	// markers before sending the exit code. Otherwise the client can observe
	// EXIT_CODE and return while final stdout/stderr data is still in flight.
	exitCode := <-exec.ExitCh
	slog.Info("Command exited", "exec", exec.ExecID, "code", exitCode)
	streamWG.Wait()

	// Send exit code
	exitCodeProto := &protocol.ExitCode{
		ExecId: exec.ExecID,
		Code:   int32(exitCode),
	}
	payload, _ := proto.Marshal(exitCodeProto)

	msg := &protocol.Message{
		ConnectionId: session.ConnectionID,
		Type:         protocol.MessageType_EXIT_CODE,
		Payload:      payload,
	}

	select {
	case session.SendCh <- msg:
	case <-session.ctx.Done():
	}
}

// createErrorMessage creates an error message
func (d *Daemon) createErrorMessage(connectionID string, errMsg string) *protocol.Message {
	errProto := &protocol.Error{
		Message: errMsg,
	}
	payload, _ := proto.Marshal(errProto)

	return &protocol.Message{
		ConnectionId: connectionID,
		Type:         protocol.MessageType_ERROR,
		Payload:      payload,
	}
}

// Shutdown gracefully shuts down the daemon
func (d *Daemon) Shutdown() error {
	d.cancel()
	d.closeConnections()

	// Kill all running executions
	d.execMu.Lock()
	for _, exec := range d.executions {
		exec.Kill()
	}
	d.execMu.Unlock()

	// Shutdown hook processes
	if d.hookManager != nil {
		d.hookManager.Shutdown()
	}

	return d.listener.Close()
}

// generateExecID generates a unique execution ID
func generateExecID() string {
	buf := make([]byte, 16)
	rand.Read(buf)
	return hex.EncodeToString(buf)
}
