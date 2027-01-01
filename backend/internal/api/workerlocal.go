package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/httpx"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// Local models of a worker, from the dashboard: the farm tells the worker through its
// heartbeat to add (or remove) a local OpenCode profile that points at a model machine's
// share. Nothing else is ever sent: no key, no path, no cloud profile (docs/SECURITY.md).

// installableWorker loads the worker and checks it can take instructions. It writes the
// answer and returns false otherwise.
func (a *App) installableWorker(w http.ResponseWriter, r *http.Request) (store.Worker, store.WorkerInfo, bool) {
	return a.workerAtRevision(w, r, protocol.RevisionInstall)
}

// workerAtRevision loads the worker and checks that it has said hello with at least the
// revision. It writes the answer (404, or 409 worker_update_required) and returns false
// otherwise.
func (a *App) workerAtRevision(w http.ResponseWriter, r *http.Request, min int) (store.Worker, store.WorkerInfo, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return store.Worker{}, store.WorkerInfo{}, false
	}
	wk, err := a.St.Q().WorkerByID(r.Context(), id)
	if err != nil || wk.RevokedAt != nil {
		httpx.Err(w, dto.ErrNotFound, "That worker does not exist (it may have been removed).", nil)
		return store.Worker{}, store.WorkerInfo{}, false
	}
	info := store.ParseInfo(wk.Info)
	if info.HelloAt.IsZero() {
		httpx.JSON(w, http.StatusConflict, dto.ErrorBody{Error: dto.ErrWorkerUpdateRequired, Message: "This worker has not reported yet. Start it, then try again."})
		return store.Worker{}, store.WorkerInfo{}, false
	}
	if info.Revision < min {
		httpx.JSON(w, http.StatusConflict, dto.ErrorBody{Error: dto.ErrWorkerUpdateRequired, Message: "Update farm-node on this worker first: " + a.updateCommand()})
		return store.Worker{}, store.WorkerInfo{}, false
	}
	return wk, info, true
}

// localProfileName is the profile name for a model id of a machine on a worker: local-<slug>.
// A name that is taken by something else gets a short hash of the machine and the id instead,
// so one request never silently points an existing profile (and the key stored for it) at
// another machine or model. Taken means: the worker has a profile of that name with another
// model, or one the farm made for another machine, or one it did not make (a hand-made one:
// its address is not known), or a request for it is open for another machine.
func localProfileName(info store.WorkerInfo, added []store.AddedLocal, open []store.InstructionRec, workerID int64, machine, id string) string {
	slug := profileSlug(id)
	name := "local-" + slug
	taken := false
	for _, p := range info.Profiles {
		if p.Name != name {
			continue
		}
		made := ""
		for _, ad := range added {
			if ad.WorkerID == workerID && ad.Name == name {
				made = ad.Machine
			}
		}
		taken = taken || p.Model != id || made != machine
	}
	for _, r := range open {
		taken = taken || (r.Name == name && r.Kind == protocol.InstructionAddLocal && (r.Machine != machine || r.Model != id))
	}
	if taken {
		return "local-" + hashSlug(slug, machine+"/"+id, 26)
	}
	return name
}

func (a *App) addWorkerLocalModel(w http.ResponseWriter, r *http.Request) {
	wk, info, ok := a.installableWorker(w, r)
	if !ok {
		return
	}
	var req dto.WorkerLocalModelInput
	if !httpx.Read(w, r, &req, 4<<10) {
		return
	}
	field := func(name, msg string) {
		httpx.Err(w, dto.ErrInvalid, msg, map[string]string{name: msg})
	}
	n, err := a.St.Q().LLMNodeByID(r.Context(), req.MachineID)
	if err != nil || n.UsedAt == nil || n.RevokedAt != nil {
		if err == nil || errors.Is(err, store.ErrNotFound) {
			field("machine", "Choose a model machine.")
		} else {
			httpx.FromError(w, err)
		}
		return
	}
	model := strings.TrimSpace(req.Model)
	rep := store.ParseLLMReport(n.Report)
	if model == "" || !rep.HasModel(model, store.ParseLLMModels(n.Models)) {
		field("model", "Choose a model of "+n.Name+".")
		return
	}
	endpoint, shareID, why := shareTarget(rep, model)
	if why != "" {
		field("model", why)
		return
	}
	q := a.St.Q()
	added, err := q.AddedLocals(r.Context())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	open, err := q.WorkerInstructions(r.Context(), wk.ID, a.F.Now())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	ctxLen := store.ParseLLMModelContexts(n.ModelContexts)[model]
	// Ollama takes a context only from the copy of the model the farm makes for it (name-farmctxN):
	// the base name always runs with Ollama's own default, whatever the profile says
	if rep.HostKind == protocol.HostOllama && ctxLen > 0 {
		derived := fmt.Sprintf("%s-farmctx%d", model, ctxLen)
		ready := false
		for _, l := range rep.Loaded {
			ready = ready || (l.APIModelID == derived && modelReady(l))
		}
		if !ready {
			field("model", "Load it once with this context first.")
			return
		}
		shareID = derived
	}
	if ctxLen == 0 {
		for _, l := range rep.Loaded {
			if (l.Model == model || l.APIModelID == model) && l.Context != nil && *l.Context > 0 {
				ctxLen = *l.Context
			}
		}
		if ctxLen == 0 && rep.HostKind == protocol.HostOllama {
			// not loaded, nothing saved: the profile would assume a window of 65536 that Ollama does not give
			field("model", "Load it once first, so the farm knows its context.")
			return
		}
	}
	_, err = a.St.Q().AddInstruction(r.Context(), store.InstructionRec{WorkerID: wk.ID, Kind: protocol.InstructionAddLocal, Name: localProfileName(info, added, open, wk.ID, n.Name, shareID),
		Endpoint: endpoint, Model: shareID, Context: ctxLen, Machine: n.Name, ModelName: model}, a.F.Now())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(dto.EventWorker, dto.HintWorker{ID: wk.ID})
	a.respondWorker(w, r, wk.ID, http.StatusAccepted)
}

