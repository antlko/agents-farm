package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/node/config"
	"agent-farm/internal/node/container"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/protocol"
)

// leakCase is a step whose container printed out and then ended with exit.
type leakCase struct {
	typ     string // step type (default plan)
	h       harness.Harness
	secrets []string
	out     string
	exit    int
	files   map[string]string // written to /farm/out
	env     string            // what docker says about the container's environment (default: nothing set)
	gone    bool              // the secrets were deleted on the server
}

// play runs the case through a resumed step and returns the uploaded log and result.
func (c leakCase) play(t *testing.T) (string, protocol.ResultRequest) {
	t.Helper()
	e := newEnv(t)
	lf := filepath.Join(t.TempDir(), "out.txt")
	if err := os.WriteFile(lf, []byte(c.out), 0o600); err != nil {
		t.Fatal(err)
	}
	if c.env == "" {
		c.env = "[]"
	}
	ef := filepath.Join(t.TempDir(), "env.json")
	if err := os.WriteFile(ef, []byte(c.env), 0o600); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf("#!/bin/sh\ncase \"$1 $3\" in\n inspect*Config.Env*) cat '%s' ;;\n inspect*) echo '{\"Running\":false,\"ExitCode\":%d}' ;;\n logs*) cat '%s' ;;\nesac\nexit 0\n", ef, c.exit, lf)
	bin := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	e.r.Docker = &container.Docker{Bin: bin}
	e.r.ReviveDelay = 10 * time.Millisecond
	e.cfg.Profiles["demo"] = config.Profile{Harness: protocol.HarnessScript}
	if c.h != nil {
		old := harnessFor
		harnessFor = func(string) harness.Harness { return c.h }
		t.Cleanup(func() { harnessFor = old })
	}
	if c.typ == "" {
		c.typ = "plan"
	}
	a := e.assign(1, c.typ)
	a.Run = "true"
	for i, v := range c.secrets {
		n := fmt.Sprintf("SECRET_%d", i)
		if !c.gone {
			e.fake.Secrets[n] = v
		}
		a.Secrets = append(a.Secrets, n)
	}
	outDir := filepath.Join(e.paths.StepDir(1, 1), "out")
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for n, v := range c.files {
		if err := os.WriteFile(filepath.Join(outDir, n), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := resumeWith(t, e, a)
	res, err := e.fake.WaitResult(1, 1, 30*time.Second)
	if err != nil {
		t.Fatalf("%v\n%.2000s", err, e.fake.Log(1, 1))
	}
	<-s.Done()
	e.r.Wait(10 * time.Second)
	return e.fake.Log(1, 1), res
}

// hides plays the case and fails when any part is in the log or the result.
func (c leakCase) hides(t *testing.T, parts ...string) (string, protocol.ResultRequest) {
	t.Helper()
	log, res := c.play(t)
	b, _ := json.Marshal(res)
	for _, p := range parts {
		if i := strings.Index(log, p); i >= 0 {
			t.Errorf("%q is readable in the log: ...%.300q", p, log[max(0, i-60):])
		}
		if strings.Contains(string(b), p) {
			t.Errorf("%q is readable in the result: %.600s", p, b)
		}
	}
	return log, res
}

func has(t *testing.T, where, want string) {
	t.Helper()
	if !strings.Contains(where, want) {
		t.Errorf("%q is missing in: %.1500q", want, where)
	}
}

func event(v map[string]any) string {
	b, _ := json.Marshal(v)
	return string(b) + "\n"
}

func claudeText(s string) string {
	return event(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": s}}}})
}

func claudeResult(isErr bool, text string) string {
	return event(map[string]any{"type": "result", "subtype": "success", "is_error": isErr, "result": text, "num_turns": 2})
}

const claudeInit = `{"type":"system","subtype":"init","model":"claude-x"}` + "\n"

func TestMultiLineSecretOfJSONLinesIsHidden(t *testing.T) {
	key := `{"kid":"FIRSTPART"}` + "\n" + `{"private":"SECONDPART"}`
	for name, typ := range map[string]string{"agent log": "plan", "check log": "check"} {
		t.Run(name, func(t *testing.T) {
			log, _ := leakCase{typ: typ, secrets: []string{key + "\n"}, out: "before\n" + key + "\nafter\n"}.hides(t, "FIRSTPART", "SECONDPART")
			has(t, log, "before\n")
			has(t, log, "***")
			has(t, log, "after\n")
		})
	}
}

// The first line of the secret is "{", so a line that ends in "{" is held back
// until the next one. The event after it must not overtake it or be glued to it.
func TestHeldLineAndTheEventAfterItStayInOrder(t *testing.T) {
	key := "{\n  \"private\": \"PRIVATEPART\"\n}"
	log, res := leakCase{h: harness.Claude{}, secrets: []string{key},
		out: "opening {\n" + claudeInit + key + "\n" + claudeText("all good") + claudeResult(false, "finished")}.hides(t, "PRIVATEPART")
	open, init := strings.Index(log, "opening {\n"), strings.Index(log, "claude, model claude-x")
	if open < 0 || init < open {
		t.Errorf("the plain line and the event are damaged or out of order:\n%s", log)
	}
	has(t, log, "all good")
	if res.Outcome != protocol.OutcomePassed || res.Model == nil || *res.Model != "claude-x" {
		t.Errorf("%+v %s", res, msg(res))
	}
}

func TestSingleLineSecretInAPlainLineAndInAnEvent(t *testing.T) {
	log, res := leakCase{h: harness.Claude{}, secrets: []string{secretVal},
		out: claudeInit + "plain " + secretVal + " line\n" + claudeText("event "+secretVal+" text") + claudeResult(false, "done with "+secretVal)}.hides(t, secretVal)
	has(t, log, "plain *** line")
	has(t, log, "event *** text")
	if res.Report == nil || *res.Report != "done with ***" {
		t.Errorf("report: %+v", res.Report)
	}
}

func TestShortSecretsKeepClaudeEventsWhole(t *testing.T) {
	tool := event(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "tool_result", "content": "listening on 5432 as user bob"}}}})
	log, res := leakCase{h: harness.Claude{}, secrets: []string{"user", "5432", "type", "result", "a\ntype"},
		out: claudeInit + tool + claudeResult(false, "it works")}.hides(t, "5432", "as user")
	has(t, log, "listening on *** as *** bob")
	has(t, log, "model claude-x")
	if res.Outcome != protocol.OutcomePassed || res.Report == nil || *res.Report != "it works" {
		t.Errorf("%+v %s", res, msg(res))
	}
}

