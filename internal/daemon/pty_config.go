package daemon

import (
	"fmt"
	"strings"

	"github.com/aard-fi/bdrun/internal/config"
	"github.com/aard-fi/bdrun/internal/protocol"
)

func validatePTYRequest(cfg config.PTYConfig, allocate bool) error {
	if allocate && !cfg.Enabled {
		return fmt.Errorf("PTY allocation is disabled by daemon configuration")
	}
	return nil
}

func clampUint16(v uint32) uint16 {
	const max = ^uint16(0)
	if v > uint32(max) {
		return max
	}
	return uint16(v)
}

// resolvePTYSize applies configured PTY defaults when the request omits or
// leaves dimensions zero.
func resolvePTYSize(cfg config.PTYConfig, requested *protocol.TerminalSize) *PTYSize {
	rows, cols := cfg.DefaultRows, cfg.DefaultCols
	var x, y uint16
	if requested != nil {
		if requested.Rows != 0 {
			rows = clampUint16(requested.Rows)
		}
		if requested.Cols != 0 {
			cols = clampUint16(requested.Cols)
		}
		x = clampUint16(requested.WidthPx)
		y = clampUint16(requested.HeightPx)
	}
	if rows == 0 && cols == 0 && requested == nil {
		return nil
	}
	return &PTYSize{Rows: rows, Cols: cols, X: x, Y: y}
}

func setEnvValue(env []string, key, value string) []string {
	prefix := key + "="
	for i, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			env[i] = prefix + value
			return env
		}
	}
	return append(env, prefix+value)
}

// applyPTYTermDefault sets TERM from execution.pty.term unless the client
// explicitly supplied TERM.
func applyPTYTermDefault(cfg config.PTYConfig, request map[string]string, env []string) []string {
	if cfg.Term == "" || request["TERM"] != "" {
		return env
	}
	return setEnvValue(env, "TERM", cfg.Term)
}
