package config

import (
	"fmt"
	"strings"
)

// ValidateDaemonConfigFeatures rejects configuration for features that this
// build does not implement, rather than silently ignoring security settings.
func ValidateDaemonConfigFeatures(cfg *DaemonConfig) error {
	if err := validateSecurityFeatures(&cfg.Security); err != nil {
		return err
	}
	return nil
}

// ValidateClientConfigFeatures rejects configuration for features that this
// build does not implement, rather than silently ignoring security settings.
func ValidateClientConfigFeatures(cfg *ClientConfig) error {
	if err := validateSecurityFeatures(&cfg.Security); err != nil {
		return err
	}
	if cfg.Callback.Enabled {
		return fmt.Errorf("callback connections are not implemented in this build")
	}
	return nil
}

func validateSecurityFeatures(sec *SecurityConfig) error {
	if sec.TLS.Enabled {
		return fmt.Errorf("security.tls is not implemented in this build")
	}
	authType := strings.ToLower(strings.TrimSpace(sec.Auth.Type))
	switch authType {
	case "", "none":
		return nil
	default:
		return fmt.Errorf("security.auth type %q is not implemented in this build (only \"none\" is supported)", sec.Auth.Type)
	}
}
