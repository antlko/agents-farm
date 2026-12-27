package runner

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"agent-farm/internal/compose"
	"agent-farm/internal/node/container"
	"agent-farm/internal/protocol"
)

// Real-Docker tests of the started services (FARM_DOCKER_TESTS=1). The three presets
// are pulled from Docker Hub the first time. Every container and network these tests
// make carries the labels of the test's own worker home, and dockerEnv removes them.

var hexPassword = regexp.MustCompile(`[0-9a-f]{48}`)

func presetServices(t *testing.T, id string) []protocol.Service {
	t.Helper()
	for _, p := range compose.Presets() {
		if p.ID == id {
			svcs, probs := compose.Parse(p.Compose)
			if len(probs) > 0 {
				t.Fatalf("preset %s: %v", id, probs)
			}
			return svcs
		}
	}
	t.Fatalf("no preset %s", id)
	return nil
}

// ownService is a service made of the test image (it has sh) that runs a command.
func ownService(name string, health *protocol.ServiceHealth, cmd ...string) protocol.Service {
	return protocol.Service{Name: name, Image: testImage(), Env: map[string]string{}, Command: cmd, Entrypoint: []string{},
		Tmpfs: []string{}, DependsOn: []string{}, FarmEnv: map[string]string{}, MemoryMB: 128, Health: health}
}

// svcStep is a step with services that is not started: the tests call the parts.
func svcStep(t *testing.T, e *env, svcs []protocol.Service) *Step {
	t.Helper()
	a := e.assign(1, "check")
	a.Services = svcs
	s := e.r.newStep(a)
	var err error
	if s.log, err = newSink(filepath.Join(t.TempDir(), "step.log"), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.log.Close)
	return s
}

func inspectJSON(t *testing.T, id string) map[string]any {
	t.Helper()
	out, err := exec.Command("docker", "inspect", id).Output()
	if err != nil {
		t.Fatal(err)
	}
	var arr []map[string]any
	if err := json.Unmarshal(out, &arr); err != nil || len(arr) != 1 {
		t.Fatalf("inspect: %v %s", err, out)
	}
	return arr[0]
}

