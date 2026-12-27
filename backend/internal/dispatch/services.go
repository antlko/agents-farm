package dispatch

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/compose"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/prompt"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// Services is every service of every owner, the names projects switched on and the
// worker names, read once per claim or request (like Machines). One resolver serves
// the eligibility, the claim, the secrets call and the prompt, so they cannot disagree.
// A nil *Services is a farm without services.
type Services struct {
	byProject  map[int64][]*svc
	byWorker   map[int64][]*svc
	switched   map[int64][]string // project id -> worker service names switched on, sorted
	workerName map[int64]string
	secrets    map[int64]map[string]bool // project id -> names of its secrets
}

// svc is a stored service with what was decoded from it, once.
type svc struct {
	row    store.Service
	fields []store.ServiceFieldRec
	run    []protocol.Service // started: the parsed compose text
	parsed bool
	bad    string // started: why the text no longer parses
}

// ServiceSecret is a secret field of an existing service: the variable it is set as,
// and where its sealed value is.
type ServiceSecret struct {
	Env       string
	ServiceID int64
	Key       string
}

// StepServices is what a step gets: values for the assignment, the secrets to hand
// over, the containers to start and the lines for the prompt.
type StepServices struct {
	Env     map[string]string // non-secret values of existing services
	Secrets []ServiceSecret
	Run     []protocol.Service
	Lines   []prompt.ServiceLine
	// Refs are the project secrets the started services reference as ${NAME}, sorted.
	// ServiceSecrets are those among them that the step does not receive as a variable
	// anyway: only the service containers use them (Assignment.ServiceSecrets).
	Refs           []string
	ServiceSecrets []string
}

// LoadServices reads the services. It always returns a value; with no services it
// makes no further query.
func LoadServices(ctx context.Context, q store.Q) (*Services, error) {
	s := &Services{byProject: map[int64][]*svc{}, byWorker: map[int64][]*svc{}, switched: map[int64][]string{}, workerName: map[int64]string{}, secrets: map[int64]map[string]bool{}}
	rows, err := q.AllServices(ctx)
	if err != nil {
		return nil, err
	}
	on, err := q.AllProjectWorkerServices(ctx)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 && len(on) == 0 {
		return s, nil
	}
	names, err := q.AllSecretNames(ctx)
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		if s.secrets[n.ProjectID] == nil {
			s.secrets[n.ProjectID] = map[string]bool{}
		}
		s.secrets[n.ProjectID][n.Name] = true
	}
	for _, r := range rows {
		x := &svc{row: r, fields: r.Fields()}
		switch {
		case r.ProjectID != nil:
			s.byProject[*r.ProjectID] = append(s.byProject[*r.ProjectID], x)
		case r.WorkerID != nil:
			s.byWorker[*r.WorkerID] = append(s.byWorker[*r.WorkerID], x)
		}
	}
	for _, o := range on {
		s.switched[o.ProjectID] = append(s.switched[o.ProjectID], o.Name)
	}
	for _, names := range s.switched {
		sort.Strings(names)
	}
	ws, err := q.ListWorkers(ctx)
	if err != nil {
		return nil, err
	}
	for _, w := range ws {
		s.workerName[w.ID] = w.Name
	}
	return s, nil
}

// Wanted says whether a step gets services: an agent or check step of a normal task
// (not a plan, a reviewer, a pull request or a project function) in a project that has
// services of its own or switched a worker's on.
func (s *Services) Wanted(projectID int64, sp pipeline.Step, action string) bool {
	if s == nil || action != "" || (sp.Type != pipeline.TypeAgent && sp.Type != pipeline.TypeCheck) {
		return false
	}
	return len(s.byProject[projectID]) > 0 || len(s.switched[projectID]) > 0
}

// empty is a StepServices with nothing, with no nil map or slice.
func empty() StepServices {
	return StepServices{Env: map[string]string{}, Secrets: []ServiceSecret{}, Run: []protocol.Service{}, Lines: []prompt.ServiceLine{}, Refs: []string{}, ServiceSecrets: []string{}}
}

