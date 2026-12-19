package daemon

import (
	"reflect"
	"testing"

	"github.com/aard-fi/bdrun/internal/config"
	"github.com/aard-fi/bdrun/internal/protocol"
)

func TestValidatePTYRequest(t *testing.T) {
	if err := validatePTYRequest(config.PTYConfig{Enabled: true}, true); err != nil {
		t.Fatalf("enabled PTY rejected: %v", err)
	}
	if err := validatePTYRequest(config.PTYConfig{Enabled: false}, false); err != nil {
		t.Fatalf("non-PTY request rejected: %v", err)
	}
	if err := validatePTYRequest(config.PTYConfig{Enabled: false}, true); err == nil {
		t.Fatal("disabled PTY request was accepted")
	}
}

func TestResolvePTYSize(t *testing.T) {
	cfg := config.PTYConfig{DefaultRows: 24, DefaultCols: 80}

	if got := resolvePTYSize(cfg, nil); got == nil || got.Rows != 24 || got.Cols != 80 {
		t.Fatalf("default size = %#v, want 24x80", got)
	}
	got := resolvePTYSize(cfg, &protocol.TerminalSize{Rows: 40, Cols: 100, WidthPx: 640, HeightPx: 480})
	if got == nil || got.Rows != 40 || got.Cols != 100 || got.X != 640 || got.Y != 480 {
		t.Fatalf("requested size = %#v", got)
	}
	if got := resolvePTYSize(cfg, &protocol.TerminalSize{Rows: 0, Cols: 0}); got == nil || got.Rows != 24 || got.Cols != 80 {
		t.Fatalf("zero request size = %#v, want configured defaults", got)
	}
	if got := resolvePTYSize(config.PTYConfig{}, nil); got != nil {
		t.Fatalf("expected nil size with no defaults or request, got %#v", got)
	}
	huge := resolvePTYSize(config.PTYConfig{}, &protocol.TerminalSize{Rows: 1 << 20, Cols: 1})
	if huge == nil || huge.Rows != ^uint16(0) || huge.Cols != 1 {
		t.Fatalf("clamped size = %#v", huge)
	}
}

func TestApplyPTYTermDefault(t *testing.T) {
	cfg := config.PTYConfig{Term: "xterm-256color"}

	env := applyPTYTermDefault(cfg, map[string]string{}, []string{"PATH=/usr/bin", "TERM=xterm"})
	if want := []string{"PATH=/usr/bin", "TERM=xterm-256color"}; !reflect.DeepEqual(env, want) {
		t.Fatalf("env = %#v, want %#v", env, want)
	}
	env = applyPTYTermDefault(cfg, map[string]string{}, []string{"PATH=/usr/bin"})
	if want := []string{"PATH=/usr/bin", "TERM=xterm-256color"}; !reflect.DeepEqual(env, want) {
		t.Fatalf("env = %#v, want %#v", env, want)
	}
	env = applyPTYTermDefault(cfg, map[string]string{"TERM": "screen"}, []string{"TERM=screen"})
	if want := []string{"TERM=screen"}; !reflect.DeepEqual(env, want) {
		t.Fatalf("explicit TERM was overridden: %#v", env)
	}
	env = applyPTYTermDefault(config.PTYConfig{}, map[string]string{}, []string{"TERM=xterm"})
	if want := []string{"TERM=xterm"}; !reflect.DeepEqual(env, want) {
		t.Fatalf("empty config term changed env: %#v", env)
	}
}
