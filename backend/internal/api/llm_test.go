package api_test

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/llmnode"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

var httpPlain = http.Client{}

// llmClient is an LLM node speaking the protocol over HTTP.
type llmClient struct {
	e    *env
	key  string
	id   int64
	name string
}

func (e *env) newLLM(name string) *llmClient {
	e.t.Helper()
	var tok dto.LLMTokenCreated
	e.mustStatus(e.browser("POST", "/api/llm-tokens", nil), 201).JSON(&tok)
	var reg protocol.LLMRegisterResponse
	e.mustStatus(e.req(&httpPlain, "POST", protocol.PathLLMRegister,
		protocol.LLMRegisterRequest{Token: tok.Token, Name: name, OS: "windows", Arch: "amd64", Version: "0.1.0"}, map[string]string{"Origin": ""}), 201).JSON(&reg)
	if !strings.HasPrefix(reg.NodeKey, protocol.LLMKeyPrefix) {
		e.t.Fatalf("node key %q has the wrong prefix", reg.NodeKey)
	}
	return &llmClient{e: e, key: reg.NodeKey, id: reg.ID, name: reg.Name}
}

func (n *llmClient) raw(method, path string, body any, hdr map[string]string) resp {
	n.e.t.Helper()
	h := map[string]string{"Authorization": "Bearer " + n.key, "Origin": ""}
	for k, v := range hdr {
		h[k] = v
	}
	return n.e.req(&httpPlain, method, path, body, h)
}

func (n *llmClient) report(rep protocol.LLMReportRequest) resp {
	n.e.t.Helper()
	return n.raw("POST", protocol.PathLLMReport, rep, nil)
}

func (n *llmClient) mustReport(rep protocol.LLMReportRequest) *protocol.LLMCommand {
	n.e.t.Helper()
	var out protocol.LLMReportResponse
	n.e.mustStatus(n.report(rep), 200).JSON(&out)
	return out.Command
}

func (n *llmClient) node() dto.LLMNode {
	n.e.t.Helper()
	var out dto.LLMNode
	n.e.mustStatus(n.e.browser("GET", "/api/llm-nodes/"+itoa(n.id), nil), 200).JSON(&out)
	return out
}

func (n *llmClient) load(model string) resp {
	return n.e.browser("POST", "/api/llm-nodes/"+itoa(n.id)+"/load", dto.LLMLoadRequest{Model: model})
}

func errCode(r resp) string {
	var b dto.ErrorBody
	r.JSON(&b)
	return b.Error
}

func f64(v float64) *float64 { return &v }

func goodReport() protocol.LLMReportRequest {
	return protocol.LLMReportRequest{
		Host: protocol.HostOK, HostKind: protocol.HostStrata, VRAMUsedGB: f64(9.4), VRAMTotalGB: f64(12), RAMUsedGB: f64(18), RAMTotalGB: f64(32),
		Loaded:    []protocol.LLMLoaded{{Model: "m1", APIModelID: "m1", Label: "M1", Status: "ready", Context: ptr(32768)}},
		Installed: []protocol.LLMInstalled{{Model: "m1", Name: "M1", Ready: true, DiskGB: f64(17.5)}, {Model: "m2", Name: "M2", Ready: true}, {Model: "m3", Ready: false}},
		Share:     protocol.LLMShare{URL: "http://192.168.1.20:8792", State: protocol.ShareOn},
	}
}

func TestLLMAuthSeparation(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	llm := e.newLLM("pc")
	wk := e.newWorker("builder")

	// a worker key is not an LLM key, and the other way round
	if c := errCode(e.mustStatus(wk.raw("POST", protocol.PathLLMReport, goodReport(), map[string]string{"Origin": ""}), 401)); c != dto.ErrUnauthorized {
		t.Errorf("worker key on the LLM API: %q", c)
	}
	e.mustStatus(e.req(&httpPlain, "POST", protocol.PathHeartbeat, protocol.HeartbeatRequest{State: "ready"},
		map[string]string{"Authorization": "Bearer " + llm.key, protocol.HeaderProtocol: "1"}), 401)
	// no key, a wrong key, a session alone
	e.mustStatus(e.req(&httpPlain, "POST", protocol.PathLLMReport, goodReport(), map[string]string{"Origin": ""}), 401)
	e.mustStatus(llm.raw("POST", protocol.PathLLMReport, goodReport(), map[string]string{"Authorization": "Bearer flk_unknown"}), 401)
	e.mustStatus(e.req(e.web, "POST", protocol.PathLLMReport, goodReport(), map[string]string{"Origin": e.srv.URL}), 401)
	// an LLM key does not open the dashboard
	e.mustStatus(e.req(&httpPlain, "GET", "/api/llm-nodes", nil, map[string]string{"Authorization": "Bearer " + llm.key}), 401)
	e.mustStatus(e.req(&httpPlain, "GET", "/api/workers", nil, map[string]string{"Authorization": "Bearer " + llm.key}), 401)
	// a worker registration token does not register an LLM node, and an LLM token does not register a worker
	var wt dto.WorkerTokenCreated
	e.mustStatus(e.browser("POST", "/api/worker-tokens", nil), 201).JSON(&wt)
	e.mustStatus(e.req(&httpPlain, "POST", protocol.PathLLMRegister, protocol.LLMRegisterRequest{Token: wt.Token, Name: "x"}, map[string]string{"Origin": ""}), 401)
	var lt dto.LLMTokenCreated
	e.mustStatus(e.browser("POST", "/api/llm-tokens", nil), 201).JSON(&lt)
	e.mustStatus(e.req(&httpPlain, "POST", protocol.PathRegister, protocol.RegisterRequest{Token: lt.Token, Name: "x"},
		map[string]string{protocol.HeaderProtocol: "1", "Origin": ""}), 401)
	// the token is still good for an LLM node after that
	e.mustStatus(e.req(&httpPlain, "POST", protocol.PathLLMRegister, protocol.LLMRegisterRequest{Token: lt.Token, Name: "second"}, map[string]string{"Origin": ""}), 201)
	// dashboard routes need a session and the Origin
	e.mustStatus(e.req(newBrowser(), "GET", "/api/llm-nodes", nil, nil), 401)
	e.mustStatus(e.req(e.web, "POST", "/api/llm-tokens", nil, map[string]string{"Origin": "https://evil.example"}), 403)
	if len(e.app.LLMPatterns()) != 2 {
		t.Errorf("LLM node routes: %v", e.app.LLMPatterns())
	}
}

