package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Credential kinds.
const (
	KindAPIKey     = "api_key"     // ANTHROPIC_API_KEY / CODEX_API_KEY
	KindOAuthToken = "oauth_token" // claude: CLAUDE_CODE_OAUTH_TOKEN from `claude setup-token`
	KindCodexAuth  = "codex_auth"  // codex: auth.json in credentials/codex-home
)

// Credential is one agent sign-in kept in credentials/ (spec 7.4). The tool
// never reads ~/.claude, ~/.codex, the Keychain or the environment.
type Credential struct {
	Kind  string `json:"kind"`
	Value string `json:"value,omitempty"`
}

// Subscription reports whether the credential is a subscription login.
func (c Credential) Subscription() bool {
	return c.Kind == KindOAuthToken || c.Kind == KindCodexAuth
}

// CredentialFile is credentials/<agent>.json.
func (p Paths) CredentialFile(agent string) string {
	return filepath.Join(p.CredentialsDir(), agent+".json")
}

// CodexHomeDir is the farm-owned CODEX_HOME holding auth.json.
func (p Paths) CodexHomeDir() string { return filepath.Join(p.CredentialsDir(), "codex-home") }

// LoadCredential returns the stored credential, or ok=false when none.
func LoadCredential(p Paths, agent string) (Credential, bool, error) {
	b, err := os.ReadFile(p.CredentialFile(agent))
	if errors.Is(err, os.ErrNotExist) {
		return Credential{}, false, nil
	}
	if err != nil {
		return Credential{}, false, err
	}
	var c Credential
	if err := json.Unmarshal(b, &c); err != nil {
		return Credential{}, false, fmt.Errorf("%s is damaged: %v. Run: farm-node login %s", p.CredentialFile(agent), err, agent)
	}
	if c.Kind == KindCodexAuth {
		if _, err := os.Stat(filepath.Join(p.CodexHomeDir(), "auth.json")); err != nil {
			return Credential{}, false, nil
		}
	} else if strings.TrimSpace(c.Value) == "" {
		return Credential{}, false, nil
	}
	return c, true, nil
}

// SaveCredential writes credentials/<agent>.json (0600, directory 0700).
func SaveCredential(p Paths, agent string, c Credential) error {
	if err := os.MkdirAll(p.CredentialsDir(), 0o700); err != nil {
		return err
	}
	if err := os.Chmod(p.CredentialsDir(), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return WriteFileAtomic(p.CredentialFile(agent), b, 0o600)
}

// DeleteCredential removes the stored sign-in (and codex-home for codex).
func DeleteCredential(p Paths, agent string) error {
	if err := os.Remove(p.CredentialFile(agent)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if agent == "codex" {
		return os.RemoveAll(p.CodexHomeDir())
	}
	return nil
}
