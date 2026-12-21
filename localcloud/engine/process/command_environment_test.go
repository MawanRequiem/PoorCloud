package process

import (
	"strings"
	"testing"
)

func TestBuildCommandEnvRemovesInheritedServiceSecrets(t *testing.T) {
	base := []string{
		"PATH=/bin",
		"DATABASE_URL=secret",
		"PUBLIC_VALUE=public",
		"VERCEL_TOKEN=provider-secret",
	}
	env := buildCommandEnvFrom(base, map[string]string{"PUBLIC_VALUE": "configured"}, nil, []string{"DATABASE_URL"}, 4321, "127.0.0.1")
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "DATABASE_URL") || strings.Contains(joined, "provider-secret") {
		t.Fatalf("browser build inherited secret environment: %v", env)
	}
	if !strings.Contains(joined, "PUBLIC_VALUE=configured") || !strings.Contains(joined, "PATH=/bin") {
		t.Fatalf("safe environment was dropped: %v", env)
	}
}

func TestBuildCommandEnvOmitsDevHostPortWhenPortIsUnset(t *testing.T) {
	env := buildCommandEnvFrom([]string{"PATH=/bin"}, map[string]string{"PUBLIC_VALUE": "configured"}, nil, nil, 0, "")
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "PORT=") || strings.Contains(joined, "HOST=") {
		t.Fatalf("dev HOST/PORT leaked into a finite build environment: %v", env)
	}
}

func TestCommandLogRedactionSuppressesExactSecretValues(t *testing.T) {
	line := redactCommandLogLine("connected with database-secret and database-secret", []string{"database-secret"})
	if strings.Contains(line, "database-secret") || !strings.Contains(line, "[REDACTED]") {
		t.Fatalf("secret value was retained: %q", line)
	}
}