func TestLLMTokenUsedExpiredRevoked(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	reg := func(token, name string) resp {
		return e.req(&httpPlain, "POST", protocol.PathLLMRegister, protocol.LLMRegisterRequest{Token: token, Name: name, OS: "windows", Arch: "amd64", Version: "1"}, map[string]string{"Origin": ""})
	}
	var tok dto.LLMTokenCreated
	e.mustStatus(e.browser("POST", "/api/llm-tokens", nil), 201).JSON(&tok)
	if !strings.HasPrefix(tok.Token, protocol.LLMTokenPrefix) || !strings.Contains(tok.Command, e.srv.URL+"/install-llm.ps1") || !strings.Contains(tok.Command, tok.Token) {
		t.Fatalf("token or command: %+v", tok)
	}
	var st dto.LLMTokenStatus
	e.mustStatus(e.browser("GET", "/api/llm-tokens/"+itoa(tok.ID), nil), 200).JSON(&st)
	if st.Status != dto.TokenWaiting || st.Node != nil {
		t.Fatalf("waiting: %+v", st)
	}
	// a waiting token is not a node
	var list []dto.LLMNode
	e.mustStatus(e.browser("GET", "/api/llm-nodes", nil), 200).JSON(&list)
	if len(list) != 0 || strings.TrimSpace(string(e.browser("GET", "/api/llm-nodes", nil).Body)) != "[]" {
		t.Fatalf("list before registering: %+v", list)
	}
	e.mustStatus(e.browser("GET", "/api/llm-nodes/"+itoa(tok.ID), nil), 404)

	// bad fields do not use the token up
	e.mustStatus(reg(tok.Token, "  "), 400)
	e.mustStatus(reg(tok.Token, strings.Repeat("a", protocol.LLMNameMaxBytes+1)), 400)
	e.mustStatus(reg(tok.Token, "bad\x01name"), 400)
	if c := errCode(e.mustStatus(e.req(&httpPlain, "POST", protocol.PathLLMRegister, protocol.LLMRegisterRequest{Token: tok.Token, Name: "ok", OS: strings.Repeat("w", 201)}, map[string]string{"Origin": ""}), 400)); c != dto.ErrInvalid {
		t.Errorf("long os: %q", c)
	}
	e.mustStatus(e.req(&httpPlain, "POST", protocol.PathLLMRegister, `{"token":"lreg_`+strings.Repeat("x", 17<<10)+`"}`, map[string]string{"Origin": ""}), 413)

	var rr protocol.LLMRegisterResponse
	e.mustStatus(reg(tok.Token, " pc "), 201).JSON(&rr)
	if rr.Name != "pc" || rr.ID != tok.ID {
		t.Fatalf("registered: %+v", rr)
	}
	// used
	if c := errCode(e.mustStatus(reg(tok.Token, "again"), 401)); c != protocol.ErrTokenUsed {
		t.Errorf("used token: %q", c)
	}
	e.mustStatus(e.browser("GET", "/api/llm-tokens/"+itoa(tok.ID), nil), 200).JSON(&st)
	if st.Status != dto.TokenUsed || st.Node == nil || st.Node.Name != "pc" {
		t.Fatalf("used: %+v", st)
	}
	// a name clash is resolved with a suffix, never an error
	if n2 := e.newLLM("pc"); n2.name != "pc-2" {
		t.Errorf("second pc: %q", n2.name)
	}
	// unknown and not-LLM tokens
	e.mustStatus(reg("lreg_nothing", "x"), 401)
	e.mustStatus(reg("reg_nothing", "x"), 401)
	e.mustStatus(reg("", "x"), 401)

	// expired
	var old dto.LLMTokenCreated
	e.mustStatus(e.browser("POST", "/api/llm-tokens", nil), 201).JSON(&old)
	e.k.Clock.Advance(61 * time.Minute)
	if c := errCode(e.mustStatus(reg(old.Token, "late"), 401)); c != protocol.ErrTokenExpired {
		t.Errorf("expired token: %q", c)
	}
	e.mustStatus(e.browser("GET", "/api/llm-tokens/"+itoa(old.ID), nil), 200).JSON(&st)
	if st.Status != dto.TokenExpired {
		t.Fatalf("expired: %+v", st)
	}

	// revoked: the key dies, the name is free again, a waiting token row is deleted
	n := e.newLLM("gaming")
	n.mustReport(goodReport())
	e.mustStatus(e.browser("DELETE", "/api/llm-nodes/"+itoa(n.id), nil), 204)
	e.mustStatus(n.report(goodReport()), 401)
	e.mustStatus(e.browser("GET", "/api/llm-nodes/"+itoa(n.id), nil), 404)
	e.mustStatus(e.browser("DELETE", "/api/llm-nodes/"+itoa(n.id), nil), 404)
	if again := e.newLLM("gaming"); again.name != "gaming" {
		t.Errorf("a removed node's name stays taken: %q", again.name)
	}
	var wait dto.LLMTokenCreated
	e.mustStatus(e.browser("POST", "/api/llm-tokens", nil), 201).JSON(&wait)
	e.mustStatus(e.browser("DELETE", "/api/llm-nodes/"+itoa(wait.ID), nil), 204)
	e.mustStatus(reg(wait.Token, "ghost"), 401)
}

