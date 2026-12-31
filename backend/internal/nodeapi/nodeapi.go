// Package nodeapi serves the worker protocol (spec 6.6): /api/node/* and
// /api/steps/*. These routes accept only a node key (or, for register, the
// one-time token); a browser session is never accepted here.
package nodeapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/config"
	"agent-farm/internal/crypt"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/events"
	"agent-farm/internal/files"
	"agent-farm/internal/flow"
	"agent-farm/internal/httpx"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// API is the node API.
type API struct {
	F     *flow.Flow
	D     *dispatch.Dispatcher
	St    *store.Store
	Files *files.Store
	Box   *crypt.Box
	Hub   *events.Hub
	Cfg   config.Config
	// Creds resolves the git credential for a repository: its own token first,
	// then its git account's. api.New wires it (internal/api/credentials.go).
	// ok=false means there is none. nil = the repository's own token only
	// (used by this package's tests, which build the API without api.New).
	Creds func(ctx context.Context, repo store.Repository) (user, token string, ok bool, err error)
}

type nodeHandler func(w http.ResponseWriter, r *http.Request, worker store.Worker)

type route struct {
	pattern string
	h       http.HandlerFunc
}

func (a *API) routes() []route {
	p := protocol.PathStepPrefix + "{id}"
	return []route{
		{"POST " + protocol.PathRegister, a.register},
		{"POST " + protocol.PathHello, a.node(a.hello)},
		{"POST " + protocol.PathHeartbeat, a.node(a.heartbeat)},
		{"POST " + protocol.PathClaim, a.node(a.claim)},
		{"POST " + p + protocol.SuffixStarted, a.node(a.started)},
		{"POST " + p + protocol.SuffixSecrets, a.node(a.secrets)},
		{"GET " + p + protocol.SuffixPatch, a.node(a.getPatch)},
		{"PUT " + p + protocol.SuffixPatch, a.node(a.putPatch)},
		{"PUT " + p + protocol.SuffixArtifacts + "/{name}", a.node(a.putArtifact)},
		{"POST " + p + protocol.SuffixLogs, a.node(a.logs)},
		{"POST " + p + protocol.SuffixResult, a.node(a.result)},
	}
}

// Mount registers the routes on mux.
func (a *API) Mount(mux *http.ServeMux) {
	for _, r := range a.routes() {
		mux.HandleFunc(r.pattern, r.h)
	}
}

// Patterns lists the route patterns this API serves (for the auth-split test).
func (a *API) Patterns() []string {
	var out []string
	for _, r := range a.routes() {
		out = append(out, r.pattern)
	}
	return out
}

// checkProtocol enforces X-Farm-Protocol; it writes the 426 and returns false
// on a mismatch.
func (a *API) checkProtocol(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get(protocol.HeaderProtocol) == strconv.Itoa(protocol.Version) {
		return true
	}
	httpx.Err(w, dto.ErrUpgradeRequired, fmt.Sprintf(
		"This farm speaks worker protocol %d. Update farm-node with: curl -fsSL %s/install.sh | sh",
		protocol.Version, a.Cfg.PublicURL), nil)
	return false
}

// node wraps a handler with the protocol check and node-key authentication.
func (a *API) node(h nodeHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.checkProtocol(w, r) {
			return
		}
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || !strings.HasPrefix(tok, protocol.KeyPrefix) {
			httpx.Err(w, dto.ErrUnauthorized, "A worker key is required. Reconnect the worker with: farm-node setup --server "+a.Cfg.PublicURL+" --token reg_...", nil)
			return
		}
		worker, err := a.St.Q().WorkerByKeyHash(r.Context(), crypt.Hash(tok))
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				httpx.Err(w, dto.ErrUnauthorized, "This worker key is not valid (the worker may have been removed). Reconnect it with: farm-node setup --server "+a.Cfg.PublicURL+" --token reg_...", nil)
				return
			}
			httpx.FromError(w, err)
			return
		}
		h(w, r, worker)
	}
}

