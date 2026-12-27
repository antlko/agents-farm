package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/harness"
)

var agentNames = []string{"claude", "codex"}

func validAgent(s string) bool {
	for _, n := range agentNames {
		if s == n {
			return true
		}
	}
	return false
}

// agentOrLocal opens the worker and says whether name is an agent or the name of a
// local model profile (its key is stored under that name). For an agent it opens
// nothing yet.
func (a *app) isLocalProfile(s *session, name string) bool {
	p, ok := s.cfg.Profiles[name]
	return ok && p.Local()
}

func badAgent(s string) *userError {
	return usageErr(fmt.Sprintf("Unknown agent %q. Use claude, codex, or the name of a local model profile (farm-node setup --local-url ...).", s), "Example: farm-node login claude")
}

const subscriptionNotice = `Before you use a subscription

  Anthropic documents "claude setup-token" for scripts and CI. Its consumer terms,
  however, ban automated access other than with an API key, and its legal page says
  third parties may not route other people's requests through a subscription.
  Whether an owner's own unattended queue is allowed is NOT settled by those texts.
  For OpenAI no rule either way was found.

  If you continue: the token stays on this machine only; this worker runs one step at
  a time for it; and only your own tasks use it. If you are unsure, use an API key.
`

func (a *app) cmdLogin() *cobra.Command {
	var fromStdin, acceptOdd bool
	cmd := &cobra.Command{
		Use:   "login <agent>",
		Short: "Sign in an agent (claude or codex), or store the key of a local model, on this worker",
		Long: `Store the credential an agent needs. Only the worker keeps it (in
~/.farm-node/credentials, readable only by you); the server learns just "signed in" or not.
Signing in again replaces the stored sign-in, for example to switch to another subscription.
farm-node never reads ~/.claude, ~/.codex or the Keychain.

An API key is recommended: create a dedicated key with a spending cap. A subscription is
possible after a notice and a typed "yes".

A local model (farm-node setup --local-url ...) needs a key only when its server asks for one:
farm-node login local   (the name is the profile's name). Piped: printf %s "$KEY" | farm-node login local --key-from-stdin

Without a terminal (scripts): printf %s "$KEY" | farm-node login claude --key-from-stdin`,
		Example: `  farm-node login claude
  farm-node login codex
  printf %s "$KEY" | farm-node login claude --key-from-stdin`,
		Args: argsRange(1, 1, "an agent name (claude or codex)"),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.open()
			if err != nil {
				if !validAgent(args[0]) {
					return badAgent(args[0])
				}
				return err
			}
			defer s.Close()
			if !validAgent(args[0]) && !a.isLocalProfile(s, args[0]) {
				return badAgent(args[0])
			}
			p := a.newPrompter(false)
			defer p.Close()
			return a.loginAgent(cmd.Context(), s, p, args[0], fromStdin, acceptOdd)
		},
	}
	cmd.Flags().BoolVar(&fromStdin, "key-from-stdin", false, "read an API key from standard input instead of asking")
	cmd.Flags().BoolVar(&acceptOdd, "accept-unusual-key", false, "with --key-from-stdin: store a claude value even if it does not look like a complete key")
	return cmd
}

func (a *app) cmdLogout() *cobra.Command {
	return &cobra.Command{
		Use:   "logout <agent>",
		Short: "Forget an agent's stored sign-in on this worker",
		Long: `Delete the credential stored for claude or codex. Tasks that need the agent will wait
until you sign in again. It only forgets the credential here; it does not revoke it at the
provider. To switch accounts, "farm-node login" alone is enough: it replaces the old one.`,
		Example: "  farm-node logout claude",
		Args:    argsRange(1, 1, "an agent name (claude or codex)"),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.open()
			if err != nil {
				if !validAgent(args[0]) {
					return badAgent(args[0])
				}
				return err
			}
			defer s.Close()
			if !validAgent(args[0]) && !a.isLocalProfile(s, args[0]) {
				return badAgent(args[0])
			}
			_, had, _ := config.LoadCredential(s.paths, args[0])
			if err := config.DeleteCredential(s.paths, args[0]); err != nil {
				return fail(ExitError, "Cannot delete the stored sign-in: "+err.Error(), "Delete "+s.paths.CredentialFile(args[0])+" by hand.")
			}
			a.forgetAgentState(s, args[0])
			if !had {
				a.printf("%s was not signed in on this worker. Nothing to do.\n", args[0])
				return nil
			}
			a.printf("Signed out %s. Steps that need it wait until you sign in again.\n", args[0])
			a.next("farm-node login " + args[0])
			return nil
		},
	}
}

