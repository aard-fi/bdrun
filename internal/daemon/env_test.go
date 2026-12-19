package daemon

import (
	"reflect"
	"testing"
)

func TestBuildCommandEnvFiltersBaseAndRequest(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"HOME=/home/daemon",
		"SECRET_TOKEN=do-not-leak",
		"LANG=en_US.UTF-8",
		"LC_ALL=C",
	}
	request := map[string]string{
		"HOME": "/home/client",
		"TERM": "xterm-256color",
	}

	env, err := buildCommandEnv(base, request, []string{"PATH", "HOME", "TERM", "LANG", "LC_.*"})
	if err != nil {
		t.Fatalf("buildCommandEnv failed: %v", err)
	}

	want := []string{
		"HOME=/home/client",
		"LANG=en_US.UTF-8",
		"LC_ALL=C",
		"PATH=/usr/bin",
		"TERM=xterm-256color",
	}
	if !reflect.DeepEqual(env, want) {
		t.Fatalf("unexpected environment:\n got: %#v\nwant: %#v", env, want)
	}
}

func TestBuildCommandEnvNoAllowedDropsEverything(t *testing.T) {
	env, err := buildCommandEnv([]string{"PATH=/usr/bin", "SECRET=x"}, map[string]string{}, nil)
	if err != nil {
		t.Fatalf("buildCommandEnv failed: %v", err)
	}
	if len(env) != 0 {
		t.Fatalf("expected empty environment, got %#v", env)
	}
}

func TestBuildCommandEnvRejectsDisallowedRequest(t *testing.T) {
	_, err := buildCommandEnv(nil, map[string]string{"SECRET": "x"}, []string{"PATH"})
	if err == nil {
		t.Fatalf("expected error for disallowed request variable")
	}
}