func TestLLMReportBounds(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newLLM("pc")
	if cmd := n.mustReport(goodReport()); cmd != nil {
		t.Fatalf("a command from nowhere: %+v", cmd)
	}
	view := n.node()
	if view.Status != dto.LLMOnline || view.Host != "ok" || view.HostKind != "strata" || !view.Can.Load || !view.Can.Memory || view.VRAMUsedGB == nil || *view.VRAMUsedGB != 9.4 || len(view.Installed) != 3 || view.Installed[1].DiskGB != nil ||
		view.OS != "windows" || view.Command != nil || view.LocalCommand != "farm-node setup --local-url http://192.168.1.20:8792 --local-model auto" {
		t.Fatalf("node view: %+v", view)
	}
	// unknown numbers stay null, never zero
	rep := goodReport()
	rep.VRAMUsedGB, rep.RAMTotalGB, rep.Loaded, rep.Installed = nil, nil, nil, nil
	rep.Share = protocol.LLMShare{State: protocol.ShareOff}
	n.mustReport(rep)
	raw := string(e.browser("GET", "/api/llm-nodes/"+itoa(n.id), nil).Body)
	for _, want := range []string{`"vram_used_gb":null`, `"ram_total_gb":null`, `"loaded":[]`, `"installed":[]`, `"local_command":""`} {
		if !strings.Contains(raw, want) {
			t.Errorf("node JSON lacks %s: %s", want, raw)
		}
	}
	bad := map[string]func(*protocol.LLMReportRequest){
		"host":           func(r *protocol.LLMReportRequest) { r.Host = "fine" },
		"host empty":     func(r *protocol.LLMReportRequest) { r.Host = "" },
		"host kind":      func(r *protocol.LLMReportRequest) { r.HostKind = "basalt" },
		"host kind none": func(r *protocol.LLMReportRequest) { r.HostKind = "" },
		"share state":    func(r *protocol.LLMReportRequest) { r.Share.State = "maybe" },
		"negative vram":  func(r *protocol.LLMReportRequest) { r.VRAMUsedGB = f64(-1) },
		"negative disk":  func(r *protocol.LLMReportRequest) { r.Installed[0].DiskGB = f64(-0.5) },
		"negative ctx":   func(r *protocol.LLMReportRequest) { r.Loaded[0].Context = ptr(-1) },
		"long model":     func(r *protocol.LLMReportRequest) { r.Installed[0].Model = strings.Repeat("m", 201) },
		"long label":     func(r *protocol.LLMReportRequest) { r.Loaded[0].Label = strings.Repeat("é", 101) },
		"long share url": func(r *protocol.LLMReportRequest) { r.Share.URL = strings.Repeat("u", 201) },
		"command state":  func(r *protocol.LLMReportRequest) { r.Command = &protocol.LLMCommandReport{ID: 1, State: "pending"} },
		"command id":     func(r *protocol.LLMReportRequest) { r.Command = &protocol.LLMCommandReport{ID: 0, State: "done"} },
		"command text": func(r *protocol.LLMReportRequest) {
			r.Command = &protocol.LLMCommandReport{ID: 1, State: "failed", Message: strings.Repeat("x", 201)}
		},
		"101 loaded": func(r *protocol.LLMReportRequest) {
			r.Loaded = make([]protocol.LLMLoaded, 101)
		},
		"101 installed": func(r *protocol.LLMReportRequest) {
			r.Installed = make([]protocol.LLMInstalled, 101)
		},
	}
	for name, mut := range bad {
		r := goodReport()
		mut(&r)
		if c := errCode(e.mustStatus(n.report(r), 400)); c != dto.ErrInvalid {
			t.Errorf("%s: code %q", name, c)
		}
	}
	// exactly at the limits is fine
	r := goodReport()
	r.Loaded, r.Installed = make([]protocol.LLMLoaded, 100), make([]protocol.LLMInstalled, 100)
	r.Loaded[0].Label = strings.Repeat("l", 200)
	n.mustReport(r)
	// shapes the decoder must refuse
	for name, body := range map[string]string{
		"unknown field": `{"host":"ok","host_kind":"strata","share":{"url":"","state":"off"},"surprise":1}`,
		"not json":      `host`,
		"huge number":   `{"host":"ok","host_kind":"strata","vram_used_gb":1e999,"share":{"url":"","state":"off"}}`,
		"two objects":   `{"host":"ok","host_kind":"strata","share":{"url":"","state":"off"}} {}`,
		"wrong type":    `{"host":"ok","host_kind":"strata","vram_used_gb":"9","share":{"url":"","state":"off"}}`,
	} {
		e.mustStatus(n.raw("POST", protocol.PathLLMReport, body, nil), 400)
		_ = name
	}
	big := `{"host":"ok","host_kind":"strata","share":{"url":"","state":"off"},"loaded":[{"model":"` + strings.Repeat("a", protocol.MaxLLMReportBytes) + `"}]}`
	if c := errCode(e.mustStatus(n.raw("POST", protocol.PathLLMReport, big, nil), 413)); c != dto.ErrTooLarge {
		t.Errorf("too large: %q", c)
	}
	// nothing bad was stored
	if v := n.node(); len(v.Loaded) != 100 {
		t.Errorf("stored report changed by a rejected one: %d loaded", len(v.Loaded))
	}
}