// For resolves the services of a step of project projectID on worker workerID.
// stepSecrets are the project secrets the step receives (their names may not be used
// twice). The second value is "" or the first problem, in words for a person: while
// there is one, the step waits (Eligibility: missing_service). The first value is
// filled as far as it can be, so the secrets call, which resolves again later, works
// with what is there.
func (s *Services) For(projectID, workerID int64, sp pipeline.Step, action string, stepSecrets []string) (StepServices, string) {
	if !s.Wanted(projectID, sp, action) {
		return empty(), ""
	}
	out, problems := s.resolve(projectID, workerID, stepSecrets)
	if len(problems) > 0 {
		return out, problems[0]
	}
	return out, ""
}

// Problems lists what would make a step of the project wait on the worker, each once.
func (s *Services) Problems(projectID, workerID int64, stepSecrets []string) []string {
	if s == nil || (len(s.byProject[projectID]) == 0 && len(s.switched[projectID]) == 0) {
		return nil
	}
	_, p := s.resolve(projectID, workerID, stepSecrets)
	return p
}

// OwnProblems lists what is wrong with the project's own services whatever the worker
// is: for now, the secrets they reference that the project does not have.
func (s *Services) OwnProblems(projectID int64) []string {
	if s == nil {
		return nil
	}
	var out []string
	for _, x := range s.byProject[projectID] {
		if x.row.Type != store.ServiceStarted {
			continue
		}
		run, bad := x.compose()
		if bad != "" {
			continue
		}
		for _, n := range compose.SecretRefs(run) {
			if !s.secrets[projectID][n] {
				p := fmt.Sprintf("A service needs the secret %s, which this project does not have. Add it to the project's secrets.", n)
				if !slices.Contains(out, p) {
					out = append(out, p)
				}
			}
		}
	}
	return out
}

// Preview is the lines of the prompt preview: the project's own services in full, a
// worker's as its name only (the preview has no worker).
func (s *Services) Preview(projectID int64, sp pipeline.Step, action string) []prompt.ServiceLine {
	if !s.Wanted(projectID, sp, action) {
		return nil
	}
	var lines []prompt.ServiceLine
	var seen = map[string]bool{}
	for _, x := range s.byProject[projectID] {
		_, l := x.use()
		lines = append(lines, l)
		seen[x.row.Name] = true
	}
	for _, n := range s.switched[projectID] {
		if !seen[n] {
			lines = append(lines, prompt.ServiceLine{Name: n, FromWorker: true})
		}
	}
	return lines
}

// workerNameOf is the name of a worker for the texts.
func (s *Services) workerNameOf(workerID int64) string {
	if n := s.workerName[workerID]; n != "" {
		return n
	}
	return "This worker"
}

