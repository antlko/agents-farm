package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveHomePrecedence(t *testing.T) {
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	h, _ := ResolveHome("", get, "/home/u")
	if h != "/home/u/.farm-node" {
		t.Fatalf("default %q", h)
	}
	env[EnvHome] = "/srv/a"
	if h, _ = ResolveHome("", get, "/home/u"); h != "/srv/a" {
		t.Fatalf("env %q", h)
	}
	if h, _ = ResolveHome("/srv/b", get, "/home/u"); h != "/srv/b" {
		t.Fatalf("flag %q", h)
	}
	if _, err := ResolveHome("", func(string) string { return "" }, ""); err == nil {
		t.Fatal("no home at all must be an error")
	}
}

func TestConfigRoundTripAndSlots(t *testing.T) {
	p := Paths{Home: t.TempDir()}
	c := Default()
	c.Server, c.Name, c.Slots, c.AllowLocalRepos = "https://farm.example.ts.net", "pve", 3, true
	c.Profiles["claude"] = Profile{Harness: "claude", MaxConcurrent: 2}
	c.Profiles["demo"] = Profile{Harness: "script", Path: "/abs/agent.sh"}
	c.Runner.Image = "img:1"
	if err := Save(p, c); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(p.ConfigFile())
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("config perms %v", fi.Mode().Perm())
	}
	got, err := Load(p)
	if err != nil || got.Slots != 3 || !got.AllowLocalRepos || got.Runner.Image != "img:1" || got.Profiles["demo"].Path != "/abs/agent.sh" {
		t.Fatalf("%v %+v", err, got)
	}
	c.Slots = 0
	Save(p, c)
	b, _ := os.ReadFile(p.ConfigFile())
	if !strings.Contains(string(b), "slots: auto") {
		t.Fatalf("auto must be written as auto:\n%s", b)
	}
	if got, _ = Load(p); got.Slots != 0 {
		t.Fatal("auto loads as 0")
	}
}

func TestDocumentedConfigEditLoads(t *testing.T) {
	p := Paths{Home: t.TempDir()}
	yml := `server: http://127.0.0.1:8080
name: e2e-1
slots: auto
min_free_disk_gb: 1
allow_local_repos: true
profiles:
  demo: {harness: script, path: /abs/agent.sh}
runner: {image: farm-e2e-runner:1}
retention: {failed_step_hours: 24, step_log_days: 7, cache_max_disk_percent: 80}
`
	os.WriteFile(p.ConfigFile(), []byte(yml), 0o600)
	c, err := Load(p)
	if err != nil || c.MinFreeDiskGB != 1 || c.Runner.Image != "farm-e2e-runner:1" || c.Profiles["demo"].Harness != "script" {
		t.Fatalf("%v %+v", err, c)
	}
}

func TestBadConfigsAreExplained(t *testing.T) {
	p := Paths{Home: t.TempDir()}
	for yml, want := range map[string]string{
		"server: http://farm.example.com\n":                 "plain http",
		"profiles:\n  x: {harness: gemini}\n":               "claude, codex, opencode or script",
		"profiles:\n  s: {harness: script, path: rel.sh}\n": "absolute path",
		"slots: 0\n":    "slots must be",
		"surprise: 1\n": "field surprise not found",
	} {
		os.WriteFile(p.ConfigFile(), []byte(yml), 0o600)
		if _, err := Load(p); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err=%v, want mention of %q", yml, err, want)
		}
	}
}