func TestLLMCommandDeliveredOnceAndStates(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newLLM("pc")
	// before a first report there is no installed list
	e.mustStatus(n.load("m1"), 409)
	n.mustReport(goodReport())

	if c := errCode(e.mustStatus(n.load("m3"), 400)); c != dto.ErrModelNotInstalled { // installed, not ready
		t.Errorf("not ready: %q", c)
	}
	if c := errCode(e.mustStatus(n.load("nope"), 400)); c != dto.ErrModelNotInstalled {
		t.Errorf("unknown model: %q", c)
	}
	e.mustStatus(n.load("  "), 400)
	e.mustStatus(e.browser("POST", "/api/llm-nodes/999/load", dto.LLMLoadRequest{Model: "m1"}), 404)
	e.mustStatus(e.req(e.web, "POST", "/api/llm-nodes/"+itoa(n.id)+"/load", dto.LLMLoadRequest{Model: "m2"}, map[string]string{"Origin": "https://evil.example"}), 403)

	var accepted dto.LLMNode
	e.mustStatus(n.load("m2"), 202).JSON(&accepted)
	if accepted.Command == nil || accepted.Command.State != dto.LLMCmdPending || accepted.Command.Model != "m2" || accepted.Command.Kind != "load" || accepted.Command.ID != 1 {
		t.Fatalf("accepted: %+v", accepted.Command)
	}
	if !strings.HasPrefix(accepted.StatusText, "Loading") {
		t.Errorf("status text: %q", accepted.StatusText)
	}
	if c := errCode(e.mustStatus(n.load("m1"), 409)); c != dto.ErrLLMBusy {
		t.Errorf("second click: %q", c)
	}

	// given once, in the answer of the next report
	cmd := n.mustReport(goodReport())
	if cmd == nil || cmd.ID != 1 || cmd.Model != "m2" || cmd.Kind != protocol.LLMCommandLoad {
		t.Fatalf("delivered: %+v", cmd)
	}
	if v := n.node(); v.Command.State != dto.LLMCmdRunning {
		t.Fatalf("running: %+v", v.Command)
	}
	running := goodReport()
	running.Command = &protocol.LLMCommandReport{ID: 1, State: protocol.LLMCmdRunning}
	if again := n.mustReport(running); again != nil {
		t.Fatalf("delivered twice: %+v", again)
	}
	e.mustStatus(n.load("m1"), 409)
	done := goodReport()
	done.Command = &protocol.LLMCommandReport{ID: 1, State: protocol.LLMCmdDone}
	if again := n.mustReport(done); again != nil {
		t.Fatalf("delivered after done: %+v", again)
	}
	if v := n.node(); v.Command.State != dto.LLMCmdDone || v.Command.FinishedAt == nil {
		t.Fatalf("done: %+v", v.Command)
	}
	// the final state is repeated until the next command: no change, no new delivery
	if again := n.mustReport(done); again != nil {
		t.Fatalf("done repeated: %+v", again)
	}

	// the next command: failed with the host's text as is
	e.mustStatus(n.load("m1"), 202)
	if cmd := n.mustReport(goodReport()); cmd == nil || cmd.ID != 2 || cmd.Model != "m1" {
		t.Fatalf("second command: %+v", cmd)
	}
	failed := goodReport()
	failed.Command = &protocol.LLMCommandReport{ID: 2, State: protocol.LLMCmdFailed, Message: "Finish or cancel native requests before switching models."}
	n.mustReport(failed)
	if v := n.node(); v.Command.State != dto.LLMCmdFailed || v.Command.Message != "Finish or cancel native requests before switching models." || v.Command.ID != 2 {
		t.Fatalf("failed: %+v", v.Command)
	}

	// a running command the node no longer mentions fails
	e.mustStatus(n.load("m2"), 202)
	n.mustReport(goodReport())
	n.mustReport(goodReport())
	if v := n.node(); v.Command.State != dto.LLMCmdFailed || v.Command.Message != "The machine did not confirm the command." {
		t.Fatalf("lost: %+v", v.Command)
	}
	// and a running one that takes too long
	e.mustStatus(n.load("m1"), 202)
	n.mustReport(goodReport())
	for i := 0; i < 20; i++ { // alive, still running, past 900 s
		e.k.Clock.Advance(50 * time.Second)
		r := goodReport()
		r.Command = &protocol.LLMCommandReport{ID: 4, State: protocol.LLMCmdRunning}
		n.mustReport(r)
	}
	if v := n.node(); v.Command.State != dto.LLMCmdFailed || v.Command.Message != "The machine did not finish in time." {
		t.Fatalf("too slow: %+v", v.Command)
	}
	e.mustStatus(n.load("m1"), 202) // not stuck
}

