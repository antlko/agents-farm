package compose

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"agent-farm/internal/protocol"
)

func parseOK(t *testing.T, text string) []protocol.Service {
	t.Helper()
	svcs, probs := Parse(text)
	if len(probs) > 0 {
		t.Fatalf("problems: %v", probs)
	}
	return svcs
}

func problems(t *testing.T, text string) []Problem {
	t.Helper()
	svcs, probs := Parse(text)
	if len(probs) == 0 {
		t.Fatalf("expected problems, got %+v", svcs)
	}
	if svcs != nil {
		t.Fatalf("services with problems: %+v", svcs)
	}
	return probs
}

func TestPresetsParseAndValidate(t *testing.T) {
	ps := Presets()
	if len(ps) != 3 || ps[0].ID != "postgres" || ps[1].ID != "mysql" || ps[2].ID != "redis" {
		t.Fatalf("presets: %+v", ps)
	}
	for _, p := range ps {
		svcs := parseOK(t, p.Compose)
		if len(svcs) != 1 || svcs[0].Name != p.Name || p.Title == "" {
			t.Errorf("%s: %+v", p.ID, svcs)
		}
		if err := Validate(svcs); err != nil {
			t.Errorf("%s: %v", p.ID, err)
		}
		s := svcs[0]
		if s.Env == nil || s.FarmEnv == nil || s.Command == nil || s.Entrypoint == nil || s.Tmpfs == nil || s.DependsOn == nil {
			t.Errorf("%s: a nil slice or map: %+v", p.ID, s)
		}
		if len(s.Tmpfs) != 1 || s.Health == nil || len(s.FarmEnv) != 1 {
			t.Errorf("%s: %+v", p.ID, s)
		}
	}
	pg := parseOK(t, ps[0].Compose)[0]
	if pg.Image != "postgres:17" || pg.MemoryMB != 512 || pg.Env["POSTGRES_PASSWORD"] != "${FARM_PASSWORD}" ||
		!reflect.DeepEqual(pg.Health.Test, []string{"CMD", "pg_isready", "-h", "127.0.0.1", "-U", "postgres"}) ||
		pg.FarmEnv["DATABASE_URL"] != "postgres://postgres:${FARM_PASSWORD}@postgres:5432/app?sslmode=disable" || pg.Tmpfs[0] != "/var/lib/postgresql/data" {
		t.Errorf("postgres: %+v", pg)
	}
	my := parseOK(t, ps[1].Compose)[0]
	if my.MemoryMB != 1024 || !reflect.DeepEqual(my.Command, []string{"--skip-log-bin", "--innodb-use-native-aio=0", "--innodb-redo-log-capacity=32M", "--performance-schema=OFF"}) ||
		my.Health.Test[4] != "127.0.0.1" || my.FarmEnv["MYSQL_URL"] != "mysql://app:${FARM_PASSWORD}@mysql:3306/app" {
		t.Errorf("mysql: %+v", my)
	}
	rd := parseOK(t, ps[2].Compose)[0]
	if !reflect.DeepEqual(rd.Command, []string{"--save", "", "--appendonly", "no"}) || rd.FarmEnv["REDIS_URL"] != "redis://redis:6379/0" || len(rd.Env) != 0 {
		t.Errorf("redis: %+v", rd)
	}
}

