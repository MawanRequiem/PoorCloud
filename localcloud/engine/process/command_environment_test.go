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

func TestCommandStreamsRedactMultilineAndOverlappingSecrets(t *testing.T) {
	secrets := []string{"private", "private-token", "first-fragment\r\nsecond-fragment"}
	lines := mergeCommandStreams(strings.NewReader("private-token\nfirst-fragment\r\nsecond-fragment\n"), strings.NewReader("diagnostic: private-token\n"), secrets)
	var output []string
	for line := range lines {
		output = append(output, line)
	}
	joined := strings.Join(output, "\n")
	if len(output) != 4 || strings.Count(joined, "[REDACTED]") != 4 || !strings.Contains(joined, "diagnostic: [REDACTED]") || strings.Contains(joined, "-token") || strings.Contains(joined, "fragment") {
		t.Fatal("secret fragments reached the log stream or the diagnostic was lost")
	}
}

func TestCommandLogRedactionSuppressesExactSecretValues(t *testing.T) {
	line := commandLogRedactor([]string{"database-secret"}).Replace("connected with database-secret and database-secret")
	if strings.Contains(line, "database-secret") || !strings.Contains(line, "[REDACTED]") {
		t.Fatalf("secret value was retained: %q", line)
	}
}