func TestLLMCommandExpiresAndOffline(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newLLM("pc")
	n.mustReport(goodReport())
	e.mustStatus(n.load("m2"), 202)
	// the node stays alive but never takes the command in time (no report reaches the farm for 61 s)
	e.k.Clock.Advance(61 * time.Second)
	v := n.node()
	if v.Status != dto.LLMOffline || v.Command.State != dto.LLMCmdFailed || v.Command.Message != "The machine did not pick it up in time." {
		t.Fatalf("expired view: %+v %+v", v, v.Command)
	}
	if !strings.HasPrefix(v.StatusText, "Offline, last seen") {
		t.Errorf("offline text: %q", v.StatusText)
	}
	// what was true then is not shown as true now: no memory, nothing loaded; what is installed stays
	if v.VRAMUsedGB != nil || v.RAMUsedGB != nil || len(v.Loaded) != 0 || len(v.Installed) != 3 || v.LocalCommand != "" {
		t.Errorf("an offline node shows its old state as current: %+v", v)
	}
	// offline: no load
	if c := errCode(e.mustStatus(n.load("m1"), 409)); c != dto.ErrLLMOffline {
		t.Errorf("offline load: %q", c)
	}
	// it comes back: the expired command is never delivered, a new one is allowed
	if cmd := n.mustReport(goodReport()); cmd != nil {
		t.Fatalf("an expired command was delivered: %+v", cmd)
	}
	if v := n.node(); v.Status != dto.LLMOnline || v.Command.State != dto.LLMCmdFailed {
		t.Fatalf("back online: %+v", v)
	}
	e.mustStatus(n.load("m1"), 202)
	// 20 s is still online, 21 s is not
	e.k.Clock.Advance(20 * time.Second)
	if v := n.node(); v.Status != dto.LLMOnline {
		t.Errorf("20 s: %s", v.Status)
	}
	e.k.Clock.Advance(time.Second)
	if v := n.node(); v.Status != dto.LLMOffline {
		t.Errorf("21 s: %s", v.Status)
	}
}

func TestLLMConcurrentClicksAndReports(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newLLM("pc")
	n.mustReport(goodReport())
	var wg sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = n.load("m2").StatusCode
		}()
	}
	wg.Wait()
	ok, busy := 0, 0
	for _, c := range codes {
		switch c {
		case 202:
			ok++
		case 409:
			busy++
		}
	}
	if ok != 1 || busy != len(codes)-1 {
		t.Fatalf("simultaneous load clicks: %v", codes)
	}
	// two reports at the same moment: one of them gets the command
	given := make([]*protocol.LLMCommand, 6)
	for i := range given {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var out protocol.LLMReportResponse
			if r := n.report(goodReport()); r.StatusCode == 200 {
				r.JSON(&out)
			}
			given[i] = out.Command
		}()
	}
	wg.Wait()
	count := 0
	for _, c := range given {
		if c != nil {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("a command was given %d times", count)
	}
}

func TestLLMEvents(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	ch, cancel := e.k.Hub.Subscribe()
	defer cancel()
	n := e.newLLM("pc")
	drain := func() (names []string) {
		for {
			select {
			case ev := <-ch:
				names = append(names, ev.Name+" "+ev.Data)
			default:
				return
			}
		}
	}
	want := `llm_node {"id":` + itoa(n.id) + `}`
	if got := drain(); len(got) != 1 || got[0] != want {
		t.Fatalf("register events: %v", got)
	}
	n.mustReport(goodReport()) // first report: it came online
	if got := drain(); len(got) != 1 || got[0] != want {
		t.Fatalf("first report events: %v", got)
	}
	n.mustReport(goodReport()) // nothing changed
	if got := drain(); len(got) != 0 {
		t.Fatalf("an unchanged report made events: %v", got)
	}
	r := goodReport()
	r.RAMUsedGB = f64(19)
	n.mustReport(r)
	if got := drain(); len(got) != 1 {
		t.Fatalf("a changed report: %v", got)
	}
	e.mustStatus(e.browser("PATCH", "/api/llm-nodes/"+itoa(n.id), dto.LLMNodePatch{Name: "tower"}), 200)
	e.mustStatus(n.load("m2"), 202)
	e.mustStatus(e.browser("DELETE", "/api/llm-nodes/"+itoa(n.id), nil), 204)
	if got := drain(); len(got) != 3 {
		t.Fatalf("rename, load, remove: %v", got)
	}
}

func TestLLMRename(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	a, b := e.newLLM("alpha"), e.newLLM("beta")
	var v dto.LLMNode
	e.mustStatus(e.browser("PATCH", "/api/llm-nodes/"+itoa(a.id), dto.LLMNodePatch{Name: "  gamma "}), 200).JSON(&v)
	if v.Name != "gamma" {
		t.Fatalf("renamed: %+v", v)
	}
	for _, name := range []string{"", "   ", strings.Repeat("n", 61), "beta"} {
		r := e.mustStatus(e.browser("PATCH", "/api/llm-nodes/"+itoa(a.id), dto.LLMNodePatch{Name: name}), 400)
		var body dto.ErrorBody
		r.JSON(&body)
		if body.Error != dto.ErrInvalid || body.Fields["name"] == "" {
			t.Errorf("rename to %q: %s", name, r.Body)
		}
	}
	e.mustStatus(e.browser("PATCH", "/api/llm-nodes/999", dto.LLMNodePatch{Name: "x"}), 404)
	var list []dto.LLMNode
	e.mustStatus(e.browser("GET", "/api/llm-nodes", nil), 200).JSON(&list)
	if len(list) != 2 || list[0].Name != "beta" || list[1].Name != "gamma" || list[0].ID != b.id {
		t.Fatalf("list by name: %+v", list)
	}
}