func (a *API) register(w http.ResponseWriter, r *http.Request) {
	if !a.checkProtocol(w, r) {
		return
	}
	var req protocol.RegisterRequest
	if !httpx.Read(w, r, &req, 16<<10) {
		return
	}
	if !strings.HasPrefix(req.Token, protocol.TokenPrefix) {
		httpx.Err(w, dto.ErrUnauthorized, "That is not a registration token. Create one in the dashboard: Control room > Connect worker.", nil)
		return
	}
	var resp protocol.RegisterResponse
	var herr func()
	err := a.St.FlowTx(r.Context(), func(q store.Q) error {
		now := a.F.Now()
		tok, err := q.WorkerTokenByHash(r.Context(), crypt.Hash(req.Token))
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				herr = func() {
					httpx.Err(w, dto.ErrUnauthorized, "This registration token is not known. Create a new one in the dashboard: Control room > Connect worker.", nil)
				}
				return nil
			}
			return err
		}
		switch {
		case tok.UsedAt != nil:
			herr = func() {
				httpx.Err(w, protocol.ErrTokenUsed, "This registration token was already used. Create a new one in the dashboard: Control room > Connect worker.", nil)
			}
			return nil
		case !now.Before(tok.ExpiresAt):
			herr = func() {
				httpx.Err(w, protocol.ErrTokenExpired, "This registration token expired. Create a new one in the dashboard: Control room > Connect worker.", nil)
			}
			return nil
		}
		name := cleanName(req.Name, req.OS, req.Arch)
		if name, err = q.FreeWorkerName(r.Context(), name); err != nil {
			return err
		}
		key := crypt.Token(protocol.KeyPrefix)
		wk, err := q.CreateWorker(r.Context(), name, crypt.Hash(key), now)
		if err != nil {
			return err
		}
		if _, err := q.UseWorkerToken(r.Context(), tok.ID, wk.ID, now); err != nil {
			return err
		}
		// HelloAt stays zero until the first hello: it is what tells a worker
		// that has not said hello yet from one that runs an old farm-node.
		info := store.WorkerInfo{HelloRequest: protocol.HelloRequest{OS: req.OS, Arch: req.Arch, NodeVersion: req.NodeVersion}}
		if err := q.SaveHello(r.Context(), wk.ID, info.Marshal(), now); err != nil {
			return err
		}
		resp = protocol.RegisterResponse{WorkerID: wk.ID, Name: wk.Name, NodeKey: key}
		return nil
	})
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if herr != nil {
		herr()
		return
	}
	a.Hub.Publish(dto.EventWorker, dto.HintWorker{ID: resp.WorkerID})
	httpx.JSON(w, http.StatusCreated, resp)
}

func cleanName(name, os, arch string) string {
	name = strings.TrimSpace(name)
	var b strings.Builder
	for _, r := range name {
		if r >= 32 && r != 127 {
			b.WriteRune(r)
		}
	}
	name = strings.TrimSpace(b.String())
	if r := []rune(name); len(r) > 48 {
		name = string(r[:48])
	}
	if name == "" {
		name = "worker"
	}
	return name
}

func (a *API) hello(w http.ResponseWriter, r *http.Request, wk store.Worker) {
	var req protocol.HelloRequest
	if !httpx.Read(w, r, &req, 256<<10) {
		return
	}
	if req.Slots < 0 || req.Cores < 0 || req.RAMTotalMB < 0 {
		httpx.Err(w, dto.ErrInvalid, "slots, cores and ram_total_mb cannot be negative.", nil)
		return
	}
	now := a.F.Now()
	for i := range req.Profiles {
		req.Profiles[i].Limits = cleanLimits(req.Profiles[i].Limits)
	}
	info := store.WorkerInfo{HelloRequest: req, HelloAt: now, AvailableAt: map[string]time.Time{}}
	for _, p := range req.Profiles {
		if p.AvailableInS != nil && p.Status == protocol.ProfileLimitReached {
			info.AvailableAt[p.Name] = now.Add(time.Duration(*p.AvailableInS) * time.Second)
		}
	}
	q := a.St.Q()
	if err := q.SaveHello(r.Context(), wk.ID, info.Marshal(), now); err != nil {
		httpx.FromError(w, err)
		return
	}
	// A worker at protocol.MinRevision or newer: its own number is only the
	// starting value, stored once; then only the dashboard changes it.
	if req.Revision >= protocol.MinRevision {
		if _, err := q.InitWorkerSlots(r.Context(), wk.ID, min(max(req.Slots, 1), dto.MaxWorkerSlots)); err != nil {
			httpx.FromError(w, err)
			return
		}
	}
	cur, err := q.WorkerByID(r.Context(), wk.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(dto.EventWorker, dto.HintWorker{ID: wk.ID})
	httpx.JSON(w, http.StatusOK, protocol.HelloResponse{
		WorkerID: wk.ID, Name: wk.Name, SlotCPUs: a.Cfg.SlotCPUs, SlotMemoryMB: a.Cfg.SlotMemoryMB,
		HeartbeatS: protocol.HeartbeatEveryS, ClaimIntervalS: 3, LeaseS: int(a.Cfg.Lease.Seconds()),
		Slots: cur.EffectiveSlots(),
	})
}

func (a *API) heartbeat(w http.ResponseWriter, r *http.Request, wk store.Worker) {
	var req protocol.HeartbeatRequest
	if !httpx.Read(w, r, &req, 256<<10) {
		return
	}
	resp, err := a.F.Heartbeat(r.Context(), wk.ID, req)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, resp)
}

