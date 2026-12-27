package doctor

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/protocol"
)

// Probe is what a container sees of a local model server.
type Probe struct {
	Ran     bool     // the probe script ran to its end (false: Docker could not start it)
	Reached bool     // an HTTP answer came back
	Status  int      // HTTP status of GET /v1/models
	Models  []string // model ids from /v1/models (only plain names)
	// Listed: the answer was 2xx and its body was a model list ({"data": [...]}),
	// possibly an empty one. False when the list could not be read (an error status,
	// another shape, a body cut at the size limit): then nothing is known about models.
	Listed bool
	Total  int    // entries of the list, plain names or not (valid when Listed)
	Err    string // why there was no answer (curl's words, cleaned)
	// Extra is the HTTP status of POST to the path the profile's program needs
	// besides /v1/models: /v1/responses for Codex, /v1/messages for Claude Code
	// (0: not asked). 404 means the server does not serve it.
	Extra int
}

// ExtraPath is the path a harness needs besides /v1/models ("" for none).
func ExtraPath(harness string) string {
	switch harness {
	case protocol.HarnessCodex:
		return "/v1/responses"
	case protocol.HarnessClaude:
		return "/v1/messages"
	}
	return ""
}

const probeMax = 262144

// probeScript is run by sh in the container: the URL is $1, the key comes from the
// environment (never argv), $2 (a path) is asked with an empty POST. Bodies are
// capped (curl --max-filesize, head -c) and written to a small tmpfs.
const probeScript = `k="${FARM_LOCAL_API_KEY:-strata-local}"
curl -sS -m 8 --max-filesize 262144 -o /tmp/b -H "Authorization: Bearer $k" -w '@@%{http_code}\n' "$1/v1/models" 2>/tmp/e
echo "@@curl=$?"
head -c 262144 /tmp/b 2>/dev/null; echo
head -c 300 /tmp/e 2>/dev/null; echo
if [ -n "$2" ]; then curl -sS -m 8 --max-filesize 262144 -o /dev/null -X POST -H 'content-type: application/json' -H "Authorization: Bearer $k" -d '{}' -w '@@extra=%{http_code}\n' "$1$2" 2>/dev/null; fi
exit 0`

// Clean removes control characters, direction marks and other unprintable
// text from a string that came from a server, and cuts it to max runes.
func Clean(s string, max int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if r == '\n' || r == '\t' {
			r = ' '
		}
		if !unicode.IsPrint(r) {
			continue
		}
		if n++; n > max {
			b.WriteString("...")
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// ParseProbe reads the output of probeScript. A model id is kept only when it is a
// plain name (it may be printed and put into a command later).
func ParseProbe(out string) Probe {
	var p Probe
	if len(out) > probeMax*2 {
		out = out[:probeMax*2]
	}
	var body []string
	code, curl := "", -1
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(l, "@@curl="):
			curl, _ = strconv.Atoi(strings.TrimPrefix(l, "@@curl="))
			p.Ran = true
		case strings.HasPrefix(l, "@@extra="):
			p.Extra, _ = strconv.Atoi(strings.TrimPrefix(l, "@@extra="))
		case strings.HasPrefix(l, "@@"):
			code = strings.TrimPrefix(l, "@@")
		default:
			body = append(body, l)
		}
	}
	if curl != 0 {
		p.Err = Clean(strings.Join(body, " "), 200)
		if p.Err == "" {
			p.Err = "curl exit code " + strconv.Itoa(curl)
		}
		return p
	}
	p.Reached = true
	p.Status, _ = strconv.Atoi(code)
	var m struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal([]byte(strings.Join(body, "\n")), &m) == nil {
		p.Listed = m.Data != nil && p.Status >= 200 && p.Status < 300
		p.Total = len(m.Data)
		for _, d := range m.Data {
			if config.ValidateModelName(d.ID) == nil {
				p.Models = append(p.Models, d.ID)
			}
		}
	}
	return p
}