func TestLLMInstallScriptAndDownload(t *testing.T) {
	e := newEnv(t)
	r := e.mustStatus(e.req(newBrowser(), "GET", "/install-llm.ps1", nil, nil), 200)
	script := string(r.Body)
	if strings.Contains(script, "__PUBLIC_URL__") || !strings.Contains(script, "'"+e.srv.URL+"'") {
		t.Errorf("the address is not filled in")
	}
	for i, c := range []byte(script) {
		if c > 127 {
			t.Fatalf("install-llm.ps1 has a non-ASCII byte at %d (Windows PowerShell 5.1 reads a script without a byte order mark as ANSI)", i)
		}
	}
	for _, must := range []string{"SHA256", "Get-FileHash", "Startup", "WindowStyle", "-Token", "SecurityProtocol"} {
		if !strings.Contains(script, must) {
			t.Errorf("install-llm.ps1 has no %q", must)
		}
	}
	// the script makes the shortcut and starts the node; farm-llm starts no program (it
	// only removes the shortcut, so the folder and the name must be the ones it knows)
	for _, must := range []string{"--no-autostart", "'--no-start'", "run.lock", `Microsoft\Windows\Start Menu\Programs\Startup`, "'" + llmnode.ShortcutName + "'", "'" + llmnode.LegacyShortcutName + "'"} {
		if !strings.Contains(script, must) {
			t.Errorf("install-llm.ps1 has no %q", must)
		}
	}
	if n := strings.Count(script, "CreateShortcut"); n != 1 {
		t.Errorf("the installer makes one Startup shortcut, not %d", n)
	}
	if n := strings.Count(script, "Start-Process -FilePath"); n != 1 {
		t.Errorf("the installer starts the node in one place, not %d", n)
	}
	if strings.Contains(script, "RunAsAdministrator") || strings.Contains(script, "Register-ScheduledTask") {
		t.Errorf("the LLM installer must not need administrator rights")
	}
	// the exe and its sum line are served; nothing else of that shape
	exe := []byte("MZ fake program")
	os.WriteFile(filepath.Join(e.dl, "farm-llm-windows-amd64.exe"), exe, 0o644)
	os.WriteFile(filepath.Join(e.dl, "SHA256SUMS"), []byte("00  farm-llm-windows-amd64.exe\n"), 0o644)
	if got := e.mustStatus(e.req(newBrowser(), "GET", "/dl/farm-llm-windows-amd64.exe", nil, nil), 200); string(got.Body) != string(exe) {
		t.Errorf("the exe body: %q", got.Body)
	}
	e.mustStatus(e.req(newBrowser(), "GET", "/dl/SHA256SUMS", nil, nil), 200)
	e.mustStatus(e.req(newBrowser(), "GET", "/dl/farm-llm-windows-arm64.exe", nil, nil), 404)
	e.mustStatus(e.req(newBrowser(), "GET", "/dl/farm-llm-linux-amd64", nil, nil), 404) // allowed name, no file
	e.mustStatus(e.req(newBrowser(), "GET", "/dl/farm-llm-linux-386", nil, nil), 404)
	os.WriteFile(filepath.Join(e.dl, "farm-llm-darwin-arm64"), exe, 0o644)
	e.mustStatus(e.req(newBrowser(), "GET", "/dl/farm-llm-darwin-arm64", nil, nil), 200)
}

func (n *llmClient) unload(model string) resp {
	return n.e.browser("POST", "/api/llm-nodes/"+itoa(n.id)+"/unload", dto.LLMUnloadRequest{Model: model})
}

func TestLLMKeepAndUnloadCommands(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newLLM("pc")
	n.mustReport(goodReport())

	// load alongside: keep travels to the node
	var accepted dto.LLMNode
	e.mustStatus(e.browser("POST", "/api/llm-nodes/"+itoa(n.id)+"/load", dto.LLMLoadRequest{Model: "m2", Keep: true}), 202).JSON(&accepted)
	if accepted.Command == nil || !accepted.Command.Keep {
		t.Fatalf("keep missing: %+v", accepted.Command)
	}
	if cmd := n.mustReport(goodReport()); cmd == nil || cmd.Kind != protocol.LLMCommandLoad || !cmd.Keep {
		t.Fatalf("delivered: %+v", cmd)
	}
	done := goodReport()
	done.Command = &protocol.LLMCommandReport{ID: 1, State: protocol.LLMCmdDone}
	n.mustReport(done)

	// unload: only a loaded model; never keep
	if c := errCode(e.mustStatus(n.unload("m2"), 400)); c != dto.ErrModelNotLoaded { // installed, not loaded
		t.Errorf("not loaded: %q", c)
	}
	e.mustStatus(n.unload(" "), 400)
	e.mustStatus(e.browser("POST", "/api/llm-nodes/999/unload", dto.LLMUnloadRequest{Model: "m1"}), 404)
	e.mustStatus(e.req(e.web, "POST", "/api/llm-nodes/"+itoa(n.id)+"/unload", dto.LLMUnloadRequest{Model: "m1"}, map[string]string{"Origin": "https://evil.example"}), 403)
	e.mustStatus(n.unload("m1"), 202).JSON(&accepted)
	if accepted.Command == nil || accepted.Command.Kind != "unload" || accepted.Command.Model != "m1" || accepted.Command.Keep || accepted.StatusText != "Unloading m1" {
		t.Fatalf("accepted: %+v %q", accepted.Command, accepted.StatusText)
	}
	if c := errCode(e.mustStatus(n.unload("m1"), 409)); c != dto.ErrLLMBusy {
		t.Errorf("second click: %q", c)
	}
	if cmd := n.mustReport(goodReport()); cmd == nil || cmd.Kind != protocol.LLMCommandUnload || cmd.Model != "m1" || cmd.Keep {
		t.Fatalf("delivered: %+v", cmd)
	}
	failed := goodReport()
	failed.Command = &protocol.LLMCommandReport{ID: 2, State: protocol.LLMCmdFailed, Message: "Finish or cancel this model's requests first."}
	n.mustReport(failed)
	if v := n.node(); v.Command.State != dto.LLMCmdFailed || v.Command.Message != "Finish or cancel this model's requests first." {
		t.Fatalf("refusal as is: %+v", v.Command)
	}
}

