// Package llmapi serves the LLM node protocol:
// POST /api/llm/register and POST /api/llm/report. An LLM node is not a worker.
// These routes accept only an LLM node key (flk_...) or, for register, the
// one-time token (lreg_...); a worker key (fnk_...) or a browser session is
// never accepted here, and an LLM key is never accepted by the worker API.
package llmapi

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/crypt"
	"agent-farm/internal/events"
	"agent-farm/internal/httpx"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// EventLLMNode is the SSE event name (data: dto.HintLLMNode); the dto package has
// no constant for it.
const EventLLMNode = "llm_node"

// maxRegisterBytes is the body limit of register (the contract says 16 KB).
const maxRegisterBytes = 16 << 10

// API is the LLM node API.
type API struct {
	St  *store.Store
	Hub *events.Hub
	Now func() time.Time
}

type route struct {
	pattern string
	h       http.HandlerFunc
}

func (a *API) routes() []route {
	return []route{
		{"POST " + protocol.PathLLMRegister, a.register},
		{"POST " + protocol.PathLLMReport, a.node(a.report)},
	}
}

// Mount registers the routes on mux.
func (a *API) Mount(mux *http.ServeMux) {
	for _, r := range a.routes() {
		mux.HandleFunc(r.pattern, r.h)
	}
}

// Patterns lists the route patterns (for the auth-split test).
func (a *API) Patterns() []string {
	var out []string
	for _, r := range a.routes() {
		out = append(out, r.pattern)
	}
	return out
}

type nodeHandler func(w http.ResponseWriter, r *http.Request, n store.LLMNode)

// node authenticates a node key: the prefix is checked first, then the key is
// looked up in llm_nodes only, so a worker key never reaches the database.
func (a *API) node(h nodeHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || !strings.HasPrefix(tok, protocol.LLMKeyPrefix) {
			httpx.Err(w, dto.ErrUnauthorized, "An LLM node key is required. Connect the machine again in the dashboard: Control room > Connect worker > Only a model.", nil)
			return
		}
		n, err := a.St.Q().LLMNodeByKeyHash(r.Context(), crypt.Hash(tok))
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				httpx.Err(w, dto.ErrUnauthorized, "This LLM node key is not valid (the node may have been removed). Connect the machine again in the dashboard.", nil)
				return
			}
			httpx.FromError(w, err)
			return
		}
		h(w, r, n)
	}
}

func invalid(w http.ResponseWriter, field, msg string) {
	var f map[string]string
	if field != "" {
		f = map[string]string{field: msg}
	}
	httpx.Err(w, dto.ErrInvalid, msg, f)
}

// cleanName trims the name and rejects what cannot be a name; ok is false then.
func cleanName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > protocol.LLMNameMaxBytes || !utf8.ValidString(name) {
		return "", false
	}
	for _, r := range name {
		if r < 32 || r == 127 {
			return "", false
		}
	}
	return name, true
}

func tooLong(ss ...string) bool {
	for _, s := range ss {
		if len(s) > protocol.MaxLLMString || !utf8.ValidString(s) {
			return true
		}
	}
	return false
}

func (a *API) register(w http.ResponseWriter, r *http.Request) {
	var req protocol.LLMRegisterRequest
	if !httpx.Read(w, r, &req, maxRegisterBytes) {
		return
	}
	if !strings.HasPrefix(req.Token, protocol.LLMTokenPrefix) {
		httpx.Err(w, dto.ErrUnauthorized, "That is not an LLM node registration token. Create one in the dashboard: Control room > Connect worker > Only a model.", nil)
		return
	}
	name, ok := cleanName(req.Name)
	if !ok {
		invalid(w, "name", "Use a name of 1 to 60 bytes without control characters.")
		return
	}
	if tooLong(req.OS, req.Arch, req.Version) {
		invalid(w, "", "The os, arch and version must be valid text of at most 200 bytes each.")
		return
	}
	var resp protocol.LLMRegisterResponse
	var herr func()
	// The free name is looked up and taken in one transaction, but a rename (or a
	// registration on another server process) can still win the same name in
	// between. The transaction is then rolled back whole (the token is not used):
	// try again with the next free name, then say so plainly.
	var err error
	for try := 0; try < 5; try++ {
		herr = nil
		err = a.St.FlowTx(r.Context(), func(q store.Q) error {
			now := a.Now()
			row, err := q.LLMNodeByTokenHash(r.Context(), crypt.Hash(req.Token))
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					herr = func() {
						httpx.Err(w, dto.ErrUnauthorized, "This registration token is not known. Create a new one in the dashboard: Control room > Connect worker > Only a model.", nil)
					}
					return nil
				}
				return err
			}
			switch {
			case row.UsedAt != nil:
				herr = func() {
					httpx.Err(w, protocol.ErrTokenUsed, "This registration token was already used. Create a new one in the dashboard: Control room > Connect worker > Only a model.", nil)
				}
				return nil
			case row.TokenExpiresAt == nil || !now.Before(*row.TokenExpiresAt):
				herr = func() {
					httpx.Err(w, protocol.ErrTokenExpired, "This registration token expired. Create a new one in the dashboard: Control room > Connect worker > Only a model.", nil)
				}
				return nil
			}
			free, err := q.FreeLLMName(r.Context(), name)
			if err != nil {
				return err
			}
			key := crypt.Token(protocol.LLMKeyPrefix)
			info, _ := json.Marshal(store.LLMInfo{OS: req.OS, Arch: req.Arch, Version: req.Version})
			n, err := q.RegisterLLMNode(r.Context(), row.ID, free, crypt.Hash(key), info, now)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) { // lost a race: the token was just used
					herr = func() {
						httpx.Err(w, protocol.ErrTokenUsed, "This registration token was already used. Create a new one in the dashboard: Control room > Connect worker > Only a model.", nil)
					}
					return nil
				}
				return err
			}
			resp = protocol.LLMRegisterResponse{ID: n.ID, Name: n.Name, NodeKey: key}
			return nil
		})
		if !errors.Is(err, store.ErrDuplicate) {
			break
		}
	}
	if errors.Is(err, store.ErrDuplicate) {
		httpx.Err(w, dto.ErrWrongState, "Another machine took that name at the same moment. Run setup again; the token has not been used.", nil)
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if herr != nil {
		herr()
		return
	}
	a.Hub.Publish(EventLLMNode, dto.HintLLMNode{ID: resp.ID})
	httpx.JSON(w, http.StatusCreated, resp)
}

