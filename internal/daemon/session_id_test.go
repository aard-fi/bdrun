package daemon

import (
	"testing"
)

func TestRegisterSessionHandlesEmptyAndDuplicateIDs(t *testing.T) {
	d := &Daemon{sessions: make(map[string]*Session), executions: make(map[string]*CommandExecution)}

	s1 := &Session{}
	d.registerSession(s1, "client-001")
	if s1.ConnectionID != "client-001" {
		t.Fatalf("unexpected first session ID %q", s1.ConnectionID)
	}

	s2 := &Session{}
	d.registerSession(s2, "client-001")
	if s2.ConnectionID == "" || s2.ConnectionID == s1.ConnectionID {
		t.Fatalf("duplicate ID was not replaced: s1=%q s2=%q", s1.ConnectionID, s2.ConnectionID)
	}

	s3 := &Session{}
	d.registerSession(s3, "")
	if s3.ConnectionID == "" {
		t.Fatal("empty session ID was not replaced")
	}
	for _, existing := range []string{s1.ConnectionID, s2.ConnectionID} {
		if s3.ConnectionID == existing {
			t.Fatalf("generated session ID %q collided", s3.ConnectionID)
		}
	}

	if len(d.sessions) != 3 {
		t.Fatalf("expected 3 registered sessions, got %d", len(d.sessions))
	}
	if d.sessions[s1.ConnectionID] != s1 || d.sessions[s2.ConnectionID] != s2 || d.sessions[s3.ConnectionID] != s3 {
		t.Fatal("session map entries do not match registered sessions")
	}

	d.cleanupSession(s2)
	if len(d.sessions) != 2 {
		t.Fatalf("expected 2 sessions after cleanup, got %d", len(d.sessions))
	}
	if d.sessions[s1.ConnectionID] != s1 || d.sessions[s3.ConnectionID] != s3 {
		t.Fatal("cleanup removed the wrong session")
	}
}