func TestLLMLocalCommands(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newLLM("pc")
	rep := goodReport()
	n.mustReport(rep)
	v := n.node()
	want := "farm-node setup --local-url http://192.168.1.20:8792 --local-harness opencode --local-model m1 --local-name local-m1"
	if v.Loaded[0].LocalCommand != want || v.LocalCommand == "" {
		t.Fatalf("one model: %q / auto %q", v.Loaded[0].LocalCommand, v.LocalCommand)
	}
	// several models: a command each, no "auto"; ids that are not safe shell words get none
	rep.Loaded = []protocol.LLMLoaded{
		{Model: "a", APIModelID: "Qwen3-Coder:30B", Status: "ready"},
		{Model: "b", APIModelID: "x; rm -rf /", Status: "ready"},
		{Model: "c", APIModelID: "", Status: "ready"},
		{Model: "d", APIModelID: "$(id)", Status: "ready"},
		{Model: "e", APIModelID: "-rf", Status: "ready"},
		{Model: "f", APIModelID: "org/some-very-long-model-name-with-quant-q4-k-m-gguf-1", Status: "ready"},
		{Model: "g", APIModelID: "org/some-very-long-model-name-with-quant-q4-k-m-gguf-2", Status: "ready"},
	}
	n.mustReport(rep)
	v = n.node()
	if v.LocalCommand != "" {
		t.Errorf("auto with several models: %q", v.LocalCommand)
	}
	if got := v.Loaded[0].LocalCommand; got != "farm-node setup --local-url http://192.168.1.20:8792 --local-harness opencode --local-model Qwen3-Coder:30B --local-name local-qwen3-coder-30b" {
		t.Errorf("first: %q", got)
	}
	for i := 1; i <= 4; i++ {
		if v.Loaded[i].LocalCommand != "" {
			t.Errorf("unsafe id %q got a command: %q", v.Loaded[i].APIModelID, v.Loaded[i].LocalCommand)
		}
	}
	nameRe := regexp.MustCompile(`--local-name (local-[a-z0-9-]+)$`)
	a, b := nameRe.FindStringSubmatch(v.Loaded[5].LocalCommand), nameRe.FindStringSubmatch(v.Loaded[6].LocalCommand)
	if a == nil || b == nil || a[1] == b[1] || !regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`).MatchString(a[1]) || !regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`).MatchString(b[1]) {
		t.Errorf("long ids need valid, different names: %v %v", a, b)
	}
	// share off: nothing
	rep.Share = protocol.LLMShare{URL: "http://192.168.1.20:8792", State: protocol.ShareOff}
	n.mustReport(rep)
	if v = n.node(); v.Loaded[0].LocalCommand != "" || v.LocalCommand != "" {
		t.Errorf("share off: %+v", v.Loaded[0])
	}
}

// Several machines registering the same new name at the same moment all get in,
// each under its own name; none gets an internal error.
func TestLLMRegisterSameNameAtOnce(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	const n = 6
	tokens := make([]string, n)
	for i := range tokens {
		var tok dto.LLMTokenCreated
		e.mustStatus(e.browser("POST", "/api/llm-tokens", nil), 201).JSON(&tok)
		tokens[i] = tok.Token
	}
	names := make([]string, n)
	var wg sync.WaitGroup
	for i := range tokens {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := e.req(&httpPlain, "POST", protocol.PathLLMRegister,
				protocol.LLMRegisterRequest{Token: tokens[i], Name: "gaming-pc", OS: "windows", Arch: "amd64", Version: "1"}, map[string]string{"Origin": ""})
			if r.StatusCode != 201 {
				t.Errorf("register %d: status %d %s", i, r.StatusCode, r.Body)
				return
			}
			var reg protocol.LLMRegisterResponse
			r.JSON(&reg)
			names[i] = reg.Name
		}()
	}
	wg.Wait()
	seen := map[string]bool{}
	for _, nm := range names {
		if seen[nm] {
			t.Errorf("name %q given twice: %v", nm, names)
		}
		seen[nm] = true
	}
}

// A model that is loading, unloading or in error cannot answer a worker: no command.
func TestLLMLocalCommandsOnlyForReadyInstances(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newLLM("pc")
	rep := goodReport()
	for _, st := range []string{"loading", "unloading", "error", ""} {
		rep.Loaded = []protocol.LLMLoaded{{Model: "m1", APIModelID: "m1", Status: st}}
		n.mustReport(rep)
		v := n.node()
		if v.Loaded[0].LocalCommand != "" || v.LocalCommand != "" {
			t.Errorf("status %q got a command: %q / %q", st, v.Loaded[0].LocalCommand, v.LocalCommand)
		}
	}
	rep.Loaded = []protocol.LLMLoaded{{Model: "m1", APIModelID: "m1", Status: "ready"}}
	n.mustReport(rep)
	if v := n.node(); v.Loaded[0].LocalCommand == "" || v.LocalCommand == "" {
		t.Errorf("a ready instance gets its commands: %+v", v)
	}
}

