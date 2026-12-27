package config

import (
	"encoding/base64"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func lookup(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

var key32 = base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))

func valid() map[string]string {
	return map[string]string{"PUBLIC_URL": "https://farm.example.ts.net/", "DATABASE_URL": "postgres://u:p@db/farm", "MASTER_KEY": key32}
}

func TestDefaults(t *testing.T) {
	c, err := FromLookup(lookup(valid()))
	if err != nil {
		t.Fatal(err)
	}
	if c.PublicURL != "https://farm.example.ts.net" || !c.Secure() || c.DataDir != "/data" || c.ListenAddr != ":8080" || c.NodeBinariesDir != "/downloads" ||
		c.SlotCPUs != 2 || c.SlotMemoryMB != 4096 || c.Lease != 60*time.Second || c.Undo != 10*time.Second ||
		c.CommitName != "Agent Farm" || c.GitHubAPIURL != "https://api.github.com" || c.LogLevel != slog.LevelInfo || len(c.MasterKeyBytes) != 32 {
		t.Fatalf("%+v", c)
	}
	if !c.SetupTokenRandom || len(c.AdminSetupToken.Reveal()) < 8 {
		t.Fatal("a random setup code must be generated")
	}
}

func TestOverridesAndLocalhostHTTP(t *testing.T) {
	m := valid()
	m["PUBLIC_URL"] = "http://localhost:8080"
	m["ADMIN_SETUP_TOKEN"] = "letmein"
	m["LEASE_SECONDS"], m["UNDO_SECONDS"], m["SLOT_CPUS"], m["LOG_LEVEL"] = "15", "2", "4", "debug"
	c, err := FromLookup(lookup(m))
	if err != nil {
		t.Fatal(err)
	}
	if c.Secure() || c.AdminSetupToken.Reveal() != "letmein" || c.SetupTokenRandom || c.Lease != 15*time.Second || c.Undo != 2*time.Second || c.SlotCPUs != 4 || c.LogLevel != slog.LevelDebug {
		t.Fatalf("%+v", c)
	}
}

func TestEveryProblemIsReportedAtOnce(t *testing.T) {
	_, err := FromLookup(lookup(map[string]string{"PUBLIC_URL": "http://farm.example.com", "MASTER_KEY": "short", "SLOT_CPUS": "x", "LOG_LEVEL": "loud"}))
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{"PUBLIC_URL must be https", "DATABASE_URL is required", "MASTER_KEY must be 32 bytes", "openssl rand -base64 32", "SLOT_CPUS must be a whole number", "LOG_LEVEL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}
	if _, err := FromLookup(lookup(map[string]string{})); err == nil || !strings.Contains(err.Error(), "PUBLIC_URL is required") {
		t.Fatalf("empty env: %v", err)
	}
}

func TestSecretIsNeverPrinted(t *testing.T) {
	c, _ := FromLookup(lookup(valid()))
	for _, s := range []string{c.DatabaseURL.String(), c.MasterKey.String()} {
		if s != "[redacted]" {
			t.Fatalf("%q", s)
		}
	}
	var sb strings.Builder
	slog.New(slog.NewTextHandler(&sb, nil)).Info("cfg", "dsn", c.DatabaseURL, "key", c.MasterKey)
	if strings.Contains(sb.String(), "postgres://") || strings.Contains(sb.String(), key32) {
		t.Fatalf("secret in log: %s", sb.String())
	}
}

func TestPublicURLIsWrittenTheWayABrowserSendsItAsOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://farm.example-tailnet.ts.net":  "https://farm.example-tailnet.ts.net",
		"https://farm.example-tailnet.ts.net/": "https://farm.example-tailnet.ts.net",
		"HTTPS://Farm.Example.TS.net":          "https://farm.example.ts.net",
		"https://farm.example.com:443":         "https://farm.example.com",
		"https://farm.example.com:8443/":       "https://farm.example.com:8443",
		"http://localhost:80":                  "http://localhost",
		"http://localhost:8080":                "http://localhost:8080",
		"  https://farm.example.com  ":         "https://farm.example.com",
	} {
		m := valid()
		m["PUBLIC_URL"] = in
		c, err := FromLookup(lookup(m))
		if err != nil || c.PublicURL != want {
			t.Errorf("%q -> %q, %v (want %q)", in, c.PublicURL, err, want)
		}
	}
	for in, why := range map[string]string{
		"https://farm.example.com/farm":    "path",
		"https://farm.example.com?x=1":     "query",
		"https://farm.example.com/#top":    "fragment",
		"https://user:pw@farm.example.com": "user name",
		"ftp://farm.example.com":           "https://host",
		"http://farm.example.com":          "https unless",
	} {
		m := valid()
		m["PUBLIC_URL"] = in
		if _, err := FromLookup(lookup(m)); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%q: %v (want a message with %q)", in, err, why)
		}
	}
}
