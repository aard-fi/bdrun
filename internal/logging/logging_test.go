package logging

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aard-fi/bdrun/internal/config"
)

func TestParseLevelAndFormat(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want slog.Level
	}{
		{"", slog.LevelInfo},
		{"debug", slog.LevelDebug},
		{"INFO", slog.LevelInfo},
		{"warn", slog.LevelWarn},
		{"warning", slog.LevelWarn},
		{"error", slog.LevelError},
	} {
		got, err := ParseLevel(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("ParseLevel(%q) = %v, %v; want %v", tc.in, got, err, tc.want)
		}
	}
	if _, err := ParseLevel("verbose"); err == nil {
		t.Fatal("expected error for unknown level")
	}
	if got, err := ParseFormat("JSON"); err != nil || got != "json" {
		t.Fatalf("ParseFormat(JSON) = %q, %v", got, err)
	}
	if _, err := ParseFormat("xml"); err == nil {
		t.Fatal("expected error for unknown format")
	}
}

func TestConfigureJSONAndLevelFiltering(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "bdrun.log")
	cleanup, err := Configure(&config.LoggingConfig{Level: "warn", Format: "json", Output: logPath})
	if err != nil {
		t.Fatalf("Configure: %v", err)
	}
	slog.Info("suppressed info", "k", "v")
	slog.Warn("visible warning", "k", "v")
	cleanup()

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 1 {
		t.Fatalf("got %d log lines, want 1: %q", len(lines), data)
	}
	var entry map[string]interface{}
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
		t.Fatalf("log line is not JSON: %v: %q", err, lines[0])
	}
	if entry["msg"] != "visible warning" || entry["level"] != "WARN" {
		t.Fatalf("unexpected entry: %#v", entry)
	}
}

func TestConfigureTextOutput(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "bdrun.log")
	cleanup, err := Configure(&config.LoggingConfig{Level: "info", Format: "text", Output: logPath})
	if err != nil {
		t.Fatalf("Configure: %v", err)
	}
	slog.Info("hello text", "n", 3)
	cleanup()

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	line := string(data)
	if !strings.Contains(line, `level=INFO`) || !strings.Contains(line, `msg="hello text"`) || !strings.Contains(line, "n=3") {
		t.Fatalf("unexpected text log: %q", line)
	}
	if strings.HasPrefix(strings.TrimSpace(line), "{") {
		t.Fatalf("text format produced JSON: %q", line)
	}
}

func TestConfigureRejectsInvalidOptions(t *testing.T) {
	if _, err := Configure(&config.LoggingConfig{Level: "loud"}); err == nil {
		t.Fatal("expected invalid level error")
	}
	if _, err := Configure(&config.LoggingConfig{Format: "yaml"}); err == nil {
		t.Fatal("expected invalid format error")
	}
	if _, err := Configure(&config.LoggingConfig{Output: filepath.Join(t.TempDir(), "missing", "dir", "log")}); err == nil {
		t.Fatal("expected output open error")
	}
}
