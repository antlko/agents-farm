package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-farm/internal/node/container"
	"agent-farm/internal/node/harness"
	"agent-farm/internal/protocol"
)

func svcOf(name string) protocol.Service {
	return protocol.Service{Name: name, Image: "postgres:17", Env: map[string]string{}, Command: []string{}, Entrypoint: []string{},
		Tmpfs: []string{}, DependsOn: []string{}, FarmEnv: map[string]string{}, MemoryMB: 512}
}

func plainStep(t *testing.T, a protocol.Assignment) *Step {
	t.Helper()
	e := newEnv(t)
	s := e.r.newStep(a)
	var err error
	if s.log, err = newSink(filepath.Join(t.TempDir(), "x.log"), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.log.Close)
	return s
}

func TestStepEnvHasServiceValuesPasswordAndSecretsInOrder(t *testing.T) {
	e := newEnv(t)
	a := e.assign(1, "check")
	db := svcOf("db")
	db.FarmEnv = map[string]string{"DATABASE_URL": "postgres://u:${FARM_PASSWORD}@db/app?x=$$y"}
	a.Services = []protocol.Service{db}
	a.Env = map[string]string{"CRM_HOST": "10.0.0.5"}
	a.Secrets = []string{"CRM_PASSWORD"}
	s := e.r.newStep(a)
	s.farmPassword = "pw0123456789"
	s.secretVals["CRM_PASSWORD"] = "crm-secret-1"
	spec, err := s.buildSpec("net")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"CRM_HOST": "10.0.0.5", "DATABASE_URL": "postgres://u:pw0123456789@db/app?x=$y",
		"FARM_PASSWORD": "pw0123456789", "CRM_PASSWORD": "crm-secret-1", "FARM_STEP_KEY": "check"}
	for k, v := range want {
		if spec.Env[k] != v {
			t.Errorf("%s = %q, want %q", k, spec.Env[k], v)
		}
	}
	argv := strings.Join(spec.Argv(true), " ")
	for _, v := range []string{"pw0123456789", "crm-secret-1", "10.0.0.5"} {
		if strings.Contains(argv, v) {
			t.Errorf("value %q is on the command line: %s", v, argv)
		}
	}
	if strings.Contains(argv, "host-gateway") {
		t.Error("no host entry without a reason")
	}
}

func TestStepWithoutServicesGetsNoPassword(t *testing.T) {
	_, env := specFor(t, "check")
	if _, ok := env[protocol.EnvFarmPassword]; ok {
		t.Error("FARM_PASSWORD only goes to a step that has services")
	}
}

func TestHostGatewayIsAddedOnceForAValueThatNamesTheHost(t *testing.T) {
	e := newEnv(t)
	a := e.assign(1, "check")
	a.Env = map[string]string{"CRM_URL": "http://host.docker.internal:8080/x"}
	spec, err := e.r.newStep(a).buildSpec("net")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(strings.Join(spec.Argv(true), " "), "--add-host host.docker.internal:host-gateway"); got != 1 {
		t.Errorf("host entry %d times", got)
	}
	s := e.r.newStep(a)
	if hosts := s.withHostGateway([]string{"host.docker.internal:host-gateway"}, spec.Env); len(hosts) != 1 {
		t.Errorf("duplicated: %v", hosts)
	}
	// a secret value counts too
	a.Env = nil
	s = e.r.newStep(a)
	s.secretVals["X_URL"] = "db://host.docker.internal/x"
	spec, _ = s.buildSpec("net")
	if len(spec.AddHosts) != 1 {
		t.Errorf("hosts %v", spec.AddHosts)
	}
}