func strs(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

// TestDockerPresetsBecomeHealthyAndAcceptTheGeneratedPassword is the proof that the
// flags of serviceSpec (7 capabilities, no-new-privileges, tmpfs, limits) are enough
// for the official images: each preset must become healthy and a client in the step
// network must log in with the password the step gets.
func TestDockerPresetsBecomeHealthyAndAcceptTheGeneratedPassword(t *testing.T) {
	login := map[string]struct{ script, bad string }{
		"postgres": {`psql "$DATABASE_URL" -tAc 'select 40+2'`,
			`PGPASSWORD=wrong psql -h postgres -U postgres -d app -tAc 'select 1'`},
		"mysql": {`MYSQL_PWD="$FARM_PASSWORD" mysql -h mysql -u app app -N -e 'select 40+2'`,
			`MYSQL_PWD=wrong mysql -h mysql -u app app -N -e 'select 1'`},
		"redis": {`redis-cli -u "$REDIS_URL" ping`, ``},
	}
	for _, p := range compose.Presets() {
		t.Run(p.ID, func(t *testing.T) {
			e := dockerEnv(t)
			svcs := presetServices(t, p.ID)
			s := svcStep(t, e, svcs)
			ctx := context.Background()
			if f := s.prepareServices(ctx); f != nil {
				t.Fatalf("prepare: %+v", f.res)
			}
			net := s.networkName()
			if err := e.r.Docker.NetworkCreate(ctx, net, s.labels()); err != nil {
				t.Fatal(err)
			}
			begin := time.Now()
			if f := s.startServices(ctx, net); f != nil {
				t.Fatalf("start: %+v\n%s", f.res, e.fake.Log(1, 1))
			}
			t.Logf("%s ready after %s", p.ID, time.Since(begin).Round(100*time.Millisecond))

			items, err := e.r.Docker.StepContainers(ctx, e.paths.Home, 1, 1)
			if err != nil || len(items) != 1 || items[0].Service != p.Name {
				t.Fatalf("containers %+v %v", items, err)
			}
			info := inspectJSON(t, items[0].ID)
			state := info["State"].(map[string]any)
			if h, ok := state["Health"].(map[string]any); !ok || h["Status"] != "healthy" {
				t.Errorf("not healthy: %v", state["Health"])
			}
			host := info["HostConfig"].(map[string]any)
			if got := strs(host["CapDrop"]); len(got) != 1 || got[0] != "ALL" {
				t.Errorf("CapDrop %v", got)
			}
			got := strs(host["CapAdd"]) // Docker lists them as CAP_X, sorted
			for i := range got {
				got[i] = strings.TrimPrefix(got[i], "CAP_")
			}
			want := ServiceCaps()
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("CapAdd %v, want %v", got, want)
			}
			if so := strs(host["SecurityOpt"]); len(so) != 1 || so[0] != "no-new-privileges" {
				t.Errorf("SecurityOpt %v", so)
			}
			if host["Privileged"] != false || host["PidsLimit"].(float64) != servicePids || host["NanoCpus"].(float64) != 1e9 ||
				host["Memory"] != host["MemorySwap"] {
				t.Errorf("limits: %v %v %v %v", host["Privileged"], host["PidsLimit"], host["NanoCpus"], host["Memory"])
			}
			if b, _ := host["Binds"].([]any); len(b) != 0 {
				t.Errorf("binds %v", b)
			}
			if pb, _ := host["PortBindings"].(map[string]any); len(pb) != 0 {
				t.Errorf("published ports %v", pb)
			}
			if rp := host["RestartPolicy"].(map[string]any); rp["Name"] != "no" && rp["Name"] != "" {
				t.Errorf("restart policy %v", rp)
			}
			for _, m := range info["Mounts"].([]any) {
				if ty := m.(map[string]any)["Type"]; ty != "tmpfs" {
					t.Errorf("a %v mount: %v", ty, m)
				}
			}

			// a client of the same image, in the step network, with the variables the step gets
			env := map[string]string{"FARM_PASSWORD": s.farmPassword}
			for _, sv := range svcs {
				for k, v := range sv.FarmEnv {
					env[k] = compose.Expand(v, s.farmPassword)
				}
			}
			run := func(script string) (int, string) {
				code, out, err := e.r.Docker.RunOnce(ctx, container.RunSpec{
					Image: svcs[0].Image, Network: net, Labels: s.labels(), Env: env, Entrypoint: "sh", Args: []string{"-c", script},
				})
				if err != nil {
					t.Fatal(err)
				}
				return code, out
			}
			if code, out := run(login[p.ID].script); code != 0 || !strings.Contains(out, "42") && !strings.Contains(out, "PONG") {
				t.Errorf("login failed (exit %d): %s", code, strings.ReplaceAll(out, s.farmPassword, "***"))
			}
			if bad := login[p.ID].bad; bad != "" {
				if code, out := run(bad); code == 0 {
					t.Errorf("a wrong password was accepted: %s", out)
				}
			}

			// the password reaches the step container, not argv
			for _, a := range s.serviceSpec(svcs[0], net).Argv(true) {
				if strings.Contains(a, s.farmPassword) {
					t.Errorf("the password is on the command line: %s", a)
				}
			}

			e.r.cleanupStep(1, 1, s.dir, true)
			e.noLeftovers()
		})
	}
}

// TestDockerServiceFailureHasLogTailAndNoPassword: an image that exits ends the step
// with service_failed, the step log has the tail of the service, masked.
func TestDockerServiceFailureHasLogTailAndNoPassword(t *testing.T) {
	e := dockerEnv(t)
	bad := ownService("crashy", nil, "sh", "-c", "env; echo boom-line; exit 3")
	bad.Env = map[string]string{"SECRET_THING": "${FARM_PASSWORD}"}
	a := e.assign(1, "check")
	a.Run = "echo must-not-run"
	a.Services = []protocol.Service{bad}
	res := e.runStep(a)
	if res.Outcome != protocol.OutcomeError || res.ReasonCode == nil || *res.ReasonCode != protocol.ReasonServiceFailed {
		t.Fatalf("result %+v (%s)", res, msg(res))
	}
	log := e.fake.Log(1, 1)
	if !strings.Contains(log, "boom-line") || !strings.Contains(log, "SECRET_THING=***") || hexPassword.MatchString(log) || hexPassword.MatchString(msg(res)) {
		t.Errorf("log tail wrong or leaks the password:\n%s", log)
	}
	if !strings.Contains(msg(res), "crashy") || !strings.Contains(msg(res), "boom-line") || strings.Contains(log, "must-not-run") {
		t.Errorf("message %q", msg(res))
	}
	e.noLeftovers()
}

