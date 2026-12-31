package api_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
)

func failTask(e *env, n *nodeClient, msg string) {
	a := *n.claim().Assignment
	reason := protocol.ReasonHarnessFailed
	e.mustStatus(n.result(a, protocol.ResultRequest{Outcome: "error", ReasonCode: &reason, Message: &msg, DurationS: 7}), 200)
}

// The retry window as the dashboard uses it: what it may start from, the message, a
// changed copy, and the fields of the answer.
func TestRetryWindowOverHTTP(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	var author dto.CommitAuthor
	e.mustStatus(e.browser("POST", "/api/commit-authors", dto.CommitAuthorCreate{Name: "Ann", Email: "ann@example.com"}), 201).JSON(&author)
	proj := s1Project(e, "shop")
	var task dto.TaskDetail
	e.mustStatus(e.browser("POST", "/api/tasks", dto.CreateTaskRequest{ProjectID: proj.ID, RepositoryID: proj.Repositories[0].ID,
		Description: "Investigate the cache", PipelineName: "Default", CommitAuthorID: &author.ID}), 201).JSON(&task)
	url := fmt.Sprintf("/api/tasks/%d/retry", task.ID)
	failTask(e, n, "boom")

	d := getTask(e, task.ID)
	if strings.Join(d.RetryFrom, ",") != "code" || d.CommitAuthorID == nil || *d.CommitAuthorID != author.ID || d.RunTimeS != 7 || len(d.RetryMessages) != 0 {
		t.Fatalf("detail: from %v author %v run %d messages %v", d.RetryFrom, d.CommitAuthorID, d.RunTimeS, d.RetryMessages)
	}
	// refused: a step that is not allowed, a long message, another step list, a limit not above the used time
	for name, body := range map[string]dto.RetryRequest{
		"from":     {From: "approve"},
		"text":     {Text: strings.Repeat("x", dto.MaxRetryTextLen+1)},
		"pipeline": {Pipeline: &pipeline.Spec{Name: "x", Steps: d.Pipeline.Steps[:1]}},
	} {
		r := e.browser("POST", url, body)
		if r.StatusCode != 400 || !strings.Contains(string(r.Body), `"`+name+`"`) {
			t.Fatalf("%s: %d %s", name, r.StatusCode, r.Body)
		}
	}
	if r := e.browser("POST", url, dto.RetryRequest{TimeLimitS: 5}); r.StatusCode != 400 || !strings.Contains(string(r.Body), `"time_limit_s"`) {
		t.Fatalf("limit: %d %s", r.StatusCode, r.Body)
	}
	spec := d.Pipeline
	spec.Steps[0].Name = "Build"
	var after dto.TaskDetail
	e.mustStatus(e.browser("POST", url, dto.RetryRequest{From: "code", Text: "  also the empty card  ", Pipeline: &spec, TimeLimitS: 4 * 3600}), 200).JSON(&after)
	if after.Status != "queued" || after.TimeLimitS != 4*3600 || after.Steps[0].Name != "Build" || len(after.RetryFrom) != 0 ||
		len(after.RetryMessages) != 1 || after.RetryMessages[0].Text != "also the empty card" {
		t.Fatalf("after: %s %d %q from %v messages %v", after.Status, after.TimeLimitS, after.Steps[0].Name, after.RetryFrom, after.RetryMessages)
	}
	a := *n.claim().Assignment
	if !strings.Contains(a.Prompt, "also the empty card") || a.Step.Name != "Build" {
		t.Fatalf("assignment: %q %q", a.Step.Name, a.Prompt)
	}
	// the saved pipeline is untouched
	var saved []dto.Pipeline
	e.mustStatus(e.browser("GET", "/api/pipelines", nil), 200).JSON(&saved)
	for _, p := range saved {
		if strings.Contains(p.YAML, "Build") {
			t.Fatalf("the saved pipeline changed: %s", p.YAML)
		}
	}
}