func (s *Services) resolve(projectID, workerID int64, stepSecrets []string) (StepServices, []string) {
	out := empty()
	var problems []string
	add := func(format string, a ...any) {
		p := fmt.Sprintf(format, a...)
		if !slices.Contains(problems, p) {
			problems = append(problems, p)
		}
	}
	own := s.byProject[projectID]
	ownNames := map[string]bool{}
	for _, x := range own {
		ownNames[x.row.Name] = true
	}
	list := slices.Clone(own)
	for _, n := range s.switched[projectID] {
		if ownNames[n] {
			add("%s is a service of this project and of a worker. Rename one of them or switch the worker's off in the project.", n)
			continue
		}
		i := slices.IndexFunc(s.byWorker[workerID], func(x *svc) bool { return x.row.Name == n })
		if i < 0 {
			add("%s has no service %s. Add it on the worker's page or switch it off in the project.", s.workerNameOf(workerID), n)
			continue
		}
		list = append(list, s.byWorker[workerID][i])
	}
	// who set each variable, and who owns each container name
	envFrom := map[string]string{}
	for _, n := range stepSecrets {
		envFrom[n] = "a secret of the project"
	}
	hosts := map[string]string{}
	setEnv := func(name, from string) bool {
		if prev, ok := envFrom[name]; ok {
			add("The variable %s is set by %s and by %s. Rename one of them.", name, prev, from)
			return false
		}
		envFrom[name] = from
		return true
	}
	for _, x := range list {
		name := x.row.Name
		if x.row.Type == store.ServiceStarted {
			run, bad := x.compose()
			if bad != "" {
				add("The service %s cannot be started: %s", name, bad)
				continue
			}
			for _, r := range run {
				if prev, ok := hosts[r.Name]; ok {
					add("%s and %s both start a container called %s. Rename one of them.", prev, name, r.Name)
					continue
				}
				hosts[r.Name] = name
				for _, k := range sortedKeys(r.FarmEnv) {
					setEnv(k, name)
				}
				out.Run = append(out.Run, r)
			}
			_, l := x.use()
			out.Lines = append(out.Lines, l)
			continue
		}
		env, l := x.use()
		for _, f := range x.fields {
			if !setEnv(f.Env, name) {
				continue
			}
			if f.Secret {
				out.Secrets = append(out.Secrets, ServiceSecret{Env: f.Env, ServiceID: x.row.ID, Key: f.Key})
			} else {
				out.Env[f.Env] = env[f.Env]
			}
		}
		out.Lines = append(out.Lines, l)
	}
	if len(out.Run) > dto.MaxStartedContainers {
		add("A step can start at most %d containers, these services start %d.", dto.MaxStartedContainers, len(out.Run))
	}
	if err := compose.Validate(out.Run); err != nil {
		add("The started services do not fit together: %s", err.Error())
	}
	// project secrets the started services reference
	refs := compose.SecretRefs(out.Run)
	for _, n := range refs {
		out.Refs = append(out.Refs, n)
		if !s.secrets[projectID][n] {
			add("A service needs the secret %s, which this project does not have. Add it to the project's secrets.", n)
		}
		if slices.Contains(stepSecrets, n) {
			continue
		}
		if i := slices.IndexFunc(out.Secrets, func(x ServiceSecret) bool { return x.Env == n }); i >= 0 {
			add("The secret %s of the project and a field of a service use the same name. Rename one of them.", n)
			continue
		}
		out.ServiceSecrets = append(out.ServiceSecrets, n)
	}
	return out, problems
}

// compose parses the compose text of a started service, once.
func (x *svc) compose() ([]protocol.Service, string) {
	if !x.parsed {
		x.parsed = true
		run, probs := compose.Parse(x.row.Compose)
		if len(probs) > 0 {
			x.bad = probs[0].String()
		}
		x.run = run
	}
	return x.run, x.bad
}

// use is the variables a service gives (name to non-secret value) and its line for the
// prompt. A secret is named, never read here.
func (x *svc) use() (map[string]string, prompt.ServiceLine) {
	line := prompt.ServiceLine{Name: x.row.Name, Kind: x.row.Kind, Note: x.row.Note}
	env := map[string]string{}
	if x.row.Type == store.ServiceStarted {
		line.Started = true
		run, bad := x.compose()
		if bad == "" {
			for _, r := range run {
				line.Images = append(line.Images, r.Image)
				line.Hosts = append(line.Hosts, r.Name)
				for _, k := range sortedKeys(r.FarmEnv) {
					v := r.FarmEnv[k]
					secret := strings.Contains(v, "${"+protocol.EnvFarmPassword+"}") || len(compose.Refs(v)) > 0
					line.Vars = append(line.Vars, prompt.ServiceVar{Env: k, Value: compose.Expand(v, ""), Secret: secret})
				}
			}
		}
		return env, line
	}
	for _, f := range x.fields {
		if f.Secret {
			line.Vars = append(line.Vars, prompt.ServiceVar{Env: f.Env, Secret: true})
			continue
		}
		env[f.Env] = f.Value
		line.Vars = append(line.Vars, prompt.ServiceVar{Env: f.Env, Value: f.Value})
	}
	return env, line
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// SecretNames is the variable names of the secrets, for Assignment.Secrets.
func (s StepServices) SecretNames() []string {
	out := make([]string, len(s.Secrets))
	for i, x := range s.Secrets {
		out[i] = x.Env
	}
	return out
}

// UsesSecrets says whether the services this step would start on the worker reference a
// project secret: such a step needs a worker of revision 10.
func (s *Services) UsesSecrets(projectID, workerID int64, sp pipeline.Step, action string) bool {
	if !s.Wanted(projectID, sp, action) {
		return false
	}
	out, _ := s.resolve(projectID, workerID, nil)
	return len(out.Refs) > 0
}