// Down reports whether the server cannot serve now: nothing answered, or it
// answered with a server error (5xx). A server that has no model loaded often
// says so with such an error instead of an empty list, and a profile must not
// stay ready then. Client errors (401, 403, 404) are not "down": they are a key
// or an address to fix, which doctor says.
func (p Probe) Down() bool { return !p.Reached || p.Status >= 500 }

// Missing reports whether a local profile's model is certainly not on the server:
// the server answered with a readable list that lacks the pinned model, or (auto)
// is empty. False when the list could not be read or the server did not answer:
// the profile is then not flagged.
func (p Probe) Missing(prof config.Profile) bool {
	if !p.Reached || p.Status < 200 || p.Status >= 300 {
		return false
	}
	if prof.AutoModel() {
		return p.Listed && p.Total == 0
	}
	if prof.Model == "" || !(p.Listed || len(p.Models) > 0) {
		return false
	}
	for _, m := range p.Models {
		if m == prof.Model {
			return false
		}
	}
	return true
}

// ProbeEndpoint asks the server from a throwaway container of the runner image,
// the path the steps will use. extra is a path to ask with an empty POST ("" for none).
func ProbeEndpoint(ctx context.Context, d *container.Docker, image string, p config.Profile, key string, extra string) Probe {
	env := map[string]string{}
	if key != "" {
		env[harness.LocalKeyEnv] = key
	}
	cctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	_, out, err := d.RunOnce(cctx, container.RunSpec{Image: image, Entrypoint: "sh",
		Args: []string{"-c", probeScript, "sh", p.Endpoint, extra}, Env: env, AddHosts: harness.LocalAddHosts(p),
		CPUs: 1, MemoryMB: 128, PidsLimit: 32, Tmpfs: []string{"/tmp:size=2m"},
		NoNewPrivs: true, DropAllCaps: true})
	if err != nil {
		return Probe{Err: Clean(err.Error(), 200)}
	}
	return ParseProbe(out)
}

// Explain turns a probe into a doctor line for a profile: a message and, when
// something is wrong, how to fix it. The names are the ones the dashboard uses.
func Explain(p config.Profile, name string, pr Probe, hasKey bool) (msg, fix string, ok bool) {
	switch {
	case !pr.Reached:
		fix = "Start the model server (Ollama, LM Studio, llama.cpp, vLLM, Strata or another: start it and load a model) and check the port in its settings. The address is " + p.Endpoint + ". "
		if strings.Contains(p.Endpoint, "host.docker.internal") {
			fix += "A model on this machine needs Docker Desktop (Windows, macOS), or Docker Engine on Linux with the server listening on the network (a server bound to 127.0.0.1 is not reachable from a container there). For a model on another machine use that machine's address and make that server listen on the network (Ollama: OLLAMA_HOST=0.0.0.0; Strata: Share with other devices; others: start it on 0.0.0.0), with a key if it supports one."
		} else {
			fix += "If the model is on another machine, check that the server listens on the network and not only on 127.0.0.1 (Ollama: OLLAMA_HOST=0.0.0.0; Strata: Share with other devices), that the address is its IP or Tailscale name, and that the port is allowed in its firewall (Windows Firewall)."
		}
		return "Cannot reach " + p.Endpoint + " from a container (" + Clean(pr.Err, 120) + ")", fix, false
	case pr.Status == 401:
		if hasKey {
			return p.Endpoint + " rejected the key", "Store the right key: farm-node login " + name, false
		}
		return p.Endpoint + " needs a key", "Run: farm-node login " + name, false
	case pr.Status >= 400:
		fix = "Check the address: it must be the root of the server, without /v1, and the server must be an OpenAI-compatible one."
		if pr.Status == 403 {
			fix = "The server refused access (403). Check that the key is the right one (farm-node login " + name + ") and that sharing allows this machine."
		}
		return fmt.Sprintf("%s answered %d to /v1/models", p.Endpoint, pr.Status), fix, false
	}
	if pr.Extra == 404 {
		switch p.Harness {
		case protocol.HarnessCodex:
			return p.Endpoint + " has no /v1/responses, which Codex needs",
				"This server has no /v1/responses (Ollama before 0.13.3 does not; LM Studio, llama.cpp, vLLM and Strata do). Use OpenCode or Claude Code for this server, or update it.", false
		case protocol.HarnessClaude:
			return p.Endpoint + " has no /v1/messages, which Claude Code needs",
				"This server does not speak the Anthropic format. Use OpenCode for it, or a server that serves /v1/messages (Ollama, LM Studio, llama.cpp, vLLM and Strata do).", false
		}
	}
	if p.AutoModel() {
		if len(pr.Models) == 0 {
			return "The server at " + p.Endpoint + " has no model loaded", "Load a model in the server (open its app and load one, or load it from the farm's LLM node page if the machine has one). Steps on " + name + " wait until one is loaded.", false
		}
		return "model " + pr.Models[0] + " (auto) answers at " + p.Endpoint, "", true
	}
	if p.Model != "" && pr.Missing(p) {
		if len(pr.Models) == 0 {
			return "The server at " + p.Endpoint + " lists no model, so " + p.Model + " is not loaded", "Load " + p.Model + " in the server (open its app, or use the farm's LLM node page if the machine has one). Steps on " + name + " wait until it is loaded, and start again by themselves.", false
		}
		sort.Strings(pr.Models)
		return "The server does not list the model " + p.Model, "Load it in the server (open its app, or use the farm's LLM node page if the machine has one), or use one it lists: " + strings.Join(pr.Models[:min(len(pr.Models), 5)], ", ") + ". Change the profile: farm-node setup --local-name " + name + " --local-model NAME. Steps wait until then.", false
	}
	return "model " + p.Model + " answers at " + p.Endpoint, "", true
}