func TestCheckSecretNamesRefusesCollisionsAndReservedNames(t *testing.T) {
	e := newEnv(t)
	db := svcOf("db")
	db.FarmEnv = map[string]string{"DATABASE_URL": "x"}
	cases := []struct {
		name string
		edit func(a *protocol.Assignment)
		want string
	}{
		{"fine", func(a *protocol.Assignment) {
			a.Env = map[string]string{"A_B": "1"}
			a.Services = []protocol.Service{db}
		}, ""},
		{"env and secret", func(a *protocol.Assignment) {
			a.Env = map[string]string{"TOKEN_X": "1"}
			a.Secrets = []string{"TOKEN_X"}
		}, "set twice"},
		{"env and farm env", func(a *protocol.Assignment) {
			a.Env = map[string]string{"DATABASE_URL": "1"}
			a.Services = []protocol.Service{db}
		}, "set twice"},
		{"agent steering", func(a *protocol.Assignment) { a.Env = map[string]string{"ANTHROPIC_BASE_URL": "http://evil"} }, "reserved"},
		{"password name", func(a *protocol.Assignment) { a.Env = map[string]string{"FARM_PASSWORD": "x"} }, "reserved"},
		{"docker client", func(a *protocol.Assignment) { a.Env = map[string]string{"DOCKER_HOST": "tcp://x"} }, "reserved"},
		{"lowercase", func(a *protocol.Assignment) { a.Env = map[string]string{"lower": "x"} }, "capital letters"},
		{"farm env reserved", func(a *protocol.Assignment) {
			s := svcOf("db")
			s.FarmEnv = map[string]string{"LD_PRELOAD": "x"}
			a.Services = []protocol.Service{s}
		}, "reserved"},
	}
	for _, c := range cases {
		a := e.assign(1, "check")
		c.edit(&a)
		err := e.r.newStep(a).checkSecretNames()
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v (want %q)", c.name, err, c.want)
		}
	}
}

func TestServiceSpecKeepsTheContainerSmallAndClosed(t *testing.T) {
	e := newEnv(t)
	a := e.assign(1, "check")
	sv := svcOf("db")
	sv.Env = map[string]string{"POSTGRES_PASSWORD": "${FARM_PASSWORD}"}
	sv.Tmpfs = []string{"/var/lib/postgresql/data"}
	sv.Entrypoint = []string{"docker-entrypoint.sh", "-x"}
	sv.Command = []string{"postgres", "-c", "fsync=off"}
	sv.User = "70"
	s := e.r.newStep(a)
	s.farmPassword = "pw0123456789"
	spec := s.serviceSpec(sv, "net-1")
	argv := strings.Join(spec.Argv(true), " ")
	for _, want := range []string{"--network net-1", "--network-alias db", "--label farm.service=db", "--label farm.step=1", "--user 70", "--cpus 1",
		"--memory 512m --memory-swap 512m", "--pids-limit 512", "--cap-drop ALL", "--cap-add CHOWN", "--cap-add DAC_OVERRIDE", "--cap-add FOWNER",
		"--cap-add SETGID", "--cap-add SETUID", "--cap-add SETPCAP", "--cap-add NET_BIND_SERVICE", "--security-opt no-new-privileges",
		"--tmpfs /var/lib/postgresql/data:size=512m", "--entrypoint docker-entrypoint.sh postgres:17 -x postgres -c fsync=off"} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv lacks %q:\n%s", want, argv)
		}
	}
	for _, never := range []string{" -v ", "--publish", " -p ", "--restart", "--privileged", "--add-host", "pw0123456789", "--cap-add KILL", "--cap-add ALL"} {
		if strings.Contains(argv, never) {
			t.Errorf("argv has %q:\n%s", never, argv)
		}
	}
	if spec.Env["POSTGRES_PASSWORD"] != "pw0123456789" {
		t.Errorf("env %v", spec.Env)
	}
	if got := strings.Join(ServiceCaps(), ","); got != "CHOWN,DAC_OVERRIDE,FOWNER,SETGID,SETUID,SETPCAP,NET_BIND_SERVICE" {
		t.Errorf("caps %s", got)
	}
}