// loginAgent runs the sign-in flow (also used by setup).
func (a *app) loginAgent(ctx context.Context, s *session, p *prompter, agent string, fromStdin, acceptOdd bool) error {
	var cred config.Credential
	switch {
	case fromStdin:
		all, _ := io.ReadAll(io.LimitReader(a.env.Stdin, 64<<10))
		key := cleanSecret(string(all)) // a wrapped value is joined
		hint := "Pipe the key in, for example: printf %s \"$KEY\" | farm-node login " + agent + " --key-from-stdin"
		if err := checkKey(key); err != nil {
			return fail(ExitUsage, err.Error(), hint)
		}
		if agent == "claude" && isSubscriptionToken(key) {
			return fail(ExitUsage, "That value is a subscription token (it starts with sk-ant-oat). A subscription needs a notice and a typed yes first, so it cannot be piped in.",
				"Run the interactive login and choose option 2: farm-node login claude")
		}
		if msg := suspiciousSecret(agent, key); msg != "" && !acceptOdd {
			return fail(ExitUsage, msg, "Copy the whole value and pipe it in again. If you are sure it is right, add --accept-unusual-key.")
		}
		cred = config.Credential{Kind: config.KindAPIKey, Value: key}
	case !p.Interactive():
		return fail(ExitUsage, "Cannot ask for the "+agent+" key: there is no terminal here.",
			"Pipe the key in: printf %s \"$KEY\" | farm-node login "+agent+" --key-from-stdin")
	case a.isLocalProfile(s, agent):
		a.println("The key of the model server (Strata shows it in its sharing or launch settings; other servers have their own). It is stored on this machine only.")
		key, err := a.readSecretChecked(p, agent, "Paste the key")
		if err != nil {
			return err
		}
		cred = config.Credential{Kind: config.KindAPIKey, Value: key}
	default:
		c, err := a.askCredential(ctx, s, p, agent)
		if err != nil {
			return err
		}
		cred = c
	}
	if err := config.SaveCredential(s.paths, agent, cred); err != nil {
		return fail(ExitError, "Cannot save the sign-in: "+err.Error(), "Check the permissions of "+s.paths.CredentialsDir())
	}
	a.forgetAgentState(s, agent)
	if pr, ok := s.cfg.Profiles[agent]; ok && pr.Local() && pr.Model == "" {
		// a server that wants a key could not be asked for its models before: ask now
		if w := a.pickLocalModel(ctx, s, agent); w != "" {
			a.println(w)
		} else {
			a.println("      A running worker reads the model when it restarts: farm-node service stop && farm-node service start")
		}
	}
	kind := "a key"
	if cred.Subscription() {
		kind = "a subscription"
	}
	a.printf("Stored %s for %s in %s, readable only by you. It is checked when the first task runs.\n", kind, agent, s.paths.CredentialsDir())
	if cred.Subscription() {
		a.println("This worker now runs one step at a time for this profile.")
	}
	a.next("farm-node doctor")
	return nil
}

// forgetAgentState drops what was learned about the previous credential. A
// usage limit or a rejected sign-in belongs to that account, not the next one.
func (a *app) forgetAgentState(s *session, agent string) {
	for name, pr := range s.cfg.Profiles {
		if pr.Harness == agent && !pr.Local() || name == agent {
			_ = s.st.SetSignInRequired(name, false)
			_ = s.st.ClearLimit(name)
			_ = s.st.ClearLimits(name)
		}
	}
}