// A short secret inside a multi-line one must not end the search for the long one.
func TestShortSecretInsideAMultiLineOneInACheckLog(t *testing.T) {
	key := "user: admin\npass: HUNTERTWO\nport: 5432"
	log, _ := leakCase{typ: "check", secrets: []string{"admin", "5432", key}, out: "a\n" + key + "\nb admin\n"}.hides(t, "HUNTERTWO", "admin", "5432")
	has(t, log, "a\n***\nb ***\n")
}

func TestCRLFOutputOfAMultiLineSecretIsHidden(t *testing.T) {
	lf := "KEYONE111\nKEYTWO222"
	crlf := strings.ReplaceAll(lf, "\n", "\r\n")
	for name, c := range map[string]leakCase{
		"crlf secret, plain lines": {secrets: []string{crlf}, out: "x\r\n" + crlf + "\r\ny\r\n"},
		"crlf secret, check":       {typ: "check", secrets: []string{crlf}, out: crlf + "\r\n"},
		"lf secret, crlf event":    {h: harness.Claude{}, secrets: []string{lf}, out: claudeText("got " + crlf + " ok")},
	} {
		t.Run(name, func(t *testing.T) { c.hides(t, "KEYONE111", "KEYTWO222") })
	}
}

// The result message is one line of at most 300 characters. The secret must be
// hidden before the text is collapsed and cut.
func TestResultMessageIsMaskedBeforeItIsCollapsedAndCut(t *testing.T) {
	codexFail := func(s string) string {
		return event(map[string]any{"type": "turn.failed", "error": map[string]any{"message": s}})
	}
	texts := map[string]struct{ secret, text string }{
		"multi-line":   {"LEAKONE\nLEAKTWO", "bad key LEAKONE\nLEAKTWO here"},
		"double space": {"LEAKONE  LEAKTWO", "bad key LEAKONE  LEAKTWO here"},
		"crosses cut":  {"LEAKONE" + strings.Repeat("Z", 40), strings.Repeat("p", 285) + " LEAKONE" + strings.Repeat("Z", 40)},
	}
	for name, x := range texts {
		for _, c := range []leakCase{
			{h: harness.Claude{}, out: claudeInit + claudeResult(true, x.text)},
			{h: harness.Codex{}, out: codexFail(x.text)},
			{h: harness.Claude{}, out: x.text + "\n"},
			{h: harness.Codex{}, out: x.text + "\n"},
			{h: harness.Script{}, out: x.text + "\n"},
		} {
			t.Run(fmt.Sprintf("%s %s %.12s", name, c.h.Name(), c.out), func(t *testing.T) {
				c.exit, c.secrets = 3, []string{x.secret}
				_, res := c.hides(t, "LEAKONE", "LEAKTWO")
				if res.Outcome != protocol.OutcomeError {
					t.Errorf("%+v", res)
				}
				has(t, msg(res), "*")
			})
		}
	}
}