// Every refused key is an error that names its line.
func TestRefusedKeysHaveLines(t *testing.T) {
	cases := []struct{ key, line, want string }{
		{"volumes", "volumes: ['/:/host']", "volumes are not available here"},
		{"ports", "ports: ['5432:5432']", "not needed: the step reaches this service as db"},
		{"privileged", "privileged: true", "privileged is not available"},
		{"cap_add", "cap_add: [ALL]", "cap_add is not available"},
		{"network_mode", "network_mode: host", "network_mode is not available"},
		{"networks", "networks: [x]", "networks is not available"},
		{"build", "build: .", "build is not available"},
		{"env_file", "env_file: .env", "env_file is not available"},
		{"restart", "restart: always", "restart is not available"},
		{"container_name", "container_name: x", "container_name is not available"},
		{"devices", "devices: ['/dev/sda']", "devices is not available"},
		{"security_opt", "security_opt: [seccomp=unconfined]", "security_opt is not available"},
		{"extra_hosts", "extra_hosts: ['a:1.1.1.1']", "extra_hosts is not available"},
		{"pid", "pid: host", "pid is not available"},
		{"expose", "expose: ['80']", "expose is not needed"},
		{"cpus", "cpus: 4", "cpus is not available"},
		{"anything", "anything: 1", "anything is not available here. These are:"},
	}
	for _, c := range cases {
		text := "services:\n  db:\n    image: postgres:17\n    " + c.line + "\n"
		ps := problems(t, text)
		if ps[0].Line != 4 || !strings.Contains(ps[0].Message, c.want) {
			t.Errorf("%s: %+v", c.key, ps)
		}
		if got := ps[0].String(); !strings.HasPrefix(got, "Line 4: ") {
			t.Errorf("%s: %q", c.key, got)
		}
	}
	// the exact text of the plan
	ps := problems(t, "services:\n  db:\n    image: x\n    volumes: ['/a:/b']\n")
	if !strings.HasPrefix(ps[0].String(), "Line 4: volumes are not available here. ") {
		t.Errorf("volumes text: %q", ps[0].String())
	}
	// top level
	ps = problems(t, "services:\n  db:\n    image: x\nvolumes:\n  data: {}\n")
	if ps[0].Line != 4 || !strings.Contains(ps[0].Message, "volumes") {
		t.Errorf("top level volumes: %+v", ps)
	}
	ps = problems(t, "networks: {}\nservices:\n  db:\n    image: x\n")
	if ps[0].Line != 1 {
		t.Errorf("top level networks: %+v", ps)
	}
	// healthcheck keys
	ps = problems(t, "services:\n  db:\n    image: x\n    healthcheck:\n      test: [CMD, a]\n      start_interval: 1s\n")
	if ps[0].Line != 6 {
		t.Errorf("healthcheck key: %+v", ps)
	}
}

func TestVersionAndNameAreIgnored(t *testing.T) {
	s := parseOK(t, "version: '3.8'\nname: shop\nservices:\n  db:\n    image: postgres:17\n")
	if len(s) != 1 || s[0].MemoryMB != 512 {
		t.Fatalf("%+v", s)
	}
}

func TestYAMLRefusals(t *testing.T) {
	base := "services:\n  db:\n    image: x\n"
	cases := map[string]string{
		"anchor":         "x-a: &a 1\n" + base,
		"alias":          base + "    environment:\n      A: *a\n",
		"merge":          "services:\n  db: &d\n    image: x\n  other:\n    <<: *d\n",
		"two documents":  base + "---\n" + base,
		"duplicate key":  base + "    image: y\n",
		"duplicate env":  base + "    environment:\n      A: 1\n      A: 2\n",
		"duplicate svc":  base + "  db:\n    image: y\n",
		"tag":            "services:\n  db:\n    image: !!str x\n",
		"not yaml":       "services: [\n",
		"empty":          "",
		"blank":          "  \n\n",
		"no services":    "version: 3\n",
		"list root":      "- a\n",
		"services list":  "services:\n  - db\n",
		"empty services": "services: {}\n",
		"no image":       "services:\n  db:\n    command: x\n",
		"service scalar": "services:\n  db: x\n",
		"bad name":       "services:\n  DB:\n    image: x\n",
		"too long":       "services:\n  db:\n    image: x\n" + strings.Repeat("#", MaxTextBytes),
		"nul":            base + "\x00",
		"complex key":    "services:\n  db:\n    image: x\n    ? [a]\n    : b\n",
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) { problems(t, text) })
	}
	ps := problems(t, "services:\n  db:\n    image: x\n    image: y\n")
	if ps[0].Line != 4 || !strings.Contains(ps[0].Message, "image is written twice") {
		t.Errorf("duplicate: %+v", ps)
	}
	ps = problems(t, "a: &x 1\nservices:\n  db:\n    image: x\n")
	if ps[0].Line != 1 {
		t.Errorf("anchor line: %+v", ps)
	}
}