// Any model server: what it can do follows its kind. A kind that cannot load or
// unload is refused with 400 (the dashboard does not offer it); its loaded
// models still get the worker commands; ids of Ollama and Hugging Face style are
// plain shell words.
func TestLLMHostKinds(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newLLM("pc")

	if v := n.node(); v.Host != "" || v.HostKind != "" || v.Can != (dto.LLMCan{}) {
		t.Errorf("before the first report everything is empty: %+v", v)
	}

	// a plain OpenAI-compatible server: loaded entries only, no memory
	ids := []string{"llama3.1:8b", "hf.co/org/m:Q4", "qwen3-coder-30b"}
	rep := protocol.LLMReportRequest{Host: protocol.HostOK, HostKind: protocol.HostOpenAI,
		Share: protocol.LLMShare{URL: "http://192.168.1.20:1234", State: protocol.ShareOn}}
	for _, id := range ids {
		rep.Loaded = append(rep.Loaded, protocol.LLMLoaded{Model: id, APIModelID: id, Status: "ready"})
	}
	n.mustReport(rep)
	v := n.node()
	if v.HostKind != "openai" || v.Can != (dto.LLMCan{}) || v.VRAMTotalGB != nil || len(v.Installed) != 0 {
		t.Fatalf("openai node: %+v", v)
	}
	for i, want := range []string{
		"farm-node setup --local-url http://192.168.1.20:1234 --local-harness opencode --local-model llama3.1:8b --local-name local-llama3-1-8b",
		"farm-node setup --local-url http://192.168.1.20:1234 --local-harness opencode --local-model hf.co/org/m:Q4 --local-name local-hf-co-org-m-q4",
		"farm-node setup --local-url http://192.168.1.20:1234 --local-harness opencode --local-model qwen3-coder-30b --local-name local-qwen3-coder-30b",
	} {
		if v.Loaded[i].LocalCommand != want {
			t.Errorf("%s: %q", ids[i], v.Loaded[i].LocalCommand)
		}
	}
	e.mustStatus(n.load("llama3.1:8b"), 400)
	e.mustStatus(n.unload("llama3.1:8b"), 400)
	if c := errCode(e.mustStatus(n.unload("llama3.1:8b"), 400)); c != dto.ErrInvalid {
		t.Errorf("code %q", c)
	}
	if cmd := n.mustReport(rep); cmd != nil {
		t.Errorf("a refused command was queued: %+v", cmd)
	}

	// Ollama: installed, load and unload, no memory
	rep = protocol.LLMReportRequest{Host: protocol.HostOK, HostKind: protocol.HostOllama,
		Loaded:    []protocol.LLMLoaded{{Model: "llama3.1:8b", APIModelID: "llama3.1:8b", Status: "ready", Context: ptr(4096)}},
		Installed: []protocol.LLMInstalled{{Model: "llama3.1:8b", Name: "llama3.1:8b", Ready: true, DiskGB: f64(4.9)}, {Model: "hf.co/org/m:Q4", Name: "hf.co/org/m:Q4", Ready: true}},
		Share:     protocol.LLMShare{URL: "http://192.168.1.20:11434", State: protocol.ShareOn}}
	n.mustReport(rep)
	if v = n.node(); v.Can != (dto.LLMCan{Installed: true, Load: true, Unload: true}) {
		t.Fatalf("ollama can: %+v", v.Can)
	}
	e.mustStatus(n.load("hf.co/org/m:Q4"), 202)
	if cmd := n.mustReport(rep); cmd == nil || cmd.Model != "hf.co/org/m:Q4" || cmd.Kind != protocol.LLMCommandLoad {
		t.Fatalf("delivered: %+v", cmd)
	}

	// status texts name the server by kind
	for kind, want := range map[string]string{protocol.HostStrata: "Strata", protocol.HostOllama: "Ollama", protocol.HostOpenAI: "The model server"} {
		down := protocol.LLMReportRequest{Host: protocol.HostNotRunning, HostKind: kind, Share: protocol.LLMShare{State: protocol.ShareOff}}
		down.Command = &protocol.LLMCommandReport{ID: 1, State: protocol.LLMCmdDone}
		n.mustReport(down)
		if got := n.node().StatusText; got != want+" is not running on that machine." {
			t.Errorf("%s: %q", kind, got)
		}
	}
	key := protocol.LLMReportRequest{Host: protocol.HostNeedsKey, HostKind: protocol.HostOpenAI, Share: protocol.LLMShare{State: protocol.ShareOff}}
	n.mustReport(key)
	if got := n.node().StatusText; !strings.Contains(got, "API key") || n.node().Host != "needs_key" {
		t.Errorf("needs_key: %q", got)
	}
}

// A command that is running when the machine goes silent is shown as failed at once
// (not after 15 minutes), and the machine's own "done" turns it back.
func TestLLMRunningCommandOfASilentMachineFailsAtOnceAndRecovers(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newLLM("silent-pc")
	n.mustReport(goodReport())
	e.mustStatus(n.load("m1"), 202)
	cmd := n.mustReport(goodReport())
	if cmd == nil {
		t.Fatal("no command given")
	}
	e.k.Clock.Advance(protocol.LLMOfflineAfterS*time.Second + 5*time.Second)
	v := n.node()
	if v.Status != dto.LLMOffline || v.Command.State != dto.LLMCmdFailed || v.Command.Message != store.LLMSilentText {
		t.Fatalf("%+v %+v", v.Status, v.Command)
	}
	done := goodReport()
	done.Command = &protocol.LLMCommandReport{ID: cmd.ID, State: protocol.LLMCmdDone}
	n.mustReport(done)
	if v := n.node(); v.Command.State != dto.LLMCmdDone {
		t.Fatalf("the machine's own word wins: %+v", v.Command)
	}
}