// suspiciousSecret says why a claude value looks cut off or wrong ("" if it
// looks fine). Length is only a lower bound: real keys differ in length.
func suspiciousSecret(agent, v string) string {
	if agent != "claude" {
		return ""
	}
	if !strings.HasPrefix(v, "sk-ant-") {
		return fmt.Sprintf("That value (%d characters) does not start with sk-ant-, so it does not look like a Claude key or token. It may be cut off or the wrong text.", len(v))
	}
	if len(v) < 90 {
		return fmt.Sprintf("That value is only %d characters, which is too short for a Claude key or token. It looks cut off: a long token that wraps over two lines in the terminal is often copied only up to the line break.", len(v))
	}
	return ""
}

// readSecretChecked asks for a secret and, for claude, lets the user paste
// again when it looks cut off. An empty answer gives up.
func (a *app) readSecretChecked(p *prompter, agent, question string) (string, error) {
	for try := 0; try < 3; try++ {
		v, err := p.Secret(question)
		if err != nil {
			return "", fail(ExitError, "Could not read the value.", "Run again: farm-node login "+agent)
		}
		if err := checkKey(v); err != nil {
			return "", fail(ExitUsage, err.Error(), "Run again: farm-node login "+agent)
		}
		msg := suspiciousSecret(agent, v)
		if msg == "" {
			return v, nil
		}
		p.Say("\n%s\nCopy the whole value (select from the first to the last character, even over several lines) and paste it again.\nPress Enter on an empty paste to give up.\n", msg)
		question = "Paste again"
	}
	return "", fail(ExitUsage, "The value still does not look complete. Nothing was stored.", "Run again: farm-node login "+agent)
}

const (
	prefixOAuthToken = "sk-ant-oat"
	prefixAPIKey     = "sk-ant-api"
)

func isSubscriptionToken(v string) bool { return strings.HasPrefix(v, prefixOAuthToken) }

func checkKey(k string) error {
	switch {
	case k == "":
		return fmt.Errorf("The key is empty.")
	case strings.ContainsAny(k, " \t\r\n"):
		return fmt.Errorf("The key must be a single word without spaces.")
	case len(k) < 8:
		return fmt.Errorf("That is too short to be a key.")
	}
	return nil
}

func (a *app) askCredential(ctx context.Context, s *session, p *prompter, agent string) (config.Credential, error) {
	p.Say("\nSign in %s on this worker\n\n", agent)
	p.Say("  1) API key (recommended). Starts with sk-ant-api. Create a dedicated key with a spending cap, and use test keys only.\n")
	if agent == "claude" {
		p.Say("  2) Claude subscription (Pro or Max) through a token from `claude setup-token`. It starts with sk-ant-oat.\n")
	} else {
		p.Say("  2) ChatGPT subscription through `codex login --device-auth` in the runner image.\n")
	}
	choice, err := p.Ask("Choose 1 or 2", "1")
	if err != nil {
		return config.Credential{}, fail(ExitError, "No answer received.", "Run again: farm-node login "+agent)
	}
	if choice == "2" {
		if agent == "claude" {
			return a.askClaudeSubscription(p, "")
		}
		if !a.confirmSubscription(p) {
			return config.Credential{}, fail(ExitError, "Not continued. No sign-in was stored.", "Use an API key: farm-node login "+agent)
		}
		return a.codexDeviceLogin(ctx, s)
	}
	for {
		key, err := a.readSecretChecked(p, agent, "Paste the API key")
		if err != nil {
			return config.Credential{}, err
		}
		if agent == "claude" && isSubscriptionToken(key) {
			p.Say("\nThat value starts with sk-ant-oat: it is a subscription token from `claude setup-token`, not an API key. Claude rejects it as an API key, so it can only be used as a subscription.\n")
			c, err := a.askClaudeSubscription(p, key)
			if err == nil {
				return c, nil
			}
			if !errors.Is(err, errNotContinued) {
				return config.Credential{}, err
			}
			p.Say("Nothing was stored. You can paste an API key (starts with sk-ant-api) instead, or press Enter on an empty paste to give up.\n")
			continue
		}
		return config.Credential{Kind: config.KindAPIKey, Value: key}, nil
	}
}