func TestDollarRules(t *testing.T) {
	ok := parseOK(t, "services:\n  db:\n    image: x\n    environment:\n      A: pa$$word\n      B: ${FARM_PASSWORD}\n      C: a-${FARM_PASSWORD}-$$$$-b\n    x-farm-env:\n      URL: x://${FARM_PASSWORD}@db\n")
	if ok[0].Env["A"] != "pa$$word" || ok[0].Env["B"] != "${FARM_PASSWORD}" {
		t.Errorf("values travel raw: %+v", ok[0].Env)
	}
	for name, body := range map[string]string{
		"single dollar":   "    environment:\n      A: pa$word\n",
		"other variable":  "    environment:\n      A: ${HOME}\n",
		"password prefix": "    environment:\n      A: ${FARM_PASSWORDS}\n",
		"trailing":        "    environment:\n      A: abc$\n",
		"farm env":        "    x-farm-env:\n      A_B: ${HOME}\n",
		"command":         "    command: echo ${FARM_PASSWORD}\n",
		"command list":    "    command: [echo, $$]\n",
		"entrypoint":      "    entrypoint: $x\n",
		"health":          "    healthcheck:\n      test: [CMD-SHELL, echo $$X]\n",
		"health string":   "    healthcheck:\n      test: echo ${FARM_PASSWORD}\n",
		"user":            "    user: $x\n",
		"workdir":         "    working_dir: /a/$x\n",
		"tmpfs":           "    tmpfs: /a/$$\n",
	} {
		t.Run(name, func(t *testing.T) { problems(t, "services:\n  db:\n    image: x\n"+body) })
	}
	problems(t, "services:\n  db:\n    image: x$$\n")
	problems(t, "services:\n  db:\n    image: ${FARM_PASSWORD}\n")
}

func TestExpand(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                            "plain",
		"a$$b":                             "a$b",
		"${FARM_PASSWORD}":                 "PW",
		"u:${FARM_PASSWORD}@h":             "u:PW@h",
		"$$${FARM_PASSWORD}":               "$PW",
		"$${FARM_PASSWORD}":                "${FARM_PASSWORD}",
		"$$$$":                             "$$",
		"x$y":                              "x$y",
		"${FARM_PASSWORD}${FARM_PASSWORD}": "PWPW",
	} {
		if got := Expand(in, "PW"); got != want {
			t.Errorf("Expand(%q) = %q, want %q", in, got, want)
		}
	}
	// the password is not expanded again
	if got := Expand("${FARM_PASSWORD}", "$${FARM_PASSWORD}"); got != "$${FARM_PASSWORD}" {
		t.Errorf("re-expanded: %q", got)
	}
}