// localChecks adds the doctor lines for the OpenCode image and the local
// profiles. Only for Docker that answers.
func (d *Deps) localChecks(ctx context.Context, add func(Check)) {
	if UsesOpenCode(d.Cfg) {
		tag := OpenCodeImage(d.Cfg)
		if ok, err := d.imageExists(ctx, tag); err == nil {
			if ok {
				add(okCheck("OpenCode image", tag))
			} else {
				add(Check{Code: "opencode_image_missing", Name: "OpenCode image", Level: Error,
					Message: "The OpenCode image " + tag + " is not on this machine.", Fix: "Run: farm-node setup", Blocking: false})
			}
		}
	}
	names := make([]string, 0)
	for n, p := range d.Cfg.Profiles {
		if p.Local() {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		p := d.Cfg.Profiles[n]
		c, hasKey, _ := config.LoadCredential(d.Paths, n)
		if p.Model == "" {
			fix := "Load a model in the server, then run: farm-node setup --local-name " + n + " --local-model NAME"
			if pr := d.probeFor(ctx, p, c.Value); pr.Reached && pr.Status == 401 {
				fix = "The server wants a key: run farm-node login " + n + " (it then picks the model)"
			} else if pr.Reached && len(pr.Models) > 0 {
				fix = "The server lists: " + strings.Join(pr.Models[:min(len(pr.Models), 8)], ", ") + ". Choose one: farm-node setup --local-name " + n + " --local-model NAME"
			}
			add(Check{Code: "local_model_missing", Name: "Local model " + n, Level: Warn, Message: n + " has no model yet, so it takes no steps.", Fix: fix})
			continue
		}
		msg, fix, ok := Explain(p, n, d.probeFor(ctx, p, c.Value), hasKey)
		if ok {
			add(okCheck("Local model "+n, msg))
		} else {
			add(Check{Code: "local_model_unreachable", Name: "Local model " + n, Level: Warn, Message: msg, Fix: fix})
		}
	}
}

func (d *Deps) probeFor(ctx context.Context, p config.Profile, key string) Probe {
	if d.Probe != nil {
		return d.Probe(ctx, BaseImage(d.Cfg), p, key)
	}
	return ProbeEndpoint(ctx, d.Docker, BaseImage(d.Cfg), p, key, ExtraPath(p.Harness))
}