// okEfforts: nothing (not known), or some of the levels, each at most once.
func okEfforts(l []string) bool {
	for i, e := range l {
		if !slices.Contains(protocol.LLMEfforts, e) || slices.Contains(l[:i], e) {
			return false
		}
	}
	return true
}

func okNum(p *float64) bool { return p == nil || (!math.IsNaN(*p) && !math.IsInf(*p, 0) && *p >= 0) }

// validate returns "" when the report is within the contract, else the reason.
func validate(rep protocol.LLMReportRequest) string {
	switch rep.Host {
	case protocol.HostOK, protocol.HostNotRunning, protocol.HostUnexpected, protocol.HostNeedsKey:
	default:
		return "host must be ok, not_running, unexpected or needs_key."
	}
	if !protocol.ValidHostKind(rep.HostKind) {
		return "host_kind must be strata, ollama or openai."
	}
	if !okNum(rep.VRAMUsedGB) || !okNum(rep.VRAMTotalGB) || !okNum(rep.RAMUsedGB) || !okNum(rep.RAMTotalGB) {
		return "The memory numbers must be finite and not negative, or null."
	}
	if len(rep.Loaded) > protocol.MaxLLMModels || len(rep.Installed) > protocol.MaxLLMModels {
		return "Too many models in the report."
	}
	for _, m := range rep.Loaded {
		if tooLong(m.Model, m.APIModelID, m.Label, m.Status) || (m.Context != nil && *m.Context < 0) || (m.AskedContext != nil && *m.AskedContext < 0) {
			return "A loaded model has a value that is too long or negative."
		}
		if !okEfforts(m.Efforts) {
			return "efforts must be null or some of low, medium, high, xhigh, max, each once."
		}
	}
	for _, m := range rep.Installed {
		if tooLong(m.Model, m.Name) || !okNum(m.DiskGB) {
			return "An installed model has a value that is too long or negative."
		}
		if !okEfforts(m.Efforts) {
			return "efforts must be null or some of low, medium, high, xhigh, max, each once."
		}
	}
	if rep.Share.State != protocol.ShareOn && rep.Share.State != protocol.ShareOff {
		return "share.state must be on or off."
	}
	if tooLong(rep.Share.URL) {
		return "share.url is too long."
	}
	if c := rep.Command; c != nil {
		switch c.State {
		case protocol.LLMCmdRunning, protocol.LLMCmdDone, protocol.LLMCmdFailed:
		default:
			return "command.state must be running, done or failed."
		}
		if c.ID < 1 || tooLong(c.Message) {
			return "The command has a bad id or a message that is too long."
		}
	}
	return ""
}

func (a *API) report(w http.ResponseWriter, r *http.Request, n store.LLMNode) {
	r.Body = http.MaxBytesReader(w, r.Body, protocol.MaxLLMReportBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var rep protocol.LLMReportRequest
	if err := dec.Decode(&rep); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			httpx.Err(w, dto.ErrTooLarge, "The report is too large.", nil)
			return
		}
		invalid(w, "", "The report is not valid JSON for this call.")
		return
	}
	if dec.More() {
		invalid(w, "", "The report is not valid JSON for this call.")
		return
	}
	if msg := validate(rep); msg != "" {
		invalid(w, "", msg)
		return
	}
	rep = protocol.EnsureLLMReport(rep)
	now := a.Now()
	wasOnline := store.LLMOnline(n, now)
	oldCmd := store.ParseLLMCommand(n.Command)
	changed := !wasOnline || !reflect.DeepEqual(store.ParseLLMReport(n.Report), rep)
	give, closedTask, err := a.St.LLMReportTask(r.Context(), n.ID, rep, now)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if changed || give != nil || oldCmd.Active() {
		a.Hub.Publish(EventLLMNode, dto.HintLLMNode{ID: n.ID})
	}
	if closedTask != 0 {
		a.Hub.Publish(dto.EventTask, dto.HintTask{ID: closedTask})
	}
	httpx.JSON(w, http.StatusOK, protocol.LLMReportResponse{Command: give})
}