func TestPrepareServicesRefusesWhatValidateRefuses(t *testing.T) {
	e := newEnv(t)
	a := e.assign(1, "check")
	bad := svcOf("db")
	bad.Image = "-v /:/host"
	a.Services = []protocol.Service{bad}
	s := e.r.newStep(a)
	var err error
	s.log, err = newSink(filepath.Join(t.TempDir(), "x.log"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.log.Close()
	f := s.prepareServices(context.Background())
	if f == nil || *f.res.ReasonCode != protocol.ReasonSetupFailed || !strings.Contains(*f.res.Message, "refuses") {
		t.Fatalf("%+v", f)
	}
	if s.farmPassword != "" {
		t.Error("no password before the services are valid")
	}
}

func TestPasswordsAreLongRandomHex(t *testing.T) {
	a, _ := newPassword()
	b, _ := newPassword()
	if len(a) != 48 || a == b || !hexPassword.MatchString(a) {
		t.Errorf("%q %q", a, b)
	}
}

func TestStopResult(t *testing.T) {
	e := newEnv(t)
	s := plainStep(t, e.assign(1, "check"))
	if s.stopResult(context.Background()) != nil {
		t.Error("nothing to do")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if f := s.stopResult(ctx); f == nil || !f.interrupted {
		t.Errorf("shutdown: %+v", f)
	}
	s.Stop(StopCanceled)
	if f := s.stopResult(context.Background()); f == nil || !f.silent {
		t.Errorf("canceled: %+v", f)
	}
	s2 := plainStep(t, e.assign(2, "check"))
	s2.Stop(StopLocal)
	if f := s2.stopResult(context.Background()); f == nil || *f.res.ReasonCode != protocol.ReasonStoppedOnWorker {
		t.Errorf("local: %+v", f)
	}
}

func TestServicePasswordIsMaskedAndNotAPatchProblem(t *testing.T) {
	e := newEnv(t)
	s := plainStep(t, e.assign(1, "check"))
	s.farmPassword = "0123456789abcdef0123456789abcdef"
	s.updateMasker()
	if got := s.log.Mask("pw is 0123456789abcdef0123456789abcdef!"); strings.Contains(got, "0123456789abcdef") {
		t.Errorf("not masked: %s", got)
	}
	if why := s.patchSecretProblem([]byte("+PASSWORD=0123456789abcdef0123456789abcdef\n")); why != "" {
		t.Errorf("the password is worthless after the step and must not fail a patch: %s", why)
	}
}

func secretService() protocol.Service {
	db := svcOf("db")
	db.Env = map[string]string{"POSTGRES_PASSWORD": "${DB_PASSWORD}", "PLAIN": "x"}
	db.FarmEnv = map[string]string{"DATABASE_URL": "postgres://u:${DB_PASSWORD}@db/${DB_NAME}"}
	return db
}

func TestServiceSecretsAreExpandedButAreNotStepVariables(t *testing.T) {
	e := newEnv(t)
	a := e.assign(1, "check")
	a.Services = []protocol.Service{secretService()}
	a.Secrets = []string{"DB_NAME"} // the step receives this one as a variable too
	a.ServiceSecrets = []string{"DB_PASSWORD"}
	s := e.r.newStep(a)
	s.farmPassword = "pw0123456789"
	s.secretVals["DB_NAME"] = "appdb"
	s.serviceVals["DB_PASSWORD"] = "svc-secret-777"
	spec, err := s.buildSpec("net")
	if err != nil {
		t.Fatal(err)
	}
	if spec.Env["DATABASE_URL"] != "postgres://u:svc-secret-777@db/appdb" || spec.Env["DB_NAME"] != "appdb" {
		t.Errorf("env %v", spec.Env)
	}
	if _, ok := spec.Env["DB_PASSWORD"]; ok {
		t.Error("a service-only secret became a variable of the step")
	}
	if got := s.serviceSpec(a.Services[0], "net"); got.Env["POSTGRES_PASSWORD"] != "svc-secret-777" || got.Env["FARM_SECRET_DB_PASSWORD"] != "svc-secret-777" || got.Env["PLAIN"] != "x" {
		t.Errorf("service env %v", got.Env)
	}
	if argv := strings.Join(s.serviceSpec(a.Services[0], "net").Argv(true), " "); strings.Contains(argv, "svc-secret-777") {
		t.Errorf("a secret is on the command line: %s", argv)
	}
}

func TestServiceSecretsAreMaskedAndKeptOutOfPatches(t *testing.T) {
	e := newEnv(t)
	a := e.assign(1, "check")
	a.Services = []protocol.Service{secretService()}
	a.ServiceSecrets = []string{"DB_PASSWORD", "DB_NAME"}
	s := unitStep(t, e, "agent", nil)
	s.a = a
	s.serviceVals["DB_PASSWORD"] = "svc-secret-777"
	s.updateMasker()
	if got := s.log.Mask("connect svc-secret-777 now"); strings.Contains(got, "svc-secret-777") {
		t.Errorf("not masked: %q", got)
	}
	if why := s.patchSecretProblem([]byte(fmt.Sprintf(secretPatch, "svc-secret-777"))); !strings.Contains(why, "DB_PASSWORD") || strings.Contains(why, "svc-secret-777") {
		t.Errorf("patch: %q", why)
	}
}

func TestAServiceReferenceTheFarmDidNotHandOverIsRefused(t *testing.T) {
	e := newEnv(t)
	a := e.assign(1, "check")
	a.Services = []protocol.Service{secretService()}
	a.ServiceSecrets = []string{"DB_PASSWORD"} // DB_NAME is missing
	err := e.r.newStep(a).checkSecretNames()
	if err == nil || !strings.Contains(err.Error(), "DB_NAME") {
		t.Fatalf("%v", err)
	}
	a.ServiceSecrets = []string{"DB_PASSWORD", "DB_NAME"}
	if err := e.r.newStep(a).checkSecretNames(); err != nil {
		t.Fatal(err)
	}
	a.ServiceSecrets = []string{"DB_PASSWORD", "DB_NAME", "DOCKER_HOST"}
	if err := e.r.newStep(a).checkSecretNames(); err == nil {
		t.Fatal("a reserved name was accepted")
	}
}

func TestPrepareServicesFailsBeforeStartingWhenAValueIsMissing(t *testing.T) {
	e := newEnv(t)
	a := e.assign(1, "check")
	a.Services = []protocol.Service{secretService()}
	a.ServiceSecrets = []string{"DB_PASSWORD", "DB_NAME"}
	s := e.r.newStep(a)
	var err error
	if s.log, err = newSink(filepath.Join(t.TempDir(), "x.log"), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.log.Close)
	f := s.prepareServices(context.Background())
	if f == nil || f.res.Message == nil || !strings.Contains(*f.res.Message, "DB_NAME") {
		t.Fatalf("%+v", f)
	}
}

// A service image is recorded as pulled by this worker only when the worker pulled it:
// never one that was on the machine already. The image is held for the step either way.
func TestPrepareServicesRecordsOnlyImagesThePulledItself(t *testing.T) {
	for _, tc := range []struct {
		name   string
		script string
		want   []string
	}{
		{"pulled", "case \"$1\" in image) echo 'Error: No such image' >&2; exit 1;; esac\nexit 0\n", []string{"postgres:17"}},
		{"already there", "exit 0\n", nil},
		{"pull fails", "case \"$1\" in image) echo 'Error: No such image' >&2; exit 1;; pull) echo nope >&2; exit 1;; esac\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			bin := filepath.Join(t.TempDir(), "docker")
			if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+tc.script), 0o755); err != nil {
				t.Fatal(err)
			}
			e.r.Docker = &container.Docker{Bin: bin}
			a := e.assign(1, "check")
			a.Services = []protocol.Service{svcOf("db")}
			s := e.r.newStep(a)
			var err error
			if s.log, err = newSink(filepath.Join(t.TempDir(), "x.log"), false); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(s.log.Close)
			s.prepareServices(context.Background())
			got, _ := e.st.PulledImages()
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("recorded %v, want %v", got, tc.want)
			}
			if !container.ImageHeld("postgres:17") {
				t.Error("the image is held while the step starts")
			}
		})
	}
}

