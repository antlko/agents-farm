package protocol

import (
	"strings"
	"testing"
)

func TestReservedSecretName(t *testing.T) {
	for _, n := range []string{"DOCKER_HOST", "DOCKER_CONFIG", "DYLD_INSERT_LIBRARIES", "LD_PRELOAD", "HTTPS_PROXY", "ALL_PROXY", "SSL_CERT_FILE", "GIT_SSH_COMMAND", "PATH", "HOME", "USER", "SHELL", "XDG_CONFIG_HOME", "BUILDX_CONFIG", "CONTAINERD_ADDRESS", "REQUESTS_CA_BUNDLE", "SSH_AUTH_SOCK"} {
		if !ReservedSecretName(n) {
			t.Errorf("%s should be reserved", n)
		}
	}
	for _, n := range []string{"STRIPE_TEST_KEY", "ANTHROPIC_API_KEY", "DATABASE_URL", "USERNAME", "SSLEEP", "SSH_PRIVATE_KEY", "SSH_KEY"} {
		if ReservedSecretName(n) {
			t.Errorf("%s should be allowed", n)
		}
	}
}

func TestCleanText(t *testing.T) {
	if got := CleanText("a\x00b\xffc\xe2\x82"); got != "abc" {
		t.Fatalf("got %q", got)
	}
	if got := CleanText("héllo"); got != "héllo" {
		t.Fatalf("got %q", got)
	}
}

func TestReservedServiceEnv(t *testing.T) {
	for _, n := range []string{"PATH", "DOCKER_HOST", "FARM_PASSWORD", "ANTHROPIC_BASE_URL", "ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN", "CODEX_HOME", "OPENAI_API_KEY", "OPENCODE_CONFIG"} {
		if !ReservedServiceEnv(n) {
			t.Errorf("%s should be reserved", n)
		}
	}
	for _, n := range []string{"DATABASE_URL", "CRM_DB_HOST", "APP_ANTHROPIC_API_KEY", "MYSQL_URL", "REDIS_URL"} {
		if ReservedServiceEnv(n) {
			t.Errorf("%s should be allowed", n)
		}
	}
	if m := ReservedServiceEnvMessage("OPENAI_API_KEY"); !strings.Contains(m, "APP_OPENAI_API_KEY") {
		t.Errorf("message: %s", m)
	}
}