func TestValidateServerURL(t *testing.T) {
	ok := map[string]string{"https://farm.example.ts.net/": "https://farm.example.ts.net", "http://localhost:8080": "http://localhost:8080",
		"http://127.0.0.1:1": "http://127.0.0.1:1", "https://x.y/z?q=1": "https://x.y/z"}
	for in, want := range ok {
		if got, err := ValidateServerURL(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"farm.example.com", "http://farm.example.com", "ftp://x", "https://u:p@x.com", ""} {
		if _, err := ValidateServerURL(in); err == nil {
			t.Errorf("%q must be refused", in)
		}
	}
}

func TestCredentialsArePrivate(t *testing.T) {
	p := Paths{Home: t.TempDir()}
	if err := SaveCredential(p, "claude", Credential{Kind: KindAPIKey, Value: "sk-x-1234567"}); err != nil {
		t.Fatal(err)
	}
	di, _ := os.Stat(p.CredentialsDir())
	fi, _ := os.Stat(p.CredentialFile("claude"))
	if di.Mode().Perm() != 0o700 || fi.Mode().Perm() != 0o600 {
		t.Fatalf("dir %v file %v", di.Mode().Perm(), fi.Mode().Perm())
	}
	c, ok, err := LoadCredential(p, "claude")
	if err != nil || !ok || c.Value != "sk-x-1234567" || c.Subscription() {
		t.Fatalf("%v %v %+v", err, ok, c)
	}
	if _, ok, _ := LoadCredential(p, "codex"); ok {
		t.Fatal("codex was never saved")
	}
	// codex subscription counts only while auth.json exists
	SaveCredential(p, "codex", Credential{Kind: KindCodexAuth})
	if _, ok, _ := LoadCredential(p, "codex"); ok {
		t.Fatal("without auth.json it is not signed in")
	}
	os.MkdirAll(p.CodexHomeDir(), 0o700)
	os.WriteFile(filepath.Join(p.CodexHomeDir(), "auth.json"), []byte("{}"), 0o600)
	if c, ok, _ := LoadCredential(p, "codex"); !ok || !c.Subscription() {
		t.Fatal("codex subscription")
	}
	DeleteCredential(p, "codex")
	if _, err := os.Stat(p.CodexHomeDir()); err == nil {
		t.Fatal("logout removes codex-home")
	}
}

func TestBrowserSettingIsOffByDefaultAndOmittedWhenOff(t *testing.T) {
	p := Paths{Home: t.TempDir()}
	c := Default()
	c.Name, c.Server = "w", "https://farm.example.ts.net"
	if c.Runner.Browser {
		t.Fatal("the browser is off by default")
	}
	Save(p, c)
	if b, _ := os.ReadFile(p.ConfigFile()); strings.Contains(string(b), "browser") {
		t.Fatalf("an old config stays as it is:\n%s", b)
	}
	c.Runner.Browser = true
	Save(p, c)
	b, _ := os.ReadFile(p.ConfigFile())
	if !strings.Contains(string(b), "browser: true") {
		t.Fatalf("%s", b)
	}
	if got, err := Load(p); err != nil || !got.Runner.Browser {
		t.Fatalf("%v %+v", err, got)
	}
	if got := c.BaseImage("bundled:1"); got != "bundled:1" {
		t.Errorf("bundled: %q", got)
	}
	c.Runner.Image = "mine:2"
	if got := c.BaseImage("bundled:1"); got != "mine:2" {
		t.Errorf("own image: %q", got)
	}
}

func TestValidateEndpoint(t *testing.T) {
	for in, want := range map[string]string{
		"http://host.docker.internal:8791":       "http://host.docker.internal:8791",
		" http://host.docker.internal:8791/v1/ ": "http://host.docker.internal:8791",
		"http://gpu-box.tail1234.ts.net:8792/":   "http://gpu-box.tail1234.ts.net:8792",
		"https://llm.example.com/proxy/v1":       "https://llm.example.com/proxy",
		"http://192.168.1.20:8080":               "http://192.168.1.20:8080",
	} {
		if got, err := ValidateEndpoint(in); err != nil || got != want {
			t.Errorf("%q: %q, %v (want %q)", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "host:8080", "ftp://h", "http://u:p@h:1", "http://h:1/?k=v", "http://h:1/#x", `http://h:1/"`, "http://h:1/a b", "http://h:1/$x"} {
		if _, err := ValidateEndpoint(bad); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
}

func TestValidateModelName(t *testing.T) {
	for _, ok := range []string{"qwen3-coder", "Qwen/Qwen3-Coder-30B-A3B:Q4_K_M", "gpt-oss-20b", "m@1.5+x"} {
		if ValidateModelName(ok) != nil {
			t.Errorf("%q must pass", ok)
		}
	}
	for _, bad := range []string{"", "a b", `a"b`, "a;b", "a\nb", "$(x)", "-x", strings.Repeat("a", 129)} {
		if ValidateModelName(bad) == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
}

func TestLocalProfilesInConfig(t *testing.T) {
	p := Paths{Home: t.TempDir()}
	write := func(y string) error {
		os.WriteFile(p.ConfigFile(), []byte(y), 0o600)
		_, err := Load(p)
		return err
	}
	if err := write("profiles:\n  local: {harness: opencode, endpoint: 'http://host.docker.internal:8791', model: m1}\n"); err != nil {
		t.Fatal(err)
	}
	c, _ := Load(p)
	if !c.Profiles["local"].Local() || c.Profiles["local"].ContextTokens() != DefaultContext || c.MaxConcurrentFor("local") != 1 {
		t.Errorf("%+v %d", c.Profiles["local"], c.MaxConcurrentFor("local"))
	}
	for y, want := range map[string]string{
		"profiles:\n  x: {harness: opencode}\n":                                           "needs an endpoint",
		"profiles:\n  claude: {harness: claude, endpoint: 'http://h:1', model: m}\n":      "Rename it",
		"profiles:\n  x: {harness: claude, endpoint: 'http://u:p@h:1', model: m}\n":       "user name",
		"profiles:\n  x: {harness: claude, endpoint: 'http://h:1', model: 'a;b'}\n":       "not allowed",
		"profiles:\n  x: {harness: script, path: /a, endpoint: 'http://h:1', model: m}\n": "script profile",
	} {
		if err := write(y); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", y, err, want)
		}
	}
}

func TestAHandEditedEndpointIsNormalisedOnLoad(t *testing.T) {
	p := Paths{Home: t.TempDir()}
	os.WriteFile(p.ConfigFile(), []byte("profiles:\n  local: {harness: claude, endpoint: ' http://host.docker.internal:8791/v1/ ', model: m}\n"), 0o600)
	c, err := Load(p)
	if err != nil || c.Profiles["local"].Endpoint != "http://host.docker.internal:8791" {
		t.Fatalf("%v %+v", err, c.Profiles["local"])
	}
}
