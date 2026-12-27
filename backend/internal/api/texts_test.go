package api_test

import (
	"strings"
	"testing"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/texts"
)

func textOf(e *env, key string) dto.SharedText {
	e.t.Helper()
	var list []dto.SharedText
	e.call("GET", "/api/texts", nil, 200, &list)
	if len(list) != len(texts.All) {
		e.t.Fatalf("%d texts", len(list))
	}
	for i, x := range list {
		if x.Key != texts.All[i].Key {
			e.t.Fatalf("the display order: %s", x.Key)
		}
		if x.Key == key {
			return x
		}
	}
	e.t.Fatalf("no text %s", key)
	return dto.SharedText{}
}

func TestSharedTextsAreChangedCheckedAndReset(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	was := textOf(e, "finish")
	if was.Changed || was.Body != was.Default || len(was.Required) != 6 || was.Missing == nil || len(was.Missing) != 0 || was.When == "" || was.Group == "" {
		t.Fatalf("%+v", was)
	}
	// a missing token is refused, with the words that say why
	r := e.browser("PUT", "/api/texts/finish", dto.SharedTextInput{Body: strings.ReplaceAll(strings.ReplaceAll(was.Body, "/farm/out/report.md", "a file"), "## Not done", "## Left")})
	var bad dto.ErrorBody
	r.JSON(&bad)
	if want := "The farm needs these words in the text: `/farm/out/report.md` (the farm reads the report from this file), `## Not done` (shown on the task page). Put them back or reset the text."; r.StatusCode != 400 || bad.Fields["body"] != want {
		t.Fatalf("%d %+v", r.StatusCode, bad)
	}
	for body, want := range map[string]string{" ": "cannot be empty", was.Body + "\u202e": "hidden character (U+202E)", was.Body + "\x00": "hidden character (U+0000)", was.Body + strings.Repeat("x", 16<<10): "too long"} {
		if r := e.browser("PUT", "/api/texts/finish", dto.SharedTextInput{Body: body}); r.StatusCode != 400 || !strings.Contains(string(r.Body), want) {
			t.Errorf("%q: %d %s", want, r.StatusCode, r.Body)
		}
	}
	if textOf(e, "finish").Changed {
		t.Fatal("a refused text is not stored")
	}
	var got dto.SharedText
	e.call("PUT", "/api/texts/finish", dto.SharedTextInput{Body: strings.ReplaceAll(was.Body, "\n", "\r\n") + "\r\nMARK\r\n"}, 200, &got)
	if !got.Changed || got.Body != was.Body+"\nMARK" || got.Default != was.Default || textOf(e, "finish").Body != got.Body {
		t.Fatalf("%+v", got)
	}
	// the preview has it
	var pv dto.PromptPreview
	proj := s1Project(e, "shop")
	e.call("POST", "/api/prompts/preview", previewOf(proj.ID, pipelineStep{ID: "code", Type: "agent", Profile: "claude"}), 200, &pv)
	found := false
	for _, p := range pv.Parts {
		found = found || (p.Link == "/agents/texts#finish" && strings.Contains(p.Text, "MARK") && !p.Fixed)
	}
	if !found {
		t.Errorf("%+v", pv.Parts)
	}
	// saving the built-in text again, and a reset, both leave no row
	e.call("PUT", "/api/texts/finish", dto.SharedTextInput{Body: was.Default + "\n"}, 200, &got)
	if got.Changed {
		t.Error("equal to the built-in one is not a change")
	}
	e.call("PUT", "/api/texts/start", dto.SharedTextInput{Body: ""}, 200, &got)
	if !got.Changed || got.Body != "" {
		t.Errorf("the first text may be empty: %+v", got)
	}
	for range 2 {
		e.mustStatus(e.browser("DELETE", "/api/texts/start", nil), 204)
	}
	if textOf(e, "start").Changed {
		t.Error("reset")
	}
	e.mustStatus(e.browser("PUT", "/api/texts/nope", dto.SharedTextInput{Body: "x"}), 404)
	e.mustStatus(e.browser("DELETE", "/api/texts/nope", nil), 404)
}

func TestAnOutdatedSharedTextIsAnAlert(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	at := e.k.Clock.Now()
	e.k.Must(e.k.St.Q().PutSharedText(e.k.Ctx, "finish", strings.ReplaceAll(texts.Default("finish"), "## Not done", "## Left"), at)) // saved by an older version
	e.k.Must(e.k.St.Q().PutSharedText(e.k.Ctx, "start", "fine", at))
	var o dto.Overview
	e.call("GET", "/api/overview", nil, 200, &o)
	if len(o.Alerts) != 1 {
		t.Fatalf("%+v", o.Alerts)
	}
	a := o.Alerts[0]
	if a.Code != "text_outdated" || a.Severity != "warning" || a.Title != "A shared text needs an update" || a.WorkerID != nil || !a.Since.Equal(at) ||
		a.Detail != "How to finish (changes): the farm uses its built-in text until you add ## Not done." || a.Fix != "Open Agents, Shared texts" {
		t.Errorf("%+v", a)
	}
	if x := textOf(e, "finish"); !x.Changed || len(x.Missing) != 1 || x.Missing[0].Text != "## Not done" || !strings.Contains(x.Body, "## Left") {
		t.Errorf("the page shows the user's words and what is missing: %+v", x)
	}
}
