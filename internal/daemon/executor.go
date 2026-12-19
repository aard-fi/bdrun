package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Executor handles command execution (non-PTY mode)
type Executor struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
}

// NewExecutor creates a new command executor (pipes mode)
func NewExecutor(ctx context.Context, cmd string, args []string, env []string, workingDir string) (*Executor, error) {
	execCtx, cancel := context.WithCancel(ctx)

	execCmd := exec.CommandContext(execCtx, cmd, args...)
	execCmd.Env = env
	if workingDir != "" {
		execCmd.Dir = workingDir
	}
	// Put the command in its own process group so cancellation and Kill can
	// terminate grandchildren as well as the direct child.
	execCmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	execCmd.Cancel = func() error { return killProcessGroup(execCmd) }

	// Set up pipes ourselves rather than using StdoutPipe/StderrPipe so that
	// cmd.Wait can run concurrently with the stream readers without closing
	// the read ends underneath them.
	stdinRead, stdinWrite, err := os.Pipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("failed to create stdin pipe: %w", err)
	}
	stdoutRead, stdoutWrite, err := os.Pipe()
	if err != nil {
		stdinRead.Close()
		stdinWrite.Close()
		cancel()
		return nil, fmt.Errorf("failed to create stdout pipe: %w", err)
	}
	stderrRead, stderrWrite, err := os.Pipe()
	if err != nil {
		stdinRead.Close()
		stdinWrite.Close()
		stdoutRead.Close()
		stdoutWrite.Close()
		cancel()
		return nil, fmt.Errorf("failed to create stderr pipe: %w", err)
	}

	execCmd.Stdin = stdinRead
	execCmd.Stdout = stdoutWrite
	execCmd.Stderr = stderrWrite

	// Start the command
	if err := execCmd.Start(); err != nil {
		stdinRead.Close()
		stdinWrite.Close()
		stdoutRead.Close()
		stdoutWrite.Close()
		stderrRead.Close()
		stderrWrite.Close()
		cancel()
		return nil, fmt.Errorf("failed to start command: %w", err)
	}

	// Close the child ends in the parent; the child owns its copies now.
	stdinRead.Close()
	stdoutWrite.Close()
	stderrWrite.Close()

	return &Executor{
		cmd:    execCmd,
		stdin:  stdinWrite,
		stdout: stdoutRead,
		stderr: stderrRead,
		ctx:    execCtx,
		cancel: cancel,
	}, nil
}

// WriteStdin writes data to the command's stdin
func (e *Executor) WriteStdin(data []byte) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stdin == nil {
		return 0, io.ErrClosedPipe
	}
	return e.stdin.Write(data)
}

// CloseStdin closes the stdin pipe
func (e *Executor) CloseStdin() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stdin == nil {
		return nil
	}
	err := e.stdin.Close()
	e.stdin = nil
	return err
}

// ReadStdout reads from the command's stdout
func (e *Executor) ReadStdout(p []byte) (int, error) {
	return e.stdout.Read(p)
}

// ReadStderr reads from the command's stderr
func (e *Executor) ReadStderr(p []byte) (int, error) {
	return e.stderr.Read(p)
}

// closeStdout releases the parent's read end of the stdout pipe.
func (e *Executor) closeStdout() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stdout != nil {
		_ = e.stdout.Close()
		e.stdout = nil
	}
}

// closeStderr releases the parent's read end of the stderr pipe.
func (e *Executor) closeStderr() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stderr != nil {
		_ = e.stderr.Close()
		e.stderr = nil
	}
}

// Wait waits for the command to complete and returns the exit code
func (e *Executor) Wait() (int, error) {
	err := e.cmd.Wait()

	// Release the parent's write end of stdin as soon as the child exits.
	_ = e.CloseStdin()

	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return exitErr.ExitCode(), nil
		}
		return -1, err
	}
	return 0, nil
}

// killProcessGroup terminates the command's process group (or the process
// itself if the group cannot be signalled).
func killProcessGroup(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	if err := syscall.Kill(-pid, syscall.SIGKILL); err == nil || err == syscall.ESRCH {
		return nil
	}
	return cmd.Process.Kill()
}

// Kill forcefully terminates the command
func (e *Executor) Kill() error {
	if err := killProcessGroup(e.cmd); err != nil {
		e.cancel()
		return err
	}
	e.cancel()
	return nil
}

// PID returns the process ID
func (e *Executor) PID() int {
	if e.cmd.Process != nil {
		return e.cmd.Process.Pid
	}
	return -1
}

// CommandExecution represents a running command with its streams
type CommandExecution struct {
	ExecID   string
	UsesPTY  bool
	PTY      *PTYExecutor
	Regular  *Executor
	owner    *Session
	ctx      context.Context
	cancel   context.CancelFunc
	timeout  time.Duration
	StdoutCh chan []byte
	StderrCh chan []byte
	ExitCh   chan int
	mu       sync.Mutex
}

