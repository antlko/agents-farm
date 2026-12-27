// Package config reads the server configuration from environment variables
// (spec 2.1). Load uses the real environment; tests call FromLookup.
package config

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Secret is a string that cannot be logged by accident.
type Secret string

func (Secret) String() string               { return "[redacted]" }
func (Secret) GoString() string             { return "[redacted]" }
func (Secret) LogValue() slog.Value         { return slog.StringValue("[redacted]") }
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"[redacted]"`), nil }
func (Secret) MarshalText() ([]byte, error) { return []byte("[redacted]"), nil }

// Reveal returns the secret value.
func (s Secret) Reveal() string { return string(s) }

// Config is the validated server configuration.
type Config struct {
	PublicURL        string // without trailing slash
	DatabaseURL      Secret
	MasterKey        Secret // base64, 32 bytes
	MasterKeyBytes   []byte
	DataDir          string
	ListenAddr       string
	AdminSetupToken  Secret
	SetupTokenRandom bool // true when generated (and so must be logged)
	NodeBinariesDir  string
	SlotCPUs         int
	SlotMemoryMB     int
	Lease            time.Duration
	Undo             time.Duration
	CommitName       string
	CommitEmail      string
	GitHubAPIURL     string
	LogLevel         slog.Level
	// TrustForwardedFor makes sign-in rate limiting use the last X-Forwarded-For
	// entry (set by your reverse proxy) instead of the connection address.
	TrustForwardedFor bool
}

// Secure reports whether cookies get the Secure flag (https public URL).
func (c Config) Secure() bool { return strings.HasPrefix(c.PublicURL, "https://") }

// Load reads the process environment.
func Load() (Config, error) { return FromLookup(os.LookupEnv) }

// FromLookup builds a Config from a lookup function so tests can inject env.
// Every problem is reported at once.
func FromLookup(lookup func(string) (string, bool)) (Config, error) {
	get := func(k, def string) string {
		if v, ok := lookup(k); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		return def
	}
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	atoi := func(k string, def int) int {
		s := get(k, "")
		if s == "" {
			return def
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			bad("%s must be a whole number, got %q", k, s)
			return def
		}
		return n
	}

	c := Config{
		DataDir:         get("DATA_DIR", "/data"),
		ListenAddr:      get("LISTEN_ADDR", ":8080"),
		NodeBinariesDir: get("NODE_BINARIES_DIR", "/downloads"),
		CommitName:      get("COMMIT_AUTHOR_NAME", "Agent Farm"),
		CommitEmail:     get("COMMIT_AUTHOR_EMAIL", "agent-farm@localhost"),
		GitHubAPIURL:    strings.TrimRight(get("GITHUB_API_URL", "https://api.github.com"), "/"),
		SlotCPUs:        atoi("SLOT_CPUS", 2),
		SlotMemoryMB:    atoi("SLOT_MEMORY_MB", 4096),
		Lease:           time.Duration(atoi("LEASE_SECONDS", 60)) * time.Second,
		Undo:            time.Duration(atoi("UNDO_SECONDS", 10)) * time.Second,
	}
	if c.SlotCPUs < 1 {
		bad("SLOT_CPUS must be at least 1")
	}
	if c.SlotMemoryMB < 256 {
		bad("SLOT_MEMORY_MB must be at least 256")
	}
	if c.Lease < time.Second {
		bad("LEASE_SECONDS must be at least 1")
	}

	pu := get("PUBLIC_URL", "")
	switch {
	case pu == "":
		bad("PUBLIC_URL is required: the address your browser and workers use, for example https://farm.example.ts.net")
	default:
		if norm, why := normalizePublicURL(pu); why != "" {
			bad("PUBLIC_URL %s (got %q)", why, pu)
		} else if u, _ := url.Parse(norm); u.Scheme == "http" && !isLocalhost(u.Hostname()) {
			bad("PUBLIC_URL must be https unless it points to localhost (got %q)", pu)
		} else {
			c.PublicURL = norm
		}
	}

	if dsn := get("DATABASE_URL", ""); dsn == "" {
		bad("DATABASE_URL is required, for example postgres://farm:password@db:5432/farm")
	} else {
		c.DatabaseURL = Secret(dsn)
	}

	if mk := get("MASTER_KEY", ""); mk == "" {
		bad("MASTER_KEY is required. Create one with: openssl rand -base64 32")
	} else {
		b, err := base64.StdEncoding.DecodeString(mk)
		if err != nil {
			b, err = base64.RawStdEncoding.DecodeString(mk)
		}
		if err != nil || len(b) != 32 {
			bad("MASTER_KEY must be 32 bytes in base64. Create one with: openssl rand -base64 32")
		} else {
			c.MasterKey, c.MasterKeyBytes = Secret(mk), b
		}
	}

	if t := get("ADMIN_SETUP_TOKEN", ""); t != "" {
		c.AdminSetupToken = Secret(t)
	} else {
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		c.AdminSetupToken, c.SetupTokenRandom = Secret(hex.EncodeToString(b)), true
	}

	switch strings.ToLower(get("TRUST_FORWARDED_FOR", "false")) {
	case "1", "true", "yes":
		c.TrustForwardedFor = true
	case "0", "false", "no":
	default:
		bad("TRUST_FORWARDED_FOR must be true or false")
	}

	switch strings.ToLower(get("LOG_LEVEL", "info")) {
	case "debug":
		c.LogLevel = slog.LevelDebug
	case "info":
		c.LogLevel = slog.LevelInfo
	case "warn", "warning":
		c.LogLevel = slog.LevelWarn
	case "error":
		c.LogLevel = slog.LevelError
	default:
		bad("LOG_LEVEL must be debug, info, warn or error")
	}
	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return c, nil
}

func isLocalhost(h string) bool {
	return h == "localhost" || h == "127.0.0.1" || h == "::1" || strings.HasSuffix(h, ".localhost")
}

// normalizePublicURL returns the address the way a browser writes it in the
// Origin header (lowercase scheme and host, no default port, no trailing
// slash), because the dashboard's origin check compares the two as text. why
// is not empty when the value cannot be used.
func normalizePublicURL(raw string) (norm, why string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "must look like https://host"
	}
	if u.User != nil {
		return "", "must not contain a user name or password"
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", "must not contain a query or fragment"
	}
	if u.Path != "" && u.Path != "/" {
		return "", "must not contain a path: it is the address of the server only, like https://farm.example.com"
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if host == "" {
		return "", "must look like https://host"
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		port = ""
	}
	if port != "" {
		host += ":" + port
	}
	return strings.ToLower(u.Scheme) + "://" + host, ""
}