func TestLastOutputIsNotALineOfAKey(t *testing.T) {
	for _, n := range []int{3, 500} { // 500 lines do not fit in the kept tail
		var lines []string
		for i := range n {
			lines = append(lines, fmt.Sprintf("KEYLINE%04d", i))
		}
		key := strings.Join(lines, "\n")
		for _, h := range []harness.Harness{harness.Claude{}, harness.Codex{}, harness.Script{}} {
			_, res := leakCase{h: h, secrets: []string{key}, exit: 3, out: "start\n" + key + "\n\n"}.hides(t, "KEYLINE")
			has(t, msg(res), "Last output: ***")
		}
	}
}

func TestResultSubtypeInTheMessageIsMasked(t *testing.T) {
	_, res := leakCase{h: harness.Claude{}, secrets: []string{"a\nLEAKSUB"}, exit: 3,
		out: event(map[string]any{"type": "result", "subtype": "a\nLEAKSUB"})}.hides(t, "LEAKSUB")
	has(t, msg(res), "Claude stopped with ***")
}

// A script agent that prints JSON: the line is shown as it is, so the secret is
// there in its escaped form.
func TestEscapedFormsOfASecretInRawJSONAreHidden(t *testing.T) {
	secret := `pa<ss>&"LEAK` + "\u00e9\U0001F600TAIL\n"
	html, _ := json.Marshal(map[string]string{"v": secret})
	ascii := `{"v":"pa<ss>&\"LEAK\u00e9\ud83d\ude00TAIL\n"}`
	log, res := leakCase{h: harness.Script{}, secrets: []string{secret}, exit: 3, out: string(html) + "\n" + ascii + "\n"}.hides(t, "LEAK", "TAIL")
	has(t, log, `{"v":"***`)
	has(t, msg(res), `{"v":"***`)
}

func TestRateLimitNoticeIsMaskedBeforeItIsChanged(t *testing.T) {
	limit := func(status, typ string) string {
		return event(map[string]any{"type": "rate_limit_event", "rate_limit_info": map[string]any{"status": status, "rateLimitType": typ}})
	}
	long := "LEAKLONG" + strings.Repeat("Q", 40)
	log, _ := leakCase{h: harness.Claude{}, secrets: []string{"sk_live_LEAK", long},
		out: limit("rejected", "sk_live_LEAK") + limit(long, "x_y") + limit("rejected", long)}.hides(t, "LEAK")
	has(t, log, "usage limit notice: rejected (***)")
	has(t, log, "usage limit notice: *** (x y)")
}

func TestModelIsMaskedBeforeItIsCut(t *testing.T) {
	secret := "LEAKMODEL" + strings.Repeat("M", 30)
	_, res := leakCase{h: harness.Claude{}, secrets: []string{secret},
		out: event(map[string]any{"type": "system", "subtype": "init", "model": strings.Repeat("m", 85) + secret}) + claudeResult(false, "ok")}.hides(t, "LEAK")
	if res.Model == nil || *res.Model != strings.Repeat("m", 85)+"***" {
		t.Errorf("model: %+v", res.Model)
	}
}