func (a *API) claim(w http.ResponseWriter, r *http.Request, wk store.Worker) {
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 4<<10))
	resp, err := a.D.Claim(r.Context(), wk.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, resp)
}

// stepArgs parses {id} and ?attempt=N.
func stepArgs(w http.ResponseWriter, r *http.Request) (int64, int, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		httpx.Err(w, dto.ErrNotFound, "No such step.", nil)
		return 0, 0, false
	}
	at, err := strconv.Atoi(r.URL.Query().Get("attempt"))
	if err != nil || at < 1 {
		httpx.Err(w, dto.ErrInvalid, "Add ?attempt=N (the attempt number from the assignment).", nil)
		return 0, 0, false
	}
	return id, at, true
}

func (a *API) started(w http.ResponseWriter, r *http.Request, wk store.Worker) {
	id, at, ok := stepArgs(w, r)
	if !ok {
		return
	}
	var req protocol.StartedRequest
	if !httpx.Read(w, r, &req, 4<<10) {
		return
	}
	if err := a.F.Started(r.Context(), wk.ID, id, at, req.BaseSHA); err != nil {
		httpx.FromError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) secrets(w http.ResponseWriter, r *http.Request, wk store.Worker) {
	id, at, ok := stepArgs(w, r)
	if !ok {
		return
	}
	task, step, run, err := a.F.CheckRunning(r.Context(), wk.ID, id, at)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	spec, err := flow.SpecOf(task)
	if err != nil || step.Position >= len(spec.Steps) {
		httpx.FromError(w, fmt.Errorf("task %d: damaged pipeline copy: %v", task.ID, err))
		return
	}
	// the same function and the same file rights the assignment was made with
	proj, perr := a.St.Q().ProjectByID(r.Context(), task.ProjectID)
	if perr != nil && !errors.Is(perr, store.ErrNotFound) {
		httpx.FromError(w, perr)
		return
	}
	names := dispatch.StepSecrets(task, proj, spec.Steps[step.Position], flow.RunFiles(task, step, run))
	resp := protocol.SecretsResponse{Secrets: map[string]string{}}
	err = a.St.Tx(r.Context(), func(q store.Q) error {
		now := a.F.Now()
		// the secret fields of the step's services: resolved again here, for this
		// worker and this project only, from the same function the claim used
		svcs, err := dispatch.LoadServices(r.Context(), q)
		if err != nil {
			return err
		}
		stepSvcs, _ := svcs.For(task.ProjectID, wk.ID, spec.Steps[step.Position], task.Action, names)
		if len(stepSvcs.Secrets) > 0 {
			ids := make([]int64, 0, len(stepSvcs.Secrets))
			for _, sec := range stepSvcs.Secrets {
				if !slices.Contains(ids, sec.ServiceID) {
					ids = append(ids, sec.ServiceID)
				}
			}
			rows, err := q.ServiceSecretsOf(r.Context(), ids)
			if err != nil {
				return err
			}
			for _, sec := range stepSvcs.Secrets {
				if protocol.ReservedServiceEnv(sec.Env) {
					continue
				}
				i := slices.IndexFunc(rows, func(x store.ServiceSecret) bool { return x.ServiceID == sec.ServiceID && x.Key == sec.Key })
				if i < 0 {
					return fmt.Errorf("service secret %s has no saved value", sec.Env)
				}
				v, err := a.Box.Open(rows[i].ValueEnc, crypt.ServiceAAD(sec.ServiceID, sec.Key))
				if err != nil {
					return fmt.Errorf("service secret %s: %w", sec.Env, err)
				}
				resp.Secrets[sec.Env] = v
				if err := q.InsertSecretLog(r.Context(), now, task.ProjectID, sec.Env, task.ID, step.ID, at, wk.ID); err != nil {
					return err
				}
			}
		}
		// names only the services use (${NAME} in their environment) come with the step's
		// own, from the project of the task
		all := append(slices.Clone(names), stepSvcs.ServiceSecrets...)
		if len(all) > 0 {
			rows, err := q.SecretsByNames(r.Context(), task.ProjectID, all)
			if err != nil {
				return err
			}
			for _, s := range rows {
				if protocol.ReservedSecretName(s.Name) {
					continue // never hand over names that could subvert the worker's docker client
				}
				v, err := a.Box.Open(s.ValueEnc, crypt.SecretAAD(task.ProjectID, s.Name))
				if err != nil {
					return fmt.Errorf("secret %s: %w", s.Name, err)
				}
				resp.Secrets[s.Name] = v
				if err := q.InsertSecretLog(r.Context(), now, task.ProjectID, s.Name, task.ID, step.ID, at, wk.ID); err != nil {
					return err
				}
			}
		}
		repo, err := q.RepositoryByID(r.Context(), task.RepositoryID)
		if err != nil {
			return err
		}
		creds := a.Creds
		if creds == nil {
			creds = a.ownTokenCreds
		}
		user, tok, ok, err := creds(r.Context(), repo)
		if err != nil {
			return fmt.Errorf("repository credential: %w", err)
		}
		if ok {
			resp.Git = &protocol.GitCredential{Username: user, Password: tok}
		}
		return nil
	})
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if len(names) > 0 || len(resp.Secrets) > 0 {
		a.Hub.Publish(dto.EventProject, dto.HintProject{ID: task.ProjectID})
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, resp)
}

// ownTokenCreds is the credential rule before git accounts: the repository's
// own token. api.New replaces it with the full rule.
func (a *API) ownTokenCreds(ctx context.Context, repo store.Repository) (user, token string, ok bool, err error) {
	if len(repo.TokenEnc) == 0 {
		return "", "", false, nil
	}
	tok, err := a.Box.Open(repo.TokenEnc, crypt.RepoAAD(repo.ProjectID, repo.URL))
	if err != nil {
		return "", "", false, err
	}
	user = "git"
	if repo.Provider == dto.ProviderGitHub {
		user = "x-access-token"
	}
	return user, tok, true, nil
}

func (a *API) getPatch(w http.ResponseWriter, r *http.Request, wk store.Worker) {
	id, at, ok := stepArgs(w, r)
	if !ok {
		return
	}
	task, _, _, err := a.F.CheckHeld(r.Context(), a.St.Q(), wk.ID, id, at)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	body, err := a.F.ReadPatch(task)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}

// patchUploadTime is the most a patch upload may take (20 MB at 100 KB/s is 200 s).
const patchUploadTime = 10 * time.Minute

func (a *API) putPatch(w http.ResponseWriter, r *http.Request, wk store.Worker) {
	id, at, ok := stepArgs(w, r)
	if !ok {
		return
	}
	// a step that is held, or one that was canceled a moment ago (its changes are kept)
	task, step, run, canceled, err := a.F.PatchTarget(r.Context(), a.St.Q(), wk.ID, id, at)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if !flow.KeepsChanges(task, step, run) {
		httpx.Err(w, dto.ErrInvalid, "This step may not change files, so it has no patch.", nil)
		return
	}
	// a body that never ends must not hold the request forever
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(patchUploadTime))
	// the file is named by its content: nothing already stored is ever replaced
	rel, sum, n, err := a.Files.WriteAddressed(fmt.Sprintf("tasks/%d", task.ID),
		func(sum string) string { return files.DiffPathSHA(task.ID, step.ID, at, sum) }, r.Body, protocol.MaxPatchBytes)
	var mbe *http.MaxBytesError
	if errors.Is(err, files.ErrTooLarge) || errors.As(err, &mbe) {
		httpx.Err(w, dto.ErrTooLarge, "The patch is larger than 20 MB.", nil)
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if canceled && n == 0 {
		// an empty patch of a canceled step keeps nothing
		_ = a.Files.Remove(rel)
		httpx.FromError(w, flow.ErrStale())
		return
	}
	// the body took time: the attempt is checked again under the run lock
	if err := a.F.SetRunPatch(r.Context(), wk.ID, id, at, rel, sum); err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, protocol.PatchResponse{SHA256: sum})
}

