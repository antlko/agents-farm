package protocol

import "strings"

// ReservedSecretName reports whether a project secret may not use this name.
// Secret values become container environment variables, and the worker's
// docker client could be redirected or subverted by some of them (a docker
// host, a library to preload, a proxy, certificates, git settings, the home
// directory).
func ReservedSecretName(name string) bool {
	switch name {
	case "PATH", "HOME", "USER", "LOGNAME", "SHELL", "HOSTNAME", "TMPDIR", "TERM", "PWD", "IFS", "ENV", "BASH_ENV",
		"KUBECONFIG", "NO_PROXY", "BUILDX_CONFIG", "OTEL_EXPORTER_OTLP_ENDPOINT",
		"SSH_AUTH_SOCK", "SSH_ASKPASS", "SSH_ASKPASS_REQUIRE":
		return true
	}
	for _, p := range []string{"DOCKER_", "DYLD_", "LD_", "SSL_", "GIT_", "FARM_", "CONTAINER_", "XDG_", "BUILDKIT_", "BUILDX_", "COMPOSE_", "CONTAINERD_", "NODE_EXTRA_CA"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return strings.HasSuffix(name, "_PROXY") || strings.HasSuffix(name, "_CA_BUNDLE") || strings.HasSuffix(name, "_CERT_FILE") || strings.HasSuffix(name, "_CERT_DIR")
}

// ReservedServiceEnv reports whether a service field may not use this variable name:
// everything ReservedSecretName refuses, and the names that steer the agent itself
// (a base URL or key set here could redirect it).
func ReservedServiceEnv(name string) bool {
	if ReservedSecretName(name) {
		return true
	}
	for _, p := range []string{"ANTHROPIC_", "CLAUDE_", "CODEX_", "OPENAI_", "OPENCODE_"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// ReservedServiceEnvMessage is the text shown to the owner.
func ReservedServiceEnvMessage(name string) string {
	return "The name " + name + " is reserved: it could change how the agent or the worker runs. Pick another name, for example APP_" + name + "."
}

// ReservedSecretMessage is the text shown to the owner.
func ReservedSecretMessage(name string) string {
	return "The name " + name + " is reserved: it could change how the worker runs Docker or git. Pick another name, for example MY_" + name + "."
}

// CleanText makes worker-supplied text storable in Postgres text and jsonb
// columns: NUL bytes are dropped and invalid UTF-8 is removed.
func CleanText(s string) string {
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "")
	}
	return strings.ToValidUTF8(s, "")
}