// TestDockerStepReachesAStartedServiceAndHidesItsPassword is the whole path of a
// check step with the Postgres preset: it is reachable by name, the variables are set,
// the password is not in the log, and nothing is left.
func TestDockerStepReachesAStartedServiceAndHidesItsPassword(t *testing.T) {
	e := dockerEnv(t)
	a := e.assign(1, "check")
	a.Services = presetServices(t, "postgres")
	a.Env = map[string]string{"CRM_HOST": "10.0.0.5"}
	a.Run = `nc -z postgres 5432 && echo reached-postgres
echo "url=$DATABASE_URL"
echo "pw=$FARM_PASSWORD"
echo "host=$CRM_HOST"
case "$DATABASE_URL" in postgres://postgres:*@postgres:5432/app?sslmode=disable) echo url-shape-ok;; esac`
	res := e.runStep(a)
	log := e.fake.Log(1, 1)
	if res.Outcome != protocol.OutcomePassed {
		t.Fatalf("result %+v (%s)\n%s", res, msg(res), log)
	}
	for _, want := range []string{"reached-postgres", "pw=***", "url=postgres://postgres:***@postgres:5432/app", "url-shape-ok", "host=10.0.0.5"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
	if hexPassword.MatchString(log) {
		t.Errorf("the password is in the log:\n%s", log)
	}
	e.noLeftovers()
}

func waitService(t *testing.T, e *env, step int64) string {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		items, _ := e.r.Docker.StepContainers(context.Background(), e.paths.Home, step, 1)
		for _, it := range items {
			if it.Service != "" {
				return it.ID
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the service container never appeared")
	return ""
}

var neverHealthy = &protocol.ServiceHealth{Test: []string{"CMD", "false"}, IntervalS: 1, TimeoutS: 1, Retries: 100}

func TestDockerStopDuringTheWaitForAService(t *testing.T) {
	for _, reason := range []string{StopLocal, StopCanceled} {
		t.Run(reason, func(t *testing.T) {
			e := dockerEnv(t)
			a := e.assign(1, "check")
			a.Run = "echo must-not-run"
			a.Services = []protocol.Service{ownService("slow", neverHealthy, "sleep", "300")}
			e.fake.Enqueue(a)
			e.fake.Queue = nil
			e.fake.CurrentAttempt[1] = 1
			s := e.r.Start(e.ctx, a)
			waitService(t, e, 1)
			s.Stop(reason)
			select {
			case <-s.Done():
			case <-time.After(30 * time.Second):
				t.Fatal("the step did not end after the stop")
			}
			if reason == StopLocal {
				res, err := e.fake.WaitResult(1, 1, 10*time.Second)
				if err != nil || res.ReasonCode == nil || *res.ReasonCode != protocol.ReasonStoppedOnWorker {
					t.Fatalf("result %+v %v", res, err)
				}
			} else if _, ok := e.fake.Result(1, 1); ok {
				t.Fatal("a canceled step sends no result")
			}
			e.noLeftovers()
		})
	}
}

// TestDockerWorkerRestartWhileServicesStartReleasesTheStep: the worker dies while a
// service is not ready yet. The step has no container, so it is given back (draining),
// and the leftover containers and the network are removed.
func TestDockerWorkerRestartWhileServicesStartReleasesTheStep(t *testing.T) {
	e := dockerEnv(t)
	a := e.assign(1, "check")
	a.Run = "echo must-not-run"
	a.Services = []protocol.Service{ownService("slow", neverHealthy, "sleep", "300")}
	e.fake.Enqueue(a)
	e.fake.Queue = nil
	e.fake.CurrentAttempt[1] = 1
	ctx, crash := context.WithCancel(context.Background())
	s := e.r.Start(ctx, a)
	waitService(t, e, 1)
	crash()
	<-s.Done()
	if _, ok := e.fake.Result(1, 1); ok {
		t.Fatal("a crashed worker sends no result")
	}
	if ns, _ := e.r.Docker.ListNetworks(context.Background(), e.paths.Home); len(ns) != 1 {
		t.Fatalf("the network should still be there: %v", ns)
	}
	e.rebuild()
	rows, _ := e.st.Running()
	if len(rows) != 1 || rows[0].Container != "" || rows[0].Network == "" {
		t.Fatalf("state rows: %+v", rows)
	}
	s2, _ := e.r.Resume(context.Background(), rows[0])
	res, err := e.fake.WaitResult(1, 1, 60*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	<-s2.Done()
	if res.Outcome != protocol.OutcomeReleased || *res.ReasonCode != protocol.ReasonDraining {
		t.Fatalf("result %+v", res)
	}
	e.noLeftovers()
}

// TestDockerWorkerRestartWhileTheStepRunsKeepsTheLogMasked: the worker dies while the
// step runs with services. After the restart the right container is resumed (not a
// service), the replayed log is masked and the services are removed at the end.
func TestDockerWorkerRestartWhileTheStepRunsKeepsTheLogMasked(t *testing.T) {
	e := dockerEnv(t)
	a := e.assign(1, "check")
	a.Services = []protocol.Service{ownService("helper", nil, "sleep", "300")}
	a.Run = `echo "first pw=$FARM_PASSWORD"
sleep 6
echo "second pw=$FARM_PASSWORD"`
	e.fake.Enqueue(a)
	e.fake.Queue = nil
	e.fake.CurrentAttempt[1] = 1
	ctx, crash := context.WithCancel(context.Background())
	s := e.r.Start(ctx, a)
	id := waitContainer(t, e, 1)
	if found, ok, err := e.r.Docker.FindContainer(context.Background(), e.paths.Home, 1, 1); err != nil || !ok || !strings.HasPrefix(id, found) {
		t.Fatalf("FindContainer returned %q (%v %v), the step container is %q", found, ok, err, id)
	}
	deadline := time.Now().Add(30 * time.Second)
	for !strings.Contains(e.fake.Log(1, 1), "first pw=") {
		if time.Now().After(deadline) {
			t.Fatalf("no output:\n%s", e.fake.Log(1, 1))
		}
		time.Sleep(100 * time.Millisecond)
	}
	crash()
	<-s.Done()
	e.rebuild()
	rows, _ := e.st.Running()
	if len(rows) != 1 {
		t.Fatalf("rows %+v", rows)
	}
	s2, _ := e.r.Resume(context.Background(), rows[0])
	res, err := e.fake.WaitResult(1, 1, 90*time.Second)
	if err != nil {
		t.Fatalf("%v\n%s", err, e.fake.Log(1, 1))
	}
	<-s2.Done()
	log := e.fake.Log(1, 1)
	if res.Outcome != protocol.OutcomePassed || strings.Count(log, "first pw=***") != 1 || strings.Count(log, "second pw=***") != 1 || hexPassword.MatchString(log) {
		t.Fatalf("result %+v (%s)\n%s", res, msg(res), log)
	}
	e.noLeftovers()
}

// TestDockerServiceWithoutHealthCheckIsReadyAfterTwoSeconds
func TestDockerServiceWithoutHealthCheckIsReadyAfterTwoSeconds(t *testing.T) {
	e := dockerEnv(t)
	s := svcStep(t, e, []protocol.Service{ownService("plain", nil, "sleep", "300")})
	ctx := context.Background()
	if f := s.prepareServices(ctx); f != nil {
		t.Fatalf("%+v", f.res)
	}
	net := s.networkName()
	if err := e.r.Docker.NetworkCreate(ctx, net, s.labels()); err != nil {
		t.Fatal(err)
	}
	begin := time.Now()
	if f := s.startServices(ctx, net); f != nil {
		t.Fatalf("%+v", f.res)
	}
	if d := time.Since(begin); d < 2*time.Second {
		t.Errorf("ready after %s, want at least 2 s", d)
	}
	e.r.cleanupStep(1, 1, s.dir, true)
	e.noLeftovers()
}

// dbServiceWithSecret is a service that is healthy only when it was given the project
// secret (expanded from ${DB_PASSWORD}), and a step value that holds it.
func dbServiceWithSecret() protocol.Service {
	sv := ownService("helper", &protocol.ServiceHealth{Test: []string{"CMD-SHELL", `printenv PW | grep -qx svc-secret-777`}, IntervalS: 1, TimeoutS: 3, Retries: 20}, "sleep", "300")
	sv.Env = map[string]string{"PW": "${DB_PASSWORD}"}
	sv.FarmEnv = map[string]string{"DATABASE_URL": "x://app:${DB_PASSWORD}@helper/app"}
	return sv
}

// A service takes a project secret: it is expanded in the service and in x-farm-env,
// it is not a variable of the step, and the log is masked.
func TestDockerServiceTakesAProjectSecret(t *testing.T) {
	e := dockerEnv(t)
	e.fake.Secrets["DB_PASSWORD"] = "svc-secret-777"
	a := e.assign(1, "check")
	a.Services = []protocol.Service{dbServiceWithSecret()}
	a.ServiceSecrets = []string{"DB_PASSWORD"}
	a.Run = `echo "url=$DATABASE_URL"
echo "own=${DB_PASSWORD:-unset}"
env | grep -c svc-secret-777 || true`
	res := e.runStep(a)
	log := e.fake.Log(1, 1)
	if res.Outcome != protocol.OutcomePassed {
		t.Fatalf("result %+v (%s)\n%s", res, msg(res), log)
	}
	for _, want := range []string{"url=x://app:***@helper/app", "own=unset"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
	if strings.Contains(log, "svc-secret-777") {
		t.Errorf("the secret is in the log:\n%s", log)
	}
	e.noLeftovers()
}

// After a worker restart the secret may be gone from the server, but the service
// containers still hold it: it is read back and masked before output is uploaded.
func TestDockerWorkerRestartRecoversAServiceSecretForMasking(t *testing.T) {
	e := dockerEnv(t)
	e.fake.Secrets["DB_PASSWORD"] = "svc-secret-777"
	a := e.assign(1, "check")
	a.Services = []protocol.Service{dbServiceWithSecret()}
	a.ServiceSecrets = []string{"DB_PASSWORD"}
	a.Run = `echo "first url=$DATABASE_URL"
sleep 6
echo "second url=$DATABASE_URL"`
	e.fake.Enqueue(a)
	e.fake.Queue = nil
	e.fake.CurrentAttempt[1] = 1
	ctx, crash := context.WithCancel(context.Background())
	s := e.r.Start(ctx, a)
	waitContainer(t, e, 1)
	deadline := time.Now().Add(30 * time.Second)
	for !strings.Contains(e.fake.Log(1, 1), "first url=") {
		if time.Now().After(deadline) {
			t.Fatalf("no output:\n%s", e.fake.Log(1, 1))
		}
		time.Sleep(100 * time.Millisecond)
	}
	crash()
	<-s.Done()
	delete(e.fake.Secrets, "DB_PASSWORD") // gone from the server since
	e.rebuild()
	rows, _ := e.st.Running()
	if len(rows) != 1 {
		t.Fatalf("rows %+v", rows)
	}
	s2, _ := e.r.Resume(context.Background(), rows[0])
	res, err := e.fake.WaitResult(1, 1, 90*time.Second)
	if err != nil {
		t.Fatalf("%v\n%s", err, e.fake.Log(1, 1))
	}
	<-s2.Done()
	log := e.fake.Log(1, 1)
	if res.Outcome != protocol.OutcomePassed || strings.Count(log, "first url=x://app:***@helper/app") != 1 || strings.Count(log, "second url=x://app:***@helper/app") != 1 || strings.Contains(log, "svc-secret-777") {
		t.Fatalf("result %+v (%s)\n%s", res, msg(res), log)
	}
	e.noLeftovers()
}
