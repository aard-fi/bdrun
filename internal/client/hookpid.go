package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// getPIDTrackingDir returns the directory for PID tracking files
func getPIDTrackingDir() (string, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	dir := filepath.Join(homeDir, ".bdrun", "hooks")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("failed to create hook tracking directory: %w", err)
	}

	return dir, nil
}

// socketHash creates a hash from the socket path for filename
func socketHash(socketPath string) string {
	hash := sha256.Sum256([]byte(socketPath))
	return hex.EncodeToString(hash[:])[:16]
}

// processStartTime returns an OS-provided start time string for a PID. It is
// used together with the PID to avoid signalling an unrelated process after
// PID reuse.
func processStartTime(pid int) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(pid), "-o", "lstart=")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	started := strings.TrimSpace(string(out))
	if started == "" {
		return "", fmt.Errorf("ps returned empty start time")
	}
	return started, nil
}

// trackSocketHook stores PID, process start time and command info for a
// socket-creating hook.
func trackSocketHook(socketPath string, pid int, description string) error {
	dir, err := getPIDTrackingDir()
	if err != nil {
		return err
	}

	hash := socketHash(socketPath)

	started, _ := processStartTime(pid)
	pgid := 0
	if currentPGID, err := syscall.Getpgid(pid); err == nil {
		pgid = currentPGID
	}

	// Write info file first so a PID file only exists when tracking is complete.
	infoFile := filepath.Join(dir, hash+".info")
	info := fmt.Sprintf("socket=%s\ndescription=%s\nstarted=%s\npgid=%d\n", socketPath, description, started, pgid)
	if err := os.WriteFile(infoFile, []byte(info), 0600); err != nil {
		return fmt.Errorf("failed to write info file: %w", err)
	}

	// Write PID file
	pidFile := filepath.Join(dir, hash+".pid")
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(pid)), 0600); err != nil {
		os.Remove(infoFile)
		return fmt.Errorf("failed to write PID file: %w", err)
	}

	return nil
}

type trackedHook struct {
	PID         int
	PGID        int
	Started     string
	SocketPath  string
	Description string
}

func readTrackedHookInfo(socketPath string) (*trackedHook, error) {
	dir, err := getPIDTrackingDir()
	if err != nil {
		return nil, err
	}

	hash := socketHash(socketPath)
	pidFile := filepath.Join(dir, hash+".pid")

	data, err := os.ReadFile(pidFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return nil, fmt.Errorf("invalid PID in tracking file: %w", err)
	}

	hook := &trackedHook{PID: pid, SocketPath: socketPath}
	if infoData, err := os.ReadFile(filepath.Join(dir, hash+".info")); err == nil {
		for _, line := range strings.Split(string(infoData), "\n") {
			switch {
			case strings.HasPrefix(line, "socket="):
				hook.SocketPath = strings.TrimPrefix(line, "socket=")
			case strings.HasPrefix(line, "description="):
				hook.Description = strings.TrimPrefix(line, "description=")
			case strings.HasPrefix(line, "started="):
				hook.Started = strings.TrimPrefix(line, "started=")
			case strings.HasPrefix(line, "pgid="):
				if pgid, err := strconv.Atoi(strings.TrimPrefix(line, "pgid=")); err == nil {
					hook.PGID = pgid
				}
			}
		}
	}
	return hook, nil
}

// getTrackedHookPID retrieves the PID for a socket-creating hook
func getTrackedHookPID(socketPath string) (int, bool, error) {
	hook, err := readTrackedHookInfo(socketPath)
	if err != nil || hook == nil {
		return 0, false, err
	}
	return hook.PID, true, nil
}

func removeTrackingFiles(socketPath string) {
	dir, err := getPIDTrackingDir()
	if err != nil {
		return
	}
	hash := socketHash(socketPath)
	os.Remove(filepath.Join(dir, hash+".pid"))
	os.Remove(filepath.Join(dir, hash+".info"))
}

// terminateTrackedProcess sends SIGTERM to the tracked process group, then
// SIGKILL if it does not exit promptly.
func terminateTrackedProcess(pid, pgid int) {
	kill := func(sig syscall.Signal) {
		if pgid > 0 {
			if err := syscall.Kill(-pgid, sig); err == nil {
				return
			}
		}
		_ = syscall.Kill(pid, sig)
	}

	kill(syscall.SIGTERM)
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	kill(syscall.SIGKILL)
}

// cleanupTrackedHook kills the tracked process and removes tracking files.
// It refuses to signal a PID whose start time no longer matches the recorded
// identity (for example after PID reuse).
func cleanupTrackedHook(socketPath string) error {
	hook, err := readTrackedHookInfo(socketPath)
	if err != nil {
		return err
	}
	if hook == nil {
		return nil
	}

	removeFiles := func() {
		removeTrackingFiles(socketPath)
		if hook.SocketPath != "" && hook.SocketPath != socketPath {
			removeTrackingFiles(hook.SocketPath)
		}
	}

	if hook.PID > 0 {
		if err := syscall.Kill(hook.PID, 0); err == nil {
			currentStarted, startErr := processStartTime(hook.PID)
			if hook.Started == "" || startErr != nil || currentStarted != hook.Started {
				removeFiles()
				return fmt.Errorf("refusing to kill tracked hook PID %d: process identity could not be verified", hook.PID)
			}
			terminateTrackedProcess(hook.PID, hook.PGID)
		}
	}

	removeFiles()

	// Remove socket file only after we either terminated the verified hook or
	// found that the recorded PID was already gone.
	if socketPath != "" {
		os.Remove(socketPath)
	}
	return nil
}

// getAllTrackedHooks returns all tracked hooks
func getAllTrackedHooks() ([]trackedHook, error) {
	dir, err := getPIDTrackingDir()
	if err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []trackedHook{}, nil
		}
		return nil, err
	}

	var hooks []trackedHook
	seen := make(map[string]bool)

	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".pid") {
			continue
		}

		hash := strings.TrimSuffix(entry.Name(), ".pid")
		if seen[hash] {
			continue
		}
		seen[hash] = true

		// Read PID
		pidData, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(pidData)))
		if err != nil {
			continue
		}

		// Read info
		infoData, err := os.ReadFile(filepath.Join(dir, hash+".info"))
		if err != nil {
			continue
		}

		hook := trackedHook{PID: pid}
		for _, line := range strings.Split(string(infoData), "\n") {
			switch {
			case strings.HasPrefix(line, "socket="):
				hook.SocketPath = strings.TrimPrefix(line, "socket=")
			case strings.HasPrefix(line, "description="):
				hook.Description = strings.TrimPrefix(line, "description=")
			case strings.HasPrefix(line, "started="):
				hook.Started = strings.TrimPrefix(line, "started=")
			case strings.HasPrefix(line, "pgid="):
				if pgid, err := strconv.Atoi(strings.TrimPrefix(line, "pgid=")); err == nil {
					hook.PGID = pgid
				}
			}
		}

		hooks = append(hooks, hook)
	}

	return hooks, nil
}

// CleanupAllTrackedHooks cleans up all tracked socket-creating processes
func CleanupAllTrackedHooks() error {
	hooks, err := getAllTrackedHooks()
	if err != nil {
		return err
	}

	for _, hook := range hooks {
		if err := cleanupTrackedHook(hook.SocketPath); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: failed to cleanup hook for %s: %v\n", hook.SocketPath, err)
		}
	}

	return nil
}