func (a *App) removeWorkerLocalModel(w http.ResponseWriter, r *http.Request) {
	wk, info, ok := a.installableWorker(w, r)
	if !ok {
		return
	}
	name := r.PathValue("profile")
	var found *protocol.Profile
	for i := range info.Profiles {
		if info.Profiles[i].Name == name && info.Profiles[i].Local && info.Profiles[i].Harness == protocol.HarnessOpenCode {
			found = &info.Profiles[i]
		}
	}
	if found == nil {
		httpx.Err(w, dto.ErrNotFound, "This worker has no local OpenCode model by that name. Other profiles are changed in its config.yaml.", nil)
		return
	}
	machine := ""
	added, err := a.St.Q().AddedLocals(r.Context())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	for _, ad := range added {
		if ad.WorkerID == wk.ID && ad.Name == name {
			machine = ad.Machine
		}
	}
	if _, err := a.St.Q().AddInstruction(r.Context(), store.InstructionRec{WorkerID: wk.ID, Kind: protocol.InstructionRemoveLocal, Name: name,
		Machine: machine, ModelName: found.Model}, a.F.Now()); err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(dto.EventWorker, dto.HintWorker{ID: wk.ID})
	a.respondWorker(w, r, wk.ID, http.StatusAccepted)
}

func (a *App) cancelWorkerInstruction(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	iid, err := strconv.ParseInt(r.PathValue("instruction"), 10, 64)
	if err != nil || iid < 1 {
		httpx.Err(w, dto.ErrNotFound, "No such request.", nil)
		return
	}
	done, err := a.St.Q().CancelInstruction(r.Context(), id, iid, a.F.Now())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if !done {
		httpx.Err(w, dto.ErrNotFound, "The worker already has that request, or it is finished. It cannot be cancelled now.", nil)
		return
	}
	a.Hub.Publish(dto.EventWorker, dto.HintWorker{ID: id})
	a.respondWorker(w, r, id, http.StatusOK)
}

// tryAgain is "Try again now" on a task that waits for a usage limit: for every profile of the workers
// this task may use that the farm holds as limit reached, the farm forgets the limit and tells the worker
// (the clear_limit instruction, the worker forgets it too and says so in its next hello). A worker with
// an older farm-node cannot be told: it is named, and its limit stays until the reset.
func (a *App) tryAgain(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	ctx, q := r.Context(), a.St.Q()
	task, err := q.TaskByID(ctx, id)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	proj, err := q.ProjectByID(ctx, task.ProjectID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	allowed, err := q.ProjectWorkerIDs(ctx, proj.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	now := a.F.Now()
	views, err := dispatch.Views(ctx, q, now, a.Cfg.Lease)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	out := dto.TryAgainResponse{Asked: []string{}, NeedUpdate: []string{}}
	for _, v := range views {
		if v.W.RevokedAt != nil || (!proj.AllWorkers && !slices.Contains(allowed, v.W.ID)) {
			continue
		}
		info, changed, held := v.Info, false, false
		for i := range info.Profiles {
			p := &info.Profiles[i]
			if p.Status != protocol.ProfileLimitReached {
				continue
			}
			held = true
			if info.Revision < protocol.RevisionInstall {
				continue
			}
			if _, err := q.AddInstruction(ctx, store.InstructionRec{WorkerID: v.W.ID, Kind: protocol.InstructionClearLimit, Name: p.Name}, now); err != nil {
				httpx.FromError(w, err)
				return
			}
			// the farm's own note of the limit goes too, so the step can be given out at once
			p.Status = protocol.ProfileReady
			delete(info.AvailableAt, p.Name)
			changed = true
		}
		switch {
		case changed:
			if err := q.SaveWorkerInfo(ctx, v.W.ID, info.Marshal()); err != nil {
				httpx.FromError(w, err)
				return
			}
			out.Asked = append(out.Asked, v.W.Name)
			a.Hub.Publish(dto.EventWorker, dto.HintWorker{ID: v.W.ID})
		case held:
			out.NeedUpdate = append(out.NeedUpdate, v.W.Name)
		}
	}
	if len(out.Asked) == 0 && len(out.NeedUpdate) == 0 {
		httpx.Err(w, dto.ErrNotFound, "No worker of this project holds a usage limit now.", nil)
		return
	}
	a.Hub.Publish(dto.EventTask, dto.HintTask{ID: id})
	httpx.JSON(w, http.StatusOK, out)
}