// A canceled task is retried, its list row and detail say when it began and how long it worked.
func TestRetryOfACanceledTaskAndTheTimesOfTheList(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	task := s1Task(e, s1Project(e, "shop"), "Default")
	a := *n.claim().Assignment
	n.started(a, "0123456789012345678901234567890123456789")
	e.mustStatus(e.browser("POST", fmt.Sprintf("/api/tasks/%d/cancel", task.ID), nil), 200)
	d := getTask(e, task.ID)
	if strings.Join(d.Actions, ",") != "retry" || strings.Join(d.RetryFrom, ",") != "code" || d.StartedAt == nil || d.FinishedAt == nil {
		t.Fatalf("actions %v from %v started %v finished %v", d.Actions, d.RetryFrom, d.StartedAt, d.FinishedAt)
	}
	var list dto.TaskList
	e.mustStatus(e.browser("GET", "/api/tasks", nil), 200).JSON(&list)
	if len(list.Items) != 1 || list.Items[0].StartedAt == nil || list.Items[0].FinishedAt == nil || list.Items[0].RunTimeS != d.RunTimeS {
		t.Fatalf("row %+v detail run time %d", list.Items, d.RunTimeS)
	}
	e.mustStatus(e.browser("POST", fmt.Sprintf("/api/tasks/%d/retry", task.ID), nil), 200)
	d = getTask(e, task.ID)
	if d.Status != "queued" || d.FinishedAt != nil || d.StartedAt == nil {
		t.Fatalf("%s started %v finished %v", d.Status, d.StartedAt, d.FinishedAt)
	}
}

func TestLogTimesRoute(t *testing.T) {
	e := newEnv(t)
	e.signUp()
	n := e.newWorker("vm")
	task := s1Task(e, s1Project(e, "shop"), "Default")
	a := *n.claim().Assignment
	off := n.logs(a, 0, "first line\n")
	e.k.Clock.Advance(2 * time.Second)
	n.logs(a, off, "second line\n")
	url := fmt.Sprintf("/api/tasks/%d/steps/%d/log-times?attempt=1", task.ID, a.StepID)
	var lt dto.LogTimes
	e.mustStatus(e.browser("GET", url, nil), 200).JSON(&lt)
	if len(lt.Times) != 2 || lt.Times[0][0] != 0 || lt.Times[1][0] != off || lt.Times[1][1] <= lt.Times[0][1] {
		t.Fatalf("times %v", lt.Times)
	}
	// from a later offset: the entry before it, then the ones after
	e.mustStatus(e.browser("GET", url+"&offset=3", nil), 200).JSON(&lt)
	if len(lt.Times) != 2 || lt.Times[0][0] != 0 {
		t.Fatalf("offset 3: %v", lt.Times)
	}
	e.mustStatus(e.browser("GET", fmt.Sprintf("%s&offset=%d", url, off), nil), 200).JSON(&lt)
	if len(lt.Times) != 1 || lt.Times[0][0] != off {
		t.Fatalf("offset %d: %v", off, lt.Times)
	}
	// a log without times (an older one, or no run) is an empty list, not an error
	e.mustStatus(e.browser("GET", fmt.Sprintf("/api/tasks/%d/steps/%d/log-times?attempt=7", task.ID, a.StepID), nil), 200).JSON(&lt)
	if len(lt.Times) != 0 {
		t.Fatalf("%v", lt.Times)
	}
	if r := e.browser("GET", fmt.Sprintf("/api/tasks/%d/steps/%d/log-times?attempt=x", task.ID, a.StepID), nil); r.StatusCode != 400 {
		t.Fatalf("a bad attempt: %d", r.StatusCode)
	}
	if r := e.browser("GET", fmt.Sprintf("/api/tasks/%d/steps/%d/log-times", task.ID+99, a.StepID), nil); r.StatusCode != 404 {
		t.Fatalf("another task's step: %d", r.StatusCode)
	}
	// session only: a worker key is not accepted here
	if r := n.call("GET", url, nil); r.StatusCode != 401 {
		t.Fatalf("a worker key: %d", r.StatusCode)
	}
}
