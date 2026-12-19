package config

import "testing"

func TestValidateDaemonConfigFeatures(t *testing.T) {
	ok := &DaemonConfig{Security: SecurityConfig{Auth: AuthConfig{Type: "none"}}}
	if err := ValidateDaemonConfigFeatures(ok); err != nil {
		t.Fatalf("default daemon config rejected: %v", err)
	}
	if err := ValidateDaemonConfigFeatures(&DaemonConfig{}); err != nil {
		t.Fatalf("empty auth type should mean none: %v", err)
	}
	if err := ValidateDaemonConfigFeatures(&DaemonConfig{Security: SecurityConfig{TLS: TLSConfig{Enabled: true}}}); err == nil {
		t.Fatal("expected TLS-enabled daemon config to be rejected")
	}
	if err := ValidateDaemonConfigFeatures(&DaemonConfig{Security: SecurityConfig{Auth: AuthConfig{Type: "token"}}}); err == nil {
		t.Fatal("expected token-auth daemon config to be rejected")
	}
}

func TestValidateClientConfigFeatures(t *testing.T) {
	ok := &ClientConfig{Security: SecurityConfig{Auth: AuthConfig{Type: "none"}}}
	if err := ValidateClientConfigFeatures(ok); err != nil {
		t.Fatalf("default client config rejected: %v", err)
	}
	if err := ValidateClientConfigFeatures(&ClientConfig{Security: SecurityConfig{TLS: TLSConfig{Enabled: true}}}); err == nil {
		t.Fatal("expected TLS-enabled client config to be rejected")
	}
	if err := ValidateClientConfigFeatures(&ClientConfig{Security: SecurityConfig{Auth: AuthConfig{Type: "token"}}}); err == nil {
		t.Fatal("expected token-auth client config to be rejected")
	}
	if err := ValidateClientConfigFeatures(&ClientConfig{Callback: CallbackConfig{Enabled: true}}); err == nil {
		t.Fatal("expected callback-enabled client config to be rejected")
	}
}