const truncMarker = "\n[log truncated: the farm keeps at most 50 MB per step]\n"

func (a *API) logs(w http.ResponseWriter, r *http.Request, wk store.Worker) {
	id, at, ok := stepArgs(w, r)
	if !ok {
		return
	}
	off, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || off < 0 {
		httpx.Err(w, dto.ErrInvalid, "Add ?offset=K (bytes already uploaded).", nil)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, protocol.MaxLogChunk))
	if err != nil {
		httpx.Err(w, dto.ErrTooLarge, "A log chunk is at most 256 KB.", nil)
		return
	}
	task, step, _, err := a.F.CheckHeld(r.Context(), a.St.Q(), wk.ID, id, at)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	var next, size int64
	var mismatch bool
	err = a.St.Tx(r.Context(), func(q store.Q) error {
		run, err := q.RunForUpdate(r.Context(), id, at)
		if err != nil {
			return err
		}
		if off != run.LogSize {
			next, mismatch = run.LogSize, true
			return nil
		}
		rel := files.LogPath(task.ID, step.ID, at)
		have := a.Files.Size(rel)
		trunc := run.LogTruncated
		if !trunc {
			room := protocol.MaxLogTotal - have
			if int64(len(data)) <= room {
				if err = a.Files.Append(rel, data); err == nil {
					a.logTime(task.ID, step.ID, at, have, len(data))
				}
			} else {
				trunc = true
				if room > 0 {
					if err = a.Files.Append(rel, data[:room]); err == nil {
						a.logTime(task.ID, step.ID, at, have, int(room))
					}
				}
				if err == nil {
					err = a.Files.Append(rel, []byte(truncMarker))
				}
			}
			if err != nil {
				return err
			}
		}
		next = run.LogSize + int64(len(data))
		size = a.Files.Size(rel)
		return q.SetRunLog(r.Context(), run.ID, next, trunc)
	})
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if mismatch {
		httpx.JSON(w, http.StatusConflict, protocol.ErrorBody{Error: protocol.ErrOffsetMismatch,
			Message: "The server has a different amount of this log. Continue from next_offset.", NextOffset: &next})
		return
	}
	a.Hub.Publish(dto.EventLog, dto.HintLog{TaskID: task.ID, StepID: step.ID, Attempt: at, Size: size})
	httpx.JSON(w, http.StatusOK, protocol.LogsResponse{NextOffset: next})
}

// logTime notes when the bytes appended at offset were written: one entry per second at
// most. A failure is only logged, the upload does not depend on it.
func (a *API) logTime(taskID, stepID int64, attempt int, offset int64, n int) {
	if n <= 0 {
		return
	}
	if err := a.Files.AppendLogTime(files.LogTimesPath(taskID, stepID, attempt), offset, a.F.Now().Unix()); err != nil {
		slog.Warn("log times could not be saved", "task", taskID, "step", stepID, "err", err)
	}
}

func (a *API) result(w http.ResponseWriter, r *http.Request, wk store.Worker) {
	id, at, ok := stepArgs(w, r)
	if !ok {
		return
	}
	var req protocol.ResultRequest
	if !httpx.Read(w, r, &req, protocol.MaxResultBytes) {
		return
	}
	if err := a.F.Result(r.Context(), wk.ID, id, at, req); err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, protocol.EmptyObject{})
}
