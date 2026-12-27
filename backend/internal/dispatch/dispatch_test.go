package dispatch_test

import (
	"sync"
	"testing"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/flow"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

func idleReason(r protocol.ClaimResponse) string {
	if r.IdleReason == nil {
		return ""
	}
	return *r.IdleReason
}

// codeFor evaluates Eligibility for the first queued step of the task.
func codeFor(t *testing.T, k *testkit.Kit, w store.Worker, task store.Task) string {
	t.Helper()
	views, err := dispatch.Views(k.Ctx, k.St.Q(), k.Clock.Now(), k.Set.Lease)
	k.Must(err)
	var v dispatch.WorkerView
	for _, x := range views {
		if x.W.ID == w.ID {
			v = x
		}
	}
	task = k.Reload(task.ID)
	proj, _ := k.St.Q().ProjectByID(k.Ctx, task.ProjectID)
	repo, _ := k.St.Q().RepositoryByID(k.Ctx, task.RepositoryID)
	spec, _ := flow.SpecOf(task)
	steps := k.Steps(task.ID)
	st := steps[0]
	allowed, _ := k.St.Q().ProjectWorkerIDs(k.Ctx, proj.ID)
	started, _ := k.St.Q().ProjectStartedActive(k.Ctx, proj.ID)
	return dispatch.Eligibility(v, dispatch.Candidate{Step: st, Task: task, Spec: spec.Steps[0], Project: proj, Allowed: allowed,
		RepoURL: repo.URL, StartedActive: started}, false, k.Clock.Now())
}

func TestEligibilityCodes(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	task := k.Task(p, r, k.FullSpec(), nil)
	ok := k.Worker("ok", 2, nil)
	if c := codeFor(t, k, ok, task); c != dto.EligOK {
		t.Fatalf("ok: %s", c)
	}
	cases := map[string]func(*store.WorkerInfo){
		dto.EligNoProfile:      func(i *store.WorkerInfo) { i.Profiles[0].Name = "codex" },
		dto.EligSignInRequired: func(i *store.WorkerInfo) { i.Profiles[0].Status = "sign_in_required" },
		dto.EligLimitReached:   func(i *store.WorkerInfo) { i.Profiles[0].Status = "limit_reached" },
		dto.EligUnreachable:    func(i *store.WorkerInfo) { i.Profiles[0].Status = "unreachable" },
		dto.EligModelMissing:   func(i *store.WorkerInfo) { i.Profiles[0].Status = "model_missing" },
	}
	n := 0
	for want, mut := range cases {
		n++
		w := k.Worker("w"+string(rune('a'+n)), 2, mut)
		if c := codeFor(t, k, w, task); c != want {
			t.Errorf("want %s, got %s", want, c)
		}
	}
	// a step that needs more slots than the worker has: too_small
	big := k.Task(p, r, k.Spec("name: Big\nsteps:\n  - {id: code, type: agent, profile: claude, slots: 3}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"), nil)
	if c := codeFor(t, k, ok, big); c != dto.EligTooSmall {
		t.Errorf("a 3-slot step on a 2-slot worker: %s", c)
	}
	// limit_reached ends at available_at
	w := k.Worker("limited", 2, func(i *store.WorkerInfo) {
		i.Profiles[0].Status = "limit_reached"
		i.AvailableAt["claude"] = k.Clock.Now().Add(time.Hour)
	})
	if c := codeFor(t, k, w, task); c != dto.EligLimitReached {
		t.Errorf("limit: %s", c)
	}
	k.Clock.Advance(2 * time.Hour)
	k.Beat(w, nil)
	if c := codeFor(t, k, w, task); c != dto.EligOK {
		t.Errorf("after the reset time: %s", c)
	}
	// offline
	k.Clock.Advance(3 * time.Minute)
	if c := codeFor(t, k, w, task); c != dto.EligOffline {
		t.Errorf("offline: %s", c)
	}
	// paused (dashboard) and needs_attention (blocking problem)
	pw := k.Worker("paused", 2, nil)
	k.Must(k.St.Q().SetWorkerPaused(k.Ctx, pw.ID, true))
	if c := codeFor(t, k, pw, task); c != dto.EligPaused {
		t.Errorf("paused: %s", c)
	}
	bw := k.Worker("broken", 2, nil)
	_, err := k.F.Heartbeat(k.Ctx, bw.ID, protocol.HeartbeatRequest{State: "ready", Problems: []protocol.Problem{{Code: "docker_down", Message: "Docker is not running", Blocking: true}}})
	k.Must(err)
	if c := codeFor(t, k, bw, task); c != dto.EligNeedsAttention {
		t.Errorf("attention: %s", c)
	}
	if r := k.Claim(bw); idleReason(r) != protocol.IdleNeedsAttention {
		t.Errorf("claim idle: %s", idleReason(r))
	}
	if r := k.Claim(pw); idleReason(r) != protocol.IdlePaused {
		t.Errorf("claim idle: %s", idleReason(r))
	}
	// machine-side pause
	mw := k.Worker("machine", 2, nil)
	_, err = k.F.Heartbeat(k.Ctx, mw.ID, protocol.HeartbeatRequest{State: "paused"})
	k.Must(err)
	if r := k.Claim(mw); idleReason(r) != protocol.IdlePaused {
		t.Errorf("machine pause: %s", idleReason(r))
	}
}

func TestEligibilityProjectAndTaskRules(t *testing.T) {
	k := testkit.New(t)
	// not_allowed / not_selected
	p, r := k.Project("shop", func(p *store.Project) { p.AllWorkers = false })
	a, b := k.Worker("a", 2, nil), k.Worker("b", 2, nil)
	task := k.Task(p, r, k.FullSpec(), nil)
	if c := codeFor(t, k, a, task); c != dto.EligNotAllowed {
		t.Fatalf("not_allowed: %s", c)
	}
	k.Must(k.St.Q().SetProjectWorkers(k.Ctx, p.ID, []int64{a.ID}))
	if c := codeFor(t, k, a, task); c != dto.EligOK {
		t.Fatalf("allowed: %s", c)
	}
	if c := codeFor(t, k, b, task); c != dto.EligNotAllowed {
		t.Fatalf("b: %s", c)
	}
	k.Must(k.St.Q().SetProjectWorkers(k.Ctx, p.ID, []int64{a.ID, b.ID}))
	pinned := k.Task(p, r, k.FullSpec(), func(in *flow.NewTaskInput) { in.WorkerID = &a.ID })
	if c := codeFor(t, k, b, pinned); c != dto.EligNotSelected {
		t.Fatalf("not_selected: %s", c)
	}
	// missing_capability: step needs gpu; file:// needs local_repos
	spec := k.Spec("name: G\nsteps:\n  - {id: code, type: agent, profile: claude, needs: [gpu]}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n")
	g := k.Task(p, r, spec, nil)
	if c := codeFor(t, k, a, g); c != dto.EligMissingCapability {
		t.Fatalf("capability: %s", c)
	}
	lp, err := k.St.Q().CreateProject(k.Ctx, store.Project{Name: "loc", Color: "#000", AllWorkers: true, MaxTasks: 3, TimeLimitS: 100, OnNodeLost: "ask", TestCommand: "x"}, k.Clock.Now())
	k.Must(err)
	lr, err := k.St.Q().CreateRepository(k.Ctx, store.Repository{ProjectID: lp.ID, Name: "l", URL: "file:///srv/repo", Provider: "local", BaseBranch: "main"}, k.Clock.Now())
	k.Must(err)
	lt := k.Task(lp, lr, k.FullSpec(), nil)
	if c := codeFor(t, k, a, lt); c != dto.EligMissingCapability {
		t.Fatalf("local_repos: %s", c)
	}
	la := k.Worker("local", 2, func(i *store.WorkerInfo) { i.Capabilities = []string{"docker", "local_repos"} })
	if c := codeFor(t, k, la, lt); c != dto.EligOK {
		t.Fatalf("local ok: %s", c)
	}
}

func TestProjectLimitAndProfileBusy(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", func(p *store.Project) { p.MaxTasks = 1 })
	w := k.Worker("w", 4, func(i *store.WorkerInfo) { i.Profiles[0].MaxConcurrent = 1 })
	t1 := k.Task(p, r, k.FullSpec(), nil)
	t2 := k.Task(p, r, k.FullSpec(), nil)
	a := k.MustClaim(w)
	if a.TaskID != t1.ID {
		t.Fatalf("queue order: %d", a.TaskID)
	}
	if c := codeFor(t, k, w, t2); c != dto.EligProjectLimit {
		t.Fatalf("project_limit: %s", c)
	}
	// another project's task hits the profile limit (max_concurrent 1)
	p2, r2 := k.Project("other", nil)
	t3 := k.Task(p2, r2, k.FullSpec(), nil)
	if c := codeFor(t, k, w, t3); c != dto.EligProfileBusy {
		t.Fatalf("profile_busy: %s", c)
	}
	if got := k.Claim(w); got.Assignment != nil || idleReason(got) != protocol.IdleNoMatch {
		t.Fatalf("claim: %+v", got)
	}
	// once the first task moves on to a check (no profile) the second may start: still project_limit as t1 is started+active
	k.Pass(w, a)
	if c := codeFor(t, k, w, t2); c != dto.EligProjectLimit {
		t.Fatalf("project_limit stays while t1 is active: %s", c)
	}
}

func claimedCount(t *testing.T, k *testkit.Kit) (map[int64]int, int) {
	t.Helper()
	rows, err := k.Pool.Query(k.Ctx, `SELECT worker_id, sum(CASE WHEN slots = -1 THEN 99 ELSE slots END), count(*) FROM steps WHERE status='running' GROUP BY worker_id`)
	k.Must(err)
	defer rows.Close()
	used := map[int64]int{}
	total := 0
	for rows.Next() {
		var wid int64
		var s, n int
		k.Must(rows.Scan(&wid, &s, &n))
		used[wid], total = s, total+n
	}
	return used, total
}

func TestTwentyParallelClaimsNeverExceedSlots(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", func(p *store.Project) { p.MaxTasks = 50 })
	workers := []store.Worker{k.Worker("w1", 2, nil), k.Worker("w2", 3, nil), k.Worker("w3", 1, nil)}
	for i := 0; i < 15; i++ {
		k.Task(p, r, k.FullSpec(), nil)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	seen := map[int64]int{}
	for i := 0; i < 20; i++ {
		w := workers[i%3]
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := k.D.Claim(k.Ctx, w.ID)
			if err != nil {
				t.Error(err)
				return
			}
			if resp.Assignment != nil {
				mu.Lock()
				seen[resp.Assignment.StepID]++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	for id, n := range seen {
		if n != 1 {
			t.Errorf("step %d handed out %d times", id, n)
		}
	}
	used, total := claimedCount(t, k)
	limits := map[int64]int{workers[0].ID: 2, workers[1].ID: 3, workers[2].ID: 1}
	for wid, s := range used {
		if s > limits[wid] {
			t.Errorf("worker %d holds %d slots, limit %d", wid, s, limits[wid])
		}
	}
	if total != 6 || len(seen) != 6 {
		t.Fatalf("expected the 6 slots to be filled exactly: running=%d handed=%d", total, len(seen))
	}
}

const smallYAML = "name: Small\nsteps:\n  - {id: code, type: agent, profile: claude}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"
const bigYAML = "name: Big\nsteps:\n  - {id: code, type: agent, profile: claude, slots: all}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n"

func TestWholeWorkerReservationBlocksOvertaking(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", func(p *store.Project) { p.MaxTasks = 10 })
	small, big := k.Spec(smallYAML), k.Spec(bigYAML)
	w1 := k.Worker("w1", 2, nil)
	small1 := k.Task(p, r, small, nil)
	a1 := k.MustClaim(w1)
	if a1.TaskID != small1.ID {
		t.Fatal("setup")
	}
	bigTask := k.Task(p, r, big, nil)
	small2 := k.Task(p, r, small, nil)
	// w1 has one free slot; the whole-worker step does not fit: w1 reserves and returns nothing
	resp := k.Claim(w1)
	if resp.Assignment != nil || idleReason(resp) != protocol.IdleReserved || resp.ReservedFor == nil || *resp.ReservedFor != bigTask.ID {
		t.Fatalf("expected a reservation, got %+v (%s)", resp, idleReason(resp))
	}
	if s := k.Step(bigTask.ID, "code"); s.ReservedWorkerID == nil || *s.ReservedWorkerID != w1.ID {
		t.Fatalf("reservation not stored: %+v", s)
	}
	if resp = k.Claim(w1); resp.Assignment != nil {
		t.Fatal("a small step overtook the reserved one")
	}
	if k.Step(small2.ID, "code").Status != "queued" {
		t.Fatal("small2 must still be queued")
	}
	// the running small step finishes: w1 now takes the whole-worker step alone
	k.Pass(w1, a1)
	got := k.MustClaim(w1)
	if got.TaskID != bigTask.ID || got.Slots != 2 || got.Limits.CPUs != 4 {
		t.Fatalf("whole-worker step: %+v", got)
	}
	if s := k.Step(bigTask.ID, "code"); s.ReservedWorkerID != nil {
		t.Fatal("reservation must clear when the step starts")
	}
	if resp = k.Claim(w1); resp.Assignment != nil {
		t.Fatal("nothing may run next to a whole-worker step")
	}
	// when it is done, the small task runs
	k.Pass(w1, got)
	if again := k.MustClaim(w1); again.TaskID != small2.ID {
		t.Fatalf("small2 should run next: %+v", again)
	}
}

func TestReservationOfDeadWorkerIsTakenOver(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", func(p *store.Project) { p.MaxTasks = 10 })
	small, big := k.Spec(smallYAML), k.Spec(bigYAML)
	w1, w2 := k.Worker("w1", 2, nil), k.Worker("w2", 2, nil)
	k.Task(p, r, small, nil)
	k.MustClaim(w1)
	k.Task(p, r, small, nil)
	k.MustClaim(w2)
	bigTask := k.Task(p, r, big, nil)
	if idleReason(k.Claim(w1)) != protocol.IdleReserved {
		t.Fatal("w1 should reserve")
	}
	// w2 is busy too, and w1's reservation is live: w2 skips the step
	if resp := k.Claim(w2); resp.Assignment != nil || idleReason(resp) == protocol.IdleReserved {
		t.Fatalf("w2 must not take a live reservation: %+v", resp)
	}
	// w1 stops reporting: its reservation is no longer live and w2 takes it over
	k.Clock.Advance(2 * time.Minute)
	k.Beat(w2, nil)
	resp := k.Claim(w2)
	if idleReason(resp) != protocol.IdleReserved {
		t.Fatalf("w2 should take over the reservation: %+v", resp)
	}
	if s := k.Step(bigTask.ID, "code"); s.ReservedWorkerID == nil || *s.ReservedWorkerID != w2.ID {
		t.Fatalf("reserved by %v", s.ReservedWorkerID)
	}
}

func TestAssignmentContent(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", func(p *store.Project) { p.Instructions = "Be terse." })
	spec := k.Spec("name: S\nsteps:\n  - {id: code, type: agent, profile: claude, prompt: be careful, secrets: [API_KEY]}\n  - {id: test, type: check, run: 'go test ./...'}\n  - {id: approve, type: approval}\n  - {id: pr, type: pull_request}\n")
	k.Must(k.St.Q().UpsertSecret(k.Ctx, p.ID, "API_KEY", k.Box.Seal("sekret-value", []byte("secret:"+itoa(p.ID)+":API_KEY")), k.Clock.Now()))
	task := k.Task(p, r, spec, func(in *flow.NewTaskInput) { in.DoneWhen = "it works" })
	w := k.Worker("w", 2, nil)
	a := k.MustClaim(w)
	if a.Repo.URL != r.URL || a.Repo.NeedsCredential || a.Repo.BaseSHA != nil || a.Project != "shop" || a.TaskTitle != task.Title {
		t.Fatalf("repo/meta %+v", a)
	}
	if len(a.Secrets) != 1 || a.Secrets[0] != "API_KEY" || a.Push != nil || a.HasPatch || a.Run != "" {
		t.Fatalf("fields %+v", a)
	}
	for _, want := range []string{"Be terse.", "it works", "be careful", "AGENTS.md"} {
		if !contains(a.Prompt, want) {
			t.Errorf("prompt misses %q", want)
		}
	}
	k.Pass(w, a)
	c := k.MustClaim(w)
	if c.Run != "go test ./..." || c.Profile != "" || c.Prompt != "" || c.Secrets == nil || c.Repo.BaseSHA != nil {
		t.Fatalf("check %+v", c)
	}
}

func itoa(n int64) string {
	return string([]byte(func() []byte {
		if n == 0 {
			return []byte("0")
		}
		var b []byte
		for ; n > 0; n /= 10 {
			b = append([]byte{byte('0' + n%10)}, b...)
		}
		return b
	}()))
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

var _ = pipeline.TypeAgent