// A line is cut at 1 MiB. A secret that crosses the cut must leave neither its
// first part nor, when it spans lines, its later lines.
func TestSecretCrossingTheLineLimitIsHidden(t *testing.T) {
	single := "LEAKSTART" + strings.Repeat("W", 30)
	multi := "LEAKSTART" + strings.Repeat("W", 30) + "\nLEAKMIDDLE\nLEAKEND"
	pad := strings.Repeat("x", 1<<20-20) + " "
	for _, typ := range []string{"plan", "check"} {
		for name, secret := range map[string]string{"single": single, "multi": multi} {
			t.Run(typ+" "+name, func(t *testing.T) {
				log, _ := leakCase{typ: typ, secrets: []string{secret}, exit: 3, out: "first\n" + pad + secret + " rest\nnext\n"}.hides(t, "LEAK")
				has(t, log, "first\n")
				has(t, log, "next\n")
			})
		}
	}
	// only blanks before the secret: the cut line is also the "Last output"
	leakCase{secrets: []string{single}, exit: 3, out: "first\n" + strings.Repeat(" ", 1<<20-12) + single + "\n"}.hides(t, "LEAK")
}

func TestReportQuestionAndReviewAreMasked(t *testing.T) {
	split := "LEAK\x00VALUE" // the zero byte is removed from stored text
	_, res := leakCase{secrets: []string{"LEAKVALUE"}, files: map[string]string{
		protocol.FileReport: "report " + split, protocol.FileQuestion: "question " + split}}.hides(t, "LEAK")
	if res.Report == nil || *res.Report != "report ***" || res.Question == nil || *res.Question != "question ***" {
		t.Errorf("%+v", res)
	}
	review, _ := json.Marshal(protocol.Review{Verdict: protocol.VerdictOK, Remarks: "remarks " + split})
	_, res = leakCase{typ: "reviewer", secrets: []string{"LEAKVALUE"}, files: map[string]string{protocol.FileReview: string(review)}}.hides(t, "LEAK")
	if res.Review == nil || res.Review.Remarks != "remarks ***" {
		t.Errorf("%+v", res)
	}
}

const pemKey = "-----BEGIN KEY-----\nLEAKaaaaaaaaaaaa\nLEAKbbbbbbbbbbbb\n-----END KEY-----"

// Accidental output rarely keeps a key as one block: tools number, indent or
// quote its lines, print a part of it or join them.
func TestLinesOfAMultiLineSecretAreHidden(t *testing.T) {
	each := func(prefix string) string {
		return prefix + strings.ReplaceAll(pemKey, "\n", "\n"+prefix) + "\n"
	}
	outputs := map[string]string{
		"numbered":   "     1\t" + strings.ReplaceAll(pemKey, "\n", "\n     2\t") + "\n",
		"diff":       each("+"),
		"indented":   each("    "),
		"quoted":     each("> "),
		"first two":  strings.Join(strings.Split(pemKey, "\n")[:2], "\n") + "\n",
		"flattened":  strings.ReplaceAll(pemKey, "\n", " ") + "\n",
		"json lines": `["` + strings.ReplaceAll(pemKey, "\n", `","`) + `"]` + "\n",
	}
	for name, out := range outputs {
		for _, c := range []leakCase{
			{typ: "check", out: "before\n" + out + "after\n"},
			{h: harness.Claude{}, out: claudeInit + "before\n" + out + "after\n"},
			{h: harness.Claude{}, out: claudeInit + event(map[string]any{"type": "user", "message": map[string]any{"content": []any{
				map[string]any{"type": "tool_result", "content": "before\n" + out + "after"}}}}) + claudeResult(false, "ok")},
			{files: map[string]string{protocol.FileReport: "before\n" + out + "after\n", protocol.FileQuestion: out}},
		} {
			t.Run(fmt.Sprintf("%s %s %d", name, c.typ, len(c.out)), func(t *testing.T) {
				c.secrets = []string{pemKey + "\n"}
				log, res := c.hides(t, "LEAK", "BEGIN KEY")
				if c.files != nil {
					log = *res.Report
				}
				has(t, log, "before\n")
				has(t, log, "***")
				has(t, log, "after")
			})
		}
	}
	remarks, _ := json.Marshal(protocol.Review{Verdict: protocol.VerdictOK, Remarks: outputs["quoted"]})
	leakCase{typ: "reviewer", secrets: []string{pemKey}, files: map[string]string{protocol.FileReview: string(remarks)}}.hides(t, "LEAK", "BEGIN KEY")
}

