package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"syscall"

	"github.com/aard-fi/bdrun/internal/config"
)

// HookManager manages hook processes
type HookManager struct {
	processes []*hookProcess
	mu        sync.Mutex
	ctx       context.Context
	cancel    context.CancelFunc
	shutdownC chan struct{} // Signal when a monitored process exits
}

// hookProcess tracks a running hook process
type hookProcess struct {
	cmd         *exec.Cmd
	description string
	monitored   bool // If true, trigger shutdown on exit
}

// NewHookManager creates a new hook manager
func NewHookManager(ctx context.Context) *HookManager {
	ctx, cancel := context.WithCancel(ctx)
	return &HookManager{
		processes: make([]*hookProcess, 0),
		ctx:       ctx,
		cancel:    cancel,
		shutdownC: make(chan struct{}, 1),
	}
}

// RunPreStartHooks runs pre-start hooks synchronously
func (hm *HookManager) RunPreStartHooks(hooks []config.HookCommand) error {
	for _, hook := range hooks {
		if err := hm.runSyncHook(hook); err != nil {
			return fmt.Errorf("pre-start hook failed: %w", err)
		}
	}
	return nil
}

// RunPostStartHooks runs post-start hooks asynchronously and monitors them
func (hm *HookManager) RunPostStartHooks(hooks []config.HookCommand) error {
	for _, hook := range hooks {
		if err := hm.runAsyncHook(hook, true); err != nil {
			return fmt.Errorf("failed to start post-start hook: %w", err)
		}
	}
	return nil
}

// runSyncHook runs a hook synchronously (waits for completion)
func (hm *HookManager) runSyncHook(hook config.HookCommand) error {
	desc := hook.Description
	if desc == "" {
		desc = hook.Command
	}

	slog.Info("Running pre-start hook", "hook", desc)

	cmd := exec.CommandContext(hm.ctx, hook.Command, hook.Args...)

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

	// Capture output for logging
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("hook '%s' failed: %w", desc, err)
	}

	slog.Info("Pre-start hook completed", "hook", desc)
	return nil
}

// runAsyncHook runs a hook asynchronously and optionally monitors it
func (hm *HookManager) runAsyncHook(hook config.HookCommand, monitored bool) error {
	desc := hook.Description
	if desc == "" {
		desc = hook.Command
	}

	slog.Info("Starting post-start hook", "hook", desc)

	cmd := exec.CommandContext(hm.ctx, hook.Command, hook.Args...)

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

	// Redirect output to daemon's stdout/stderr
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	// Set process group so we can kill the entire process tree
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true,
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start hook '%s': %w", desc, err)
	}

	hp := &hookProcess{
		cmd:         cmd,
		description: desc,
		monitored:   monitored,
	}

	hm.mu.Lock()
	hm.processes = append(hm.processes, hp)
	hm.mu.Unlock()

	// Monitor the process
	go hm.monitorProcess(hp)

	slog.Info("Post-start hook started", "pid", cmd.Process.Pid, "hook", desc)
	return nil
}

// monitorProcess monitors a hook process and triggers shutdown if it exits
func (hm *HookManager) monitorProcess(hp *hookProcess) {
	err := hp.cmd.Wait()

	if err != nil {
		slog.Error("Hook process exited with error", "hook", hp.description, "error", err)
	} else {
		slog.Info("Hook process exited", "hook", hp.description)
	}

	// If this is a monitored process, signal shutdown
	if hp.monitored {
		slog.Warn("Monitored hook process exited, triggering daemon shutdown")
		select {
		case hm.shutdownC <- struct{}{}:
		default:
			// Already signaled
		}
	}
}

// ShutdownSignal returns a channel that signals when a monitored process exits
func (hm *HookManager) ShutdownSignal() <-chan struct{} {
	return hm.shutdownC
}

// Shutdown kills all running hook processes
func (hm *HookManager) Shutdown() {
	hm.cancel() // Cancel context to stop any running commands

	hm.mu.Lock()
	processes := hm.processes
	hm.mu.Unlock()

	if len(processes) == 0 {
		return
	}

	slog.Info("Shutting down hook processes", "count", len(processes))

	for _, hp := range processes {
		if hp.cmd.Process != nil {
			// Kill the entire process group
			pgid, err := syscall.Getpgid(hp.cmd.Process.Pid)
			if err == nil {
				// Send SIGTERM to the process group
				slog.Info("Terminating hook process group", "pgid", pgid, "hook", hp.description)
				syscall.Kill(-pgid, syscall.SIGTERM)
			} else {
				// Fallback: just kill the process
				slog.Info("Terminating hook process", "pid", hp.cmd.Process.Pid, "hook", hp.description)
				hp.cmd.Process.Kill()
			}
		}
	}

	// Wait a bit for graceful shutdown, then force kill
	// TODO: Make this configurable
	// For now, we let the OS clean up when the daemon exits
}