func TestCommandSplitting(t *testing.T) {
	for in, want := range map[string][]string{
		"":                       {},
		"  ":                     {},
		"a b  c":                 {"a", "b", "c"},
		`--save "" --appendonly`: {"--save", "", "--appendonly"},
		`sh -c 'echo "a b"'`:     {"sh", "-c", `echo "a b"`},
		`"a b" c\ d`:             {"a b", "c d"},
		`a"b c"d`:                {"ab cd"},
		`"x\"y" 'z\'`:            {`x"y`, `z\`},
	} {
		got, err := splitCommand(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("split(%q) = %q %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{`"abc`, `'abc`, `abc\`} {
		if _, err := splitCommand(in); err == nil {
			t.Errorf("split(%q) should fail", in)
		}
	}
}

func TestForms(t *testing.T) {
	s := parseOK(t, `services:
  web:
    image: ghcr.io/acme/web:1.2@sha256:abc
    entrypoint: [/bin/app, "--x"]
    command: serve --port 80
    environment:
      - A=1
      - B=a=b
      - C=
    user: "1000:1000"
    working_dir: /srv
    tmpfs: /run
    mem_limit: 256m
    depends_on:
      db:
        condition: service_healthy
      cache:
    healthcheck:
      test: curl -f http://localhost/
      interval: 1m
      start_period: 5s
      retries: 3
  db:
    image: postgres:17
    mem_limit: 2gb
    healthcheck:
      disable: true
  cache:
    image: redis:8
    mem_limit: 134217728
    healthcheck:
      test: [NONE]
    depends_on: [db]
`)
	w := s[0]
	if !reflect.DeepEqual(w.Env, map[string]string{"A": "1", "B": "a=b", "C": ""}) || !reflect.DeepEqual(w.Entrypoint, []string{"/bin/app", "--x"}) ||
		!reflect.DeepEqual(w.Command, []string{"serve", "--port", "80"}) || w.User != "1000:1000" || w.Workdir != "/srv" || !reflect.DeepEqual(w.Tmpfs, []string{"/run"}) ||
		w.MemoryMB != 256 || !reflect.DeepEqual(w.DependsOn, []string{"db", "cache"}) {
		t.Errorf("web: %+v", w)
	}
	if h := w.Health; h == nil || !reflect.DeepEqual(h.Test, []string{"CMD-SHELL", "curl -f http://localhost/"}) || h.IntervalS != 60 || h.StartPeriodS != 5 || h.Retries != 3 || h.TimeoutS != 0 || h.Disable {
		t.Errorf("health: %+v", w.Health)
	}
	if h := s[1].Health; !h.Disable || len(h.Test) != 0 || s[1].MemoryMB != 2048 {
		t.Errorf("db: %+v", s[1])
	}
	if h := s[2].Health; !h.Disable || s[2].MemoryMB != 128 {
		t.Errorf("cache: %+v", s[2])
	}
	// order: db, cache, web
	var names []string
	for _, o := range Order(s) {
		names = append(names, o.Name)
	}
	if !reflect.DeepEqual(names, []string{"db", "cache", "web"}) {
		t.Errorf("order: %v", names)
	}
}

func TestFieldRules(t *testing.T) {
	head := "services:\n  db:\n    image: x\n"
	bad := map[string]string{
		"image dash":      "services:\n  db:\n    image: -x\n",
		"image space":     "services:\n  db:\n    image: \"a b\"\n",
		"image list":      "services:\n  db:\n    image: [a]\n",
		"image null":      "services:\n  db:\n    image:\n",
		"mem low":         head + "    mem_limit: 32m\n",
		"mem high":        head + "    mem_limit: 5g\n",
		"mem word":        head + "    mem_limit: lots\n",
		"mem bytes":       head + "    mem_limit: 100000000\n",
		"tmpfs root":      head + "    tmpfs: /\n",
		"tmpfs proc":      head + "    tmpfs: /proc\n",
		"tmpfs sys":       head + "    tmpfs: [/sys]\n",
		"tmpfs dev":       head + "    tmpfs: /dev\n",
		"tmpfs dev sub":   head + "    tmpfs: /dev/shm\n",
		"tmpfs relative":  head + "    tmpfs: data\n",
		"tmpfs dotdot":    head + "    tmpfs: /a/../b\n",
		"tmpfs comma":     head + "    tmpfs: /a,exec\n",
		"tmpfs space":     head + "    tmpfs: \"/a b\"\n",
		"tmpfs size":      head + "    tmpfs: /a:size=1g\n",
		"tmpfs trailing":  head + "    tmpfs: /a/\n",
		"workdir":         head + "    working_dir: rel\n",
		"user":            head + "    user: \"a b\"\n",
		"env name":        head + "    environment:\n      \"A B\": 1\n",
		"env null":        head + "    environment:\n      A:\n",
		"env list bare":   head + "    environment:\n      - A\n",
		"env list dup":    head + "    environment:\n      - A=1\n      - A=2\n",
		"env newline":     head + "    environment:\n      A: \"x\\ny\"\n",
		"farm env lower":  head + "    x-farm-env:\n      a: 1\n",
		"farm env PATH":   head + "    x-farm-env:\n      PATH: x\n",
		"farm env claude": head + "    x-farm-env:\n      ANTHROPIC_BASE_URL: http://x\n",
		"farm env openai": head + "    x-farm-env:\n      OPENAI_API_KEY: x\n",
		"farm env farm_":  head + "    x-farm-env:\n      FARM_PASSWORD: x\n",
		"farm env dup":    "services:\n  a:\n    image: x\n    x-farm-env:\n      URL: 1\n  b:\n    image: x\n    x-farm-env:\n      URL: 2\n",
		"depends missing": head + "    depends_on: [nope]\n",
		"depends self":    head + "    depends_on: [db]\n",
		"depends cycle":   "services:\n  a:\n    image: x\n    depends_on: [b]\n  b:\n    image: x\n    depends_on: [a]\n",
		"depends key":     "services:\n  a:\n    image: x\n    depends_on:\n      b:\n        restart: true\n  b:\n    image: x\n",
		"health test":     head + "    healthcheck:\n      test: [SOMETHING, a]\n",
		"health interval": head + "    healthcheck:\n      interval: soon\n",
		"health frac":     head + "    healthcheck:\n      interval: 1500ms\n",
		"health long":     head + "    healthcheck:\n      interval: 2h\n",
		"health retries":  head + "    healthcheck:\n      retries: 1000\n",
		"health disable":  head + "    healthcheck:\n      disable: maybe\n",
		"command bad":     head + "    command: \"a 'b\"\n",
		"command map":     head + "    command: {a: b}\n",
		"nine": "services:\n" + strings.Repeat("  s1:\n    image: x\n", 1) + func() string {
			var b strings.Builder
			for i := 2; i <= 9; i++ {
				fmt.Fprintf(&b, "  s%d:\n    image: x\n", i)
			}
			return b.String()
		}(),
		"service name digit": "services:\n  1a:\n    image: x\n",
		"service name long":  "services:\n  " + strings.Repeat("a", 33) + ":\n    image: x\n",
	}
	for name, text := range bad {
		t.Run(name, func(t *testing.T) { problems(t, text) })
	}
	// eight are fine
	var b strings.Builder
	b.WriteString("services:\n")
	for i := 1; i <= 8; i++ {
		fmt.Fprintf(&b, "  s%d:\n    image: x\n", i)
	}
	if got := parseOK(t, b.String()); len(got) != 8 {
		t.Errorf("eight: %d", len(got))
	}
}

func TestValidateRefusesWhatTheServerNeverSends(t *testing.T) {
	good := func() protocol.Service {
		return protocol.Service{Name: "db", Image: "postgres:17", Env: map[string]string{}, Command: []string{}, Entrypoint: []string{}, Tmpfs: []string{},
			DependsOn: []string{}, FarmEnv: map[string]string{}, MemoryMB: 512}
	}
	if err := Validate([]protocol.Service{good()}); err != nil {
		t.Fatal(err)
	}
	if err := Validate(nil); err != nil {
		t.Fatal(err)
	}
	mut := map[string]func(s *protocol.Service){
		"empty image":    func(s *protocol.Service) { s.Image = "" },
		"dash image":     func(s *protocol.Service) { s.Image = "--privileged" },
		"space image":    func(s *protocol.Service) { s.Image = "a b" },
		"env name":       func(s *protocol.Service) { s.Env["a b"] = "x" },
		"env dollar":     func(s *protocol.Service) { s.Env["A"] = "$x" },
		"farm reserved":  func(s *protocol.Service) { s.FarmEnv["DOCKER_HOST"] = "x" },
		"farm claude":    func(s *protocol.Service) { s.FarmEnv["CLAUDE_CODE_OAUTH_TOKEN"] = "x" },
		"command dollar": func(s *protocol.Service) { s.Command = []string{"$x"} },
		"user":           func(s *protocol.Service) { s.User = "root; rm" },
		"workdir":        func(s *protocol.Service) { s.Workdir = "../x" },
		"tmpfs":          func(s *protocol.Service) { s.Tmpfs = []string{"/proc"} },
		"memory 0":       func(s *protocol.Service) { s.MemoryMB = 0 },
		"memory big":     func(s *protocol.Service) { s.MemoryMB = 4097 },
		"depends":        func(s *protocol.Service) { s.DependsOn = []string{"ghost"} },
		"health test":    func(s *protocol.Service) { s.Health = &protocol.ServiceHealth{Test: []string{"EXEC", "x"}} },
		"health short":   func(s *protocol.Service) { s.Health = &protocol.ServiceHealth{Test: []string{"CMD"}} },
		"health time": func(s *protocol.Service) {
			s.Health = &protocol.ServiceHealth{Test: []string{"CMD", "a"}, IntervalS: 601}
		},
		"health neg": func(s *protocol.Service) { s.Health = &protocol.ServiceHealth{Test: []string{"CMD", "a"}, Retries: -1} },
		"health disable": func(s *protocol.Service) {
			s.Health = &protocol.ServiceHealth{Test: []string{"CMD", "a"}, Disable: true}
		},
	}
	for name, f := range mut {
		s := good()
		f(&s)
		if Validate([]protocol.Service{s}) == nil {
			t.Errorf("%s accepted", name)
		}
	}
	a, b := good(), good()
	if Validate([]protocol.Service{a, b}) == nil {
		t.Error("the same name twice")
	}
	b.Name = "other"
	a.FarmEnv["X_Y"] = "1"
	b.FarmEnv["X_Y"] = "2"
	if Validate([]protocol.Service{a, b}) == nil {
		t.Error("the same step variable from two services")
	}
	b.FarmEnv = map[string]string{}
	a.DependsOn, b.DependsOn = []string{"other"}, []string{"db"}
	if Validate([]protocol.Service{a, b}) == nil {
		t.Error("a circle")
	}
	var nine []protocol.Service
	for i := 0; i < 9; i++ {
		s := good()
		s.Name = fmt.Sprintf("s%d", i)
		nine = append(nine, s)
	}
	if Validate(nine) == nil {
		t.Error("nine services")
	}
}

func TestOrder(t *testing.T) {
	mk := func(name string, deps ...string) protocol.Service {
		return protocol.Service{Name: name, DependsOn: deps}
	}
	names := func(l []protocol.Service) string {
		var n []string
		for _, s := range l {
			n = append(n, s.Name)
		}
		return strings.Join(n, ",")
	}
	in := []protocol.Service{mk("c", "b"), mk("b", "a"), mk("a"), mk("d")}
	if got := names(Order(in)); got != "a,d,b,c" {
		t.Errorf("order: %s", got)
	}
	if names(in) != "c,b,a,d" {
		t.Error("Order changed its input")
	}
	if got := names(Order([]protocol.Service{mk("x"), mk("y")})); got != "x,y" {
		t.Errorf("no deps keeps the order: %s", got)
	}
	// a circle does not hang and loses nothing
	if got := Order([]protocol.Service{mk("a", "b"), mk("b", "a"), mk("c")}); len(got) != 3 {
		t.Errorf("circle: %v", got)
	}
}

// Parse never panics and never returns what Validate refuses.
func FuzzParse(f *testing.F) {
	for _, p := range Presets() {
		f.Add(p.Compose)
	}
	for _, s := range []string{
		"", "services:", "services: {}", "services:\n  a:\n    image: x\n", "services:\n  a:\n    image: x\n    depends_on: [a]\n",
		"services:\n  a: &x\n    image: x\n  b: *x\n", "---\n---\n", "services:\n  a:\n    image: x\n    command: \"'\"\n",
		"services:\n  a:\n    image: x\n    environment: [A=$$, B=${FARM_PASSWORD}]\n", "{{{{", "services:\n  a:\n    image: x\n    mem_limit: 99999999999999999999\n",
		"services:\n  a:\n    image: x\n    healthcheck: {test: [CMD], interval: 1h}\n", "services:\n  a:\n    image: x\n    tmpfs: [/a, /a/..]\n",
		"services:\n  a:\n    image: x\n    depends_on: {b: {condition: x}}\n  b:\n    image: y\n    depends_on: [a]\n",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		svcs, probs := Parse(text)
		if len(probs) > 0 {
			if svcs != nil {
				t.Fatalf("services together with problems")
			}
			for _, p := range probs {
				if p.Message == "" || p.Line < 0 || !utf8.ValidString(p.Message) {
					t.Fatalf("bad problem %+v", p)
				}
			}
			return
		}
		if len(svcs) == 0 {
			t.Fatal("no services and no problems")
		}
		if err := Validate(svcs); err != nil {
			t.Fatalf("Parse returned what Validate refuses: %v\n%s", err, text)
		}
		if len(Order(svcs)) != len(svcs) {
			t.Fatal("Order lost a service")
		}
		for _, s := range svcs {
			if s.Env == nil || s.FarmEnv == nil || s.Command == nil || s.Entrypoint == nil || s.Tmpfs == nil || s.DependsOn == nil {
				t.Fatalf("nil in %+v", s)
			}
		}
	})
}