// NewCommandExecution creates a new command execution. A positive timeout
// enforces the configured execution.timeout; timed-out commands are terminated
// as a process group and report exit code 124.
func NewCommandExecution(ctx context.Context, execID string, cmd string, args []string, env []string, workingDir string, usePTY bool, ptySize *PTYSize, timeout time.Duration) (*CommandExecution, error) {
	var execCtx context.Context
	var cancel context.CancelFunc
	if timeout > 0 {
		execCtx, cancel = context.WithTimeout(ctx, timeout)
	} else {
		execCtx, cancel = context.WithCancel(ctx)
	}

	ce := &CommandExecution{
		ExecID:   execID,
		UsesPTY:  usePTY,
		ctx:      execCtx,
		cancel:   cancel,
		timeout:  timeout,
		StdoutCh: make(chan []byte, 100),
		StderrCh: make(chan []byte, 100),
		ExitCh:   make(chan int, 1),
	}

	var err error
	if usePTY {
		ce.PTY, err = NewPTYExecutor(execCtx, cmd, args, env, workingDir, ptySize)
		if err != nil {
			cancel()
			return nil, err
		}
		// Start PTY output reader
		go ce.readPTYOutput()
	} else {
		ce.Regular, err = NewExecutor(execCtx, cmd, args, env, workingDir)
		if err != nil {
			cancel()
			return nil, err
		}
		// Start stdout/stderr readers
		go ce.readStdout()
		go ce.readStderr()
	}

	// Start wait goroutine
	go ce.waitForExit()

	return ce, nil
}

// readPTYOutput reads from PTY and sends to stdout channel
func (ce *CommandExecution) readPTYOutput() {
	defer ce.PTY.Close()
	defer close(ce.StdoutCh)
	buf := make([]byte, 32*1024)
	for {
		n, err := ce.PTY.Read(buf)
		if n > 0 {
			data := make([]byte, n)
			copy(data, buf[:n])
			select {
			case ce.StdoutCh <- data:
			case <-ce.ctx.Done():
				return
			}
		}
		if err != nil {
			if err != io.EOF {
				// Log error if needed
			}
			return
		}
	}
}

// readStdout reads from regular stdout
func (ce *CommandExecution) readStdout() {
	defer close(ce.StdoutCh)
	defer ce.Regular.closeStdout()
	buf := make([]byte, 32*1024)
	for {
		n, err := ce.Regular.ReadStdout(buf)
		if n > 0 {
			data := make([]byte, n)
			copy(data, buf[:n])
			select {
			case ce.StdoutCh <- data:
			case <-ce.ctx.Done():
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// readStderr reads from regular stderr
func (ce *CommandExecution) readStderr() {
	defer close(ce.StderrCh)
	defer ce.Regular.closeStderr()
	buf := make([]byte, 32*1024)
	for {
		n, err := ce.Regular.ReadStderr(buf)
		if n > 0 {
			data := make([]byte, n)
			copy(data, buf[:n])
			select {
			case ce.StderrCh <- data:
			case <-ce.ctx.Done():
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// waitForExit waits for command to exit
func (ce *CommandExecution) waitForExit() {
	var exitCode int
	var err error

	if ce.UsesPTY {
		exitCode, err = ce.PTY.Wait()
	} else {
		exitCode, err = ce.Regular.Wait()
	}

	if ce.timeout > 0 && errors.Is(ce.ctx.Err(), context.DeadlineExceeded) {
		slog.Warn("Execution timed out", "exec", ce.ExecID, "timeout", ce.timeout)
		exitCode = 124
	} else if err != nil {
		exitCode = -1
	}

	// Always deliver the exit code: ExitCh is buffered and has a single
	// sender, so streamOutput cannot miss it when the context is canceled.
	ce.ExitCh <- exitCode
}

// WriteStdin writes data to stdin
func (ce *CommandExecution) WriteStdin(data []byte) error {
	ce.mu.Lock()
	defer ce.mu.Unlock()

	if ce.UsesPTY {
		_, err := ce.PTY.Write(data)
		return err
	}
	_, err := ce.Regular.WriteStdin(data)
	return err
}

// Resize resizes the PTY (only valid for PTY mode)
func (ce *CommandExecution) Resize(size *PTYSize) error {
	if !ce.UsesPTY {
		return fmt.Errorf("cannot resize: not using PTY")
	}
	return ce.PTY.Resize(size)
}

// Kill terminates the command
func (ce *CommandExecution) Kill() error {
	ce.cancel()
	if ce.UsesPTY {
		return ce.PTY.Kill()
	}
	return ce.Regular.Kill()
}