func TestEventBetweenTheLinesOfASecret(t *testing.T) {
	log, _ := leakCase{h: harness.Claude{}, secrets: []string{pemKey},
		out: strings.Replace(pemKey, "\nLEAKb", "\n"+claudeText("hi there")+"LEAKb", 1) + "\n" + claudeResult(false, "ok")}.hides(t, "LEAK")
	has(t, log, "hi there")
}

// The agent died and its last event holds JSON inside JSON: the secret is
// escaped twice there.
func TestLastOutputDoesNotQuoteRawEvents(t *testing.T) {
	secret := "LEAK\"one\nLEAKtwo"
	inner, _ := json.Marshal(map[string]string{"k": secret})
	for _, c := range []leakCase{
		{h: harness.Claude{}, out: claudeInit + event(map[string]any{"type": "user", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_result", "content": string(inner)}}}})},
		{h: harness.Codex{}, out: event(map[string]any{"type": "item.completed", "item": map[string]any{"type": "command_execution", "aggregated_output": string(inner)}})},
	} {
		t.Run(c.h.Name(), func(t *testing.T) {
			c.secrets, c.exit = []string{secret}, 1
			_, res := c.hides(t, "LEAK")
			has(t, msg(res), `Last output: {"k":"***"}`)
		})
	}
	// an event that is not shown in the log is not quoted either
	_, res := leakCase{h: harness.Claude{}, exit: 1, out: "real error\n" + event(map[string]any{"type": "unknown", "x": 1})}.play(t)
	has(t, msg(res), "Last output: real error")
}

func TestWrappedSecretAtTheCutIsHidden(t *testing.T) {
	log, res := leakCase{h: harness.Claude{}, secrets: []string{"LEAKONE LEAKTWO"}, exit: 1,
		out: claudeResult(true, strings.Repeat("p", 290)+" LEAKONE\nLEAKTWO")}.hides(t, "LEAK")
	has(t, log, "ppp ***")
	has(t, msg(res), "ppp ***")
}

func TestEncodedSecretsInACheckLogAreHidden(t *testing.T) {
	log, _ := leakCase{typ: "check", secrets: []string{"LEAKpart1/LEAKpart2", "LEAKp@ss/word", "LEAKit's1234"},
		out: `{"k":"LEAKpart1\/LEAKpart2"}` + "\npostgres://u:LEAKp%40ss%2Fword@db/x\n+ curl -H 'LEAKit'\\''s1234'\n"}.hides(t, "LEAK")
	has(t, log, `{"k":"***"}`)
	has(t, log, "postgres://u:***@db/x")
	has(t, log, "+ curl -H '***'")
}

// The secret was changed, or deleted, on the server while the container ran:
// the container still prints the value it was started with.
func TestResumedStepMasksTheValuesTheContainerWasStartedWith(t *testing.T) {
	changed := leakCase{typ: "check", secrets: []string{"NEWVALUE99"}, env: `["PATH=/bin","SECRET_0=OLDLEAK77"]`, out: "using OLDLEAK77\n"}
	log, res := changed.hides(t, "OLDLEAK77")
	has(t, log, "using ***")
	if res.Outcome != protocol.OutcomePassed {
		t.Errorf("%+v", res)
	}
	deleted := changed
	deleted.gone = true
	log, _ = deleted.hides(t, "OLDLEAK77")
	has(t, log, "using ***")
}

func TestResumedStepWithUnreadableContainerValuesUploadsNoOutput(t *testing.T) {
	log, res := leakCase{typ: "check", secrets: []string{"NEWVALUE99"}, env: `{}`, out: "using OLDLEAK77\n"}.hides(t, "OLDLEAK77")
	if strings.Contains(log, "using") || res.Outcome != protocol.OutcomeError {
		t.Errorf("%+v\n%s", res, log)
	}
}

// Mask runs for every line of an agent log: the forms of the secrets must not
// be made again each time.
func TestSinkMaskReusesTheForms(t *testing.T) {
	s, err := newSink(filepath.Join(t.TempDir(), "log"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetSecrets([]string{"first-secret", "second-secret", pemKey})
	if n := testing.AllocsPerRun(100, func() { s.Mask("a plain line of output") }); n > 2 {
		t.Errorf("%v allocations for a line without a secret", n)
	}
}