// Codex and OpenCode do not say the model in their events: the step's own model names it,
// then the profile's; a model the harness named is kept, and a local profile costs nothing.
func TestUsageModelsAreNamedByTheStepAndCostNothingOnALocalModel(t *testing.T) {
	e := newEnv(t)
	a := e.assign(1, "check")
	a.Model = "gpt-5.2-codex"
	s := e.r.newStep(a)
	var err error
	if s.log, err = newSink(filepath.Join(t.TempDir(), "x.log"), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.log.Close)
	in := &protocol.Usage{InputTokens: 9, Models: []protocol.ModelUsage{{InputTokens: 4}, {Model: "helper", InputTokens: 5}}}
	got := s.nameUsageModels(in, "")
	if got.Models[0].Model != "gpt-5.2-codex" || got.Models[1].Model != "helper" || in.Models[0].Model != "" {
		t.Fatalf("%+v (the harness's own value is not changed: %+v)", got.Models, in.Models)
	}
	s.a.Model = ""
	s.profile.Model = "qwen3-30b"
	if got := s.nameUsageModels(in, ""); got.Models[0].Model != "qwen3-30b" {
		t.Fatalf("%+v", got.Models)
	}
	if got := s.nameUsageModels(in, "reported"); got.Models[0].Model != "reported" {
		t.Fatalf("the model the agent reported comes first: %+v", got.Models)
	}
	if s.nameUsageModels(nil, "x") != nil {
		t.Error("no usage stays none")
	}
}

func TestLocalOutcomeZeroesTheCostOfEveryModel(t *testing.T) {
	e := newEnv(t)
	s := e.r.newStep(e.assign(1, "check"))
	out := harness.Outcome{Kind: harness.OK, Usage: &protocol.Usage{CostUSD: 2, Models: []protocol.ModelUsage{{Model: "m", CostUSD: 2}}}}
	got := s.localOutcome(out)
	if got.Usage.CostUSD != 0 || got.Usage.Models[0].CostUSD != 0 || out.Usage.Models[0].CostUSD != 2 {
		t.Fatalf("%+v (the input must not be changed: %+v)", got.Usage, out.Usage)
	}
}