func TestEmptyEntrypointWordIsRefused(t *testing.T) {
	if _, problems := Parse("services:\n  db:\n    image: redis:8\n    entrypoint: ['', 'sh']\n"); len(problems) == 0 {
		t.Fatal("an entrypoint that starts with an empty word was accepted")
	}
}

func TestSecretReferences(t *testing.T) {
	ok := parseOK(t, "services:\n  db:\n    image: x\n    environment:\n      A: ${DB_PASSWORD}\n      B: u-${FARM_PASSWORD}-${API_KEY}\n      C: $${NOT_A_REF}\n    x-farm-env:\n      URL: x://${DB_PASSWORD}@db/${DB_NAME}\n")
	if got := SecretRefs(ok); strings.Join(got, ",") != "API_KEY,DB_NAME,DB_PASSWORD" {
		t.Errorf("SecretRefs = %v", got)
	}
	if got := Refs("$${A} ${FARM_PASSWORD} ${B}${B}"); len(got) != 1 || got[0] != "B" {
		t.Errorf("Refs = %v", got)
	}
	for name, body := range map[string]string{
		"lower case":     "    environment:\n      A: ${db_password}\n",
		"reserved":       "    environment:\n      A: ${PATH}\n",
		"reserved FARM_": "    environment:\n      A: ${FARM_TOKEN}\n",
		"unclosed":       "    environment:\n      A: ${DB_PASSWORD\n",
		"bare":           "    environment:\n      A: $DB_PASSWORD\n",
		"default form":   "    environment:\n      A: ${DB_PASSWORD:-x}\n",
		"command":        "    command: echo ${DB_PASSWORD}\n",
	} {
		t.Run(name, func(t *testing.T) { problems(t, "services:\n  db:\n    image: x\n"+body) })
	}
	// Validate agrees with Parse
	bad := []protocol.Service{{Name: "db", Image: "x", MemoryMB: 512, Env: map[string]string{"A": "${path}"}, FarmEnv: map[string]string{}}}
	if Validate(bad) == nil {
		t.Error("Validate accepted ${path}")
	}
}

func TestExpandWithSecrets(t *testing.T) {
	sec := map[string]string{"DB_PASSWORD": "s3$", "OTHER": "${DB_PASSWORD}"}
	for in, want := range map[string]string{
		"${DB_PASSWORD}":                    "s3$",
		"u:${DB_PASSWORD}@${FARM_PASSWORD}": "u:s3$@PW",
		"$${DB_PASSWORD}":                   "${DB_PASSWORD}",
		"${OTHER}":                          "${DB_PASSWORD}", // not expanded again
		"${MISSING}":                        "${MISSING}",
		"${path}":                           "${path}",
	} {
		if got := ExpandWith(in, "PW", sec); got != want {
			t.Errorf("ExpandWith(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Expand("${DB_PASSWORD}", "PW"); got != "${DB_PASSWORD}" {
		t.Errorf("Expand without secrets: %q", got)
	}
}