var errNotContinued = errors.New("not continued")

func (a *app) confirmSubscription(p *prompter) bool {
	p.Say("\n%s\n", subscriptionNotice)
	ans, err := p.Ask("Type yes to continue with a subscription", "no")
	return err == nil && strings.ToLower(ans) == "yes"
}

// askClaudeSubscription shows the notice and asks for yes, then stores the
// token (given already, or pasted). A pasted API key is stored as an API key.
func (a *app) askClaudeSubscription(p *prompter, given string) (config.Credential, error) {
	if !a.confirmSubscription(p) {
		if given != "" {
			return config.Credential{}, errNotContinued
		}
		return config.Credential{}, fail(ExitError, "Not continued. No sign-in was stored.", "Use an API key: farm-node login claude")
	}
	tok := given
	if tok == "" {
		p.Say("\nOn any machine with Claude Code installed, run:  claude setup-token\nIt prints a long token (starts with sk-ant-oat) that may wrap over two lines. Select all of it and paste it here.\n")
		var err error
		tok, err = a.readSecretChecked(p, "claude", "Token")
		if err != nil {
			return config.Credential{}, err
		}
		if strings.HasPrefix(tok, prefixAPIKey) {
			p.Say("\nThat value starts with sk-ant-api: it is an API key, not a subscription token. It is stored as an API key.\n")
			return config.Credential{Kind: config.KindAPIKey, Value: tok}, nil
		}
	}
	return config.Credential{Kind: config.KindOAuthToken, Value: tok}, nil
}

// codexLoginArgs is the docker command that runs `codex login --device-auth`
// with a farm-owned CODEX_HOME (spec 7.4). Nothing else is mounted.
func codexLoginArgs(image, codexHome string, uid, gid int) []string {
	return []string{"run", "-it", "--rm", "--init", "--user", strconv.Itoa(uid) + ":" + strconv.Itoa(gid),
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"-e", "HOME=/tmp", "-e", "CODEX_HOME=" + harness.CodexHomeMount,
		"-v", codexHome + ":" + harness.CodexHomeMount, image, "codex", "login", "--device-auth"}
}

func (a *app) codexDeviceLogin(ctx context.Context, s *session) (config.Credential, error) {
	image := a.runnerImage(s.cfg)
	switch ok, err := a.env.Docker.ImageExists(ctx, image); {
	case err != nil:
		return config.Credential{}, fail(ExitError, "Docker did not answer: "+err.Error(), "Start Docker, then run again: farm-node login codex")
	case !ok:
		return config.Credential{}, fail(ExitError, "The runner image is not available yet, and the Codex login runs in it.", "Build it first: farm-node setup")
	}
	if err := os.MkdirAll(s.paths.CodexHomeDir(), 0o700); err != nil {
		return config.Credential{}, fail(ExitError, "Cannot create "+s.paths.CodexHomeDir()+": "+err.Error(), "")
	}
	a.println("\nStarting `codex login --device-auth` in the runner image. Follow its instructions (open the link, enter the code).")
	if err := a.env.RunInteractive("docker", codexLoginArgs(image, s.paths.CodexHomeDir(), os.Getuid(), os.Getgid())...); err != nil {
		return config.Credential{}, fail(ExitError, "The Codex login did not finish: "+err.Error(), "Run again: farm-node login codex")
	}
	if fi, err := os.Lstat(s.paths.CodexHomeDir() + "/auth.json"); err != nil || !fi.Mode().IsRegular() {
		return config.Credential{}, fail(ExitError, "Codex did not leave a login behind.", "Run again: farm-node login codex")
	}
	return config.Credential{Kind: config.KindCodexAuth}, nil
}
