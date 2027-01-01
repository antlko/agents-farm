package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/crypt"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/httpx"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/texts"
)

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d d ago", int(d.Hours()/24))
}

const updateRequiredText = "Update this worker: it runs an older farm-node and gets no new tasks."

// updateCommand is what the user runs on the worker's machine; the install
// script updates the binary and restarts the service without a token.
func (a *App) updateCommand() string {
	return "curl -fsSL " + a.Cfg.PublicURL + "/install.sh | sh"
}

// slotsFit is how many slots the worker's Docker CPUs and memory allow with
// the farm's slot size, at least 1; nil when the worker did not report them.
func (a *App) slotsFit(info store.WorkerInfo) *int {
	fit := -1
	if info.DockerCPUs > 0 && a.Cfg.SlotCPUs > 0 {
		fit = info.DockerCPUs / a.Cfg.SlotCPUs
	}
	if info.DockerMemoryMB > 0 && a.Cfg.SlotMemoryMB > 0 {
		if m := info.DockerMemoryMB / a.Cfg.SlotMemoryMB; fit < 0 || m < fit {
			fit = m
		}
	}
	if fit < 0 {
		return nil
	}
	fit = max(fit, 1)
	return &fit
}

func (a *App) workerDTO(v dispatch.WorkerView, running []store.RunningWorkerRow, now time.Time) dto.Worker {
	return a.workerDTOWith(v, running, nil, nil, now)
}

// workerDTOWith adds what the database knows about local models: the instructions of
// this worker and the machine each of its local profiles was made for.
func (a *App) workerDTOWith(v dispatch.WorkerView, running []store.RunningWorkerRow, instr []store.InstructionRec, added []store.AddedLocal, now time.Time) dto.Worker {
	out := a.workerBase(v, running, now)
	for _, r := range instr {
		if r.WorkerID != v.W.ID {
			continue
		}
		out.Instructions = append(out.Instructions, dto.WorkerInstruction{ID: r.ID, Kind: r.Kind, Profile: r.Name, Machine: r.Machine, Model: r.ModelName,
			State: r.State, Message: r.Message, CreatedAt: utc(r.CreatedAt), FinishedAt: utcp(r.FinishedAt)})
	}
	for i, p := range out.Profiles {
		for _, ad := range added {
			if ad.WorkerID == v.W.ID && ad.Name == p.Name && p.Local {
				out.Profiles[i].Machine = ad.Machine
			}
		}
	}
	return out
}

// hiddenProblem: a local model that does not answer or is not loaded is no problem; the model
// machine holds one model at a time, so the dashboard shows it as Offline instead.
func hiddenProblem(code string) bool {
	return code == "local_model_unreachable" || code == "local_model_not_loaded"
}

// alertID is the same while the same alert persists and changes when it goes away and comes back.
func alertID(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}

func (a *App) workerBase(v dispatch.WorkerView, running []store.RunningWorkerRow, now time.Time) dto.Worker {
	info := v.Info
	out := dto.Worker{
		ID: v.W.ID, Name: v.W.Name, LastSeenAt: utcp(v.W.LastSeenAt), SlotsTotal: v.Total(), SlotsUsed: v.Used,
		OS: info.OS, Arch: info.Arch, Cores: info.Cores, RAMTotalMB: info.RAMTotalMB, NodeVersion: info.NodeVersion,
		Capabilities: append([]string{}, info.Capabilities...), Profiles: []dto.ProfileInfo{}, Problems: []dto.Problem{}, Running: []dto.RunningStep{},
	}
	out.SlotsFit = a.slotsFit(info)
	out.CanInstall = !info.HelloAt.IsZero() && info.Revision >= protocol.RevisionInstall
	out.Instructions = []dto.WorkerInstruction{}
	if v.UpdateRequired() {
		out.UpdateRequired = true
		out.UpdateCommand = a.updateCommand()
	}
	// an older worker works as before but does not run every kind of step: a note on
	// its page, nothing more
	if !info.HelloAt.IsZero() && info.Revision >= protocol.MinRevision && info.Revision < protocol.Revision {
		out.Outdated = true
		out.OutdatedText = "Until then local models cannot be added to it or removed from the dashboard."
		switch {
		case info.Revision >= protocol.RevisionLocalEffort:
			out.OutdatedText = "Until then the changes of a step you cancel are not kept."
		case info.Revision < protocol.RevisionTesters:
			out.OutdatedText = "Until then this worker cannot run tests with a prompt or project functions."
		case info.Revision < 4:
			out.OutdatedText = "Until then this worker does not run steps with special file rights, such as Research."
		case info.Revision < protocol.RevisionMachine:
			out.OutdatedText = "Until then this worker does not run steps on a model machine."
		case info.Revision >= protocol.RevisionServiceSecrets:
			out.OutdatedText = "Until then this worker does not run steps that set an effort for its own local model."
		case info.Revision >= protocol.RevisionServices:
			out.OutdatedText = "Until then this worker does not run steps whose services use a secret of the project."
		case info.Revision >= protocol.RevisionInstall:
			out.OutdatedText = "Until then this worker does not run steps that use services."
		}
		out.OutdatedText = "An update is available. " + out.OutdatedText
		out.UpdateCommand = a.updateCommand()
	}
	if v.W.State != "" {
		ram, disk := v.HB.RAMFreeMB, v.HB.DiskFreeMB
		out.RAMFreeMB, out.DiskFreeMB = &ram, &disk
		out.RAMCacheMB = v.HB.RAMCacheMB
	}
	for _, p := range info.Profiles {
		pi := dto.ProfileInfo{Name: p.Name, Harness: p.Harness, Model: p.Model, Version: p.Version, Auth: p.Auth, Status: p.Status, Local: p.Local}
		if p.Status == protocol.ProfileLimitReached {
			if at, ok := info.AvailableAt[p.Name]; ok {
				u := at.UTC()
				pi.AvailableAt = &u
			}
		}
		pi.Limits = limitsDTO(p.Limits, info.HelloAt)
		out.Profiles = append(out.Profiles, pi)
	}
	var blocking *store.ProblemRec
	for i, p := range v.Problems {
		if hiddenProblem(p.Code) {
			continue
		}
		msg, fix := p.Message, p.Fix
		if def, ok := protocol.ProblemCatalog[p.Code]; ok {
			msg, fix = firstNonEmpty(msg, def.Message), firstNonEmpty(fix, def.Fix)
		}
		out.Problems = append(out.Problems, dto.Problem{Code: p.Code, Message: msg, Fix: fix, Blocking: p.Blocking, Since: utc(p.Since)})
		if p.Blocking && blocking == nil {
			blocking = &v.Problems[i]
		}
	}
	idle := map[int64]int{}
	for _, hs := range v.HB.Steps {
		idle[hs.StepID] = hs.IdleS
	}
	for _, r := range running {
		if r.WorkerID != v.W.ID {
			continue
		}
		rs := dto.RunningStep{TaskID: r.TaskID, Title: r.Title, StepName: r.Name, Phase: deref(r.Phase), Slots: dispatch.ResolveSlots(r.Slots, v.Total()), IdleS: idle[r.StepID]}
		if r.StartedAt != nil {
			rs.RunningS = max2(int(now.Sub(*r.StartedAt).Seconds()), 0)
		}
		out.Running = append(out.Running, rs)
	}
	switch {
	case v.W.Paused:
		by := dto.PausedByDashboard
		out.PausedBy = &by
	case v.W.State == protocol.StatePaused || v.W.State == protocol.StateDraining:
		by := dto.PausedByMachine
		out.PausedBy = &by
	}
	switch {
	case !v.Live:
		out.Status = dto.WorkerOffline
		if v.W.LastSeenAt != nil {
			out.StatusText = "Offline, last seen " + ago(now.Sub(*v.W.LastSeenAt))
		} else {
			out.StatusText = "Offline"
		}
	case v.Paused():
		out.Status = dto.WorkerPaused
		if v.W.Paused {
			out.StatusText = "Paused from the dashboard. Not taking tasks."
		} else {
			out.StatusText = "Paused on the machine. Run: farm-node resume"
		}
	case v.UpdateRequired():
		out.Status = dto.WorkerNeedsAttention
		out.StatusText = updateRequiredText
	case blocking != nil:
		out.Status = dto.WorkerNeedsAttention
		out.StatusText = firstNonEmpty(blocking.Message, protocol.ProblemCatalog[blocking.Code].Message)
	case v.Used > 0:
		out.Status = dto.WorkerWorking
		if len(out.Running) > 0 {
			out.StatusText = out.Running[0].Title
			if n := len(out.Running) - 1; n > 0 {
				out.StatusText += fmt.Sprintf(", %d more", n)
			}
		} else {
			out.StatusText = "Working"
		}
	default:
		out.Status = dto.WorkerIdle
		out.StatusText = "Ready for a task"
	}
	return out
}

func (a *App) allWorkers(ctx context.Context, q store.Q) ([]dto.Worker, error) {
	now := a.F.Now()
	views, err := dispatch.Views(ctx, q, now, a.Cfg.Lease)
	if err != nil {
		return nil, err
	}
	running, err := q.RunningOnWorkers(ctx)
	if err != nil {
		return nil, err
	}
	costs, err := q.WorkerCosts(ctx, now)
	if err != nil {
		return nil, err
	}
	instr, err := q.AllInstructions(ctx, now)
	if err != nil {
		return nil, err
	}
	added, err := q.AddedLocals(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]dto.Worker, len(views))
	for i, v := range views {
		out[i] = a.workerDTOWith(v, running, instr, added, now)
		for _, c := range costs {
			if c.WorkerID == v.W.ID {
				out[i].Cost = dto.WorkerCost{Last24hUSD: round2(c.Day), Last7dUSD: round2(c.Week)}
			}
		}
	}
	return out, nil
}

func (a *App) listWorkers(w http.ResponseWriter, r *http.Request) {
	ws, err := a.allWorkers(r.Context(), a.St.Q())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, ws)
}

func (a *App) getWorker(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	a.respondWorker(w, r, id, http.StatusOK)
}

func (a *App) respondWorker(w http.ResponseWriter, r *http.Request, id int64, status int) {
	ws, err := a.allWorkers(r.Context(), a.St.Q())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	for _, x := range ws {
		if x.ID == id {
			httpx.JSON(w, status, x)
			return
		}
	}
	httpx.Err(w, dto.ErrNotFound, "That worker does not exist (it may have been removed).", nil)
}

func (a *App) patchWorker(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var req dto.WorkerPatch
	if !httpx.Read(w, r, &req, 4<<10) {
		return
	}
	if req.Name == nil && req.Slots == nil {
		httpx.Err(w, dto.ErrInvalid, "Send a new name or a new number of slots.", nil)
		return
	}
	name := ""
	if req.Name != nil {
		if name = strings.TrimSpace(*req.Name); name == "" || len([]rune(name)) > 48 {
			httpx.Err(w, dto.ErrInvalid, "Use a name of 1 to 48 characters.", map[string]string{"name": "Use a name of 1 to 48 characters."})
			return
		}
	}
	if req.Slots != nil && (*req.Slots < dto.MinWorkerSlots || *req.Slots > dto.MaxWorkerSlots) {
		msg := fmt.Sprintf("Use a whole number of slots from %d to %d.", dto.MinWorkerSlots, dto.MaxWorkerSlots)
		httpx.Err(w, dto.ErrInvalid, msg, map[string]string{"slots": msg})
		return
	}
	q := a.St.Q()
	wk, err := q.WorkerByID(r.Context(), id)
	if err != nil || wk.RevokedAt != nil {
		httpx.Err(w, dto.ErrNotFound, "That worker does not exist (it may have been removed).", nil)
		return
	}
	if req.Name != nil {
		if err := q.RenameWorker(r.Context(), id, name); err != nil {
			if err == store.ErrDuplicate {
				httpx.Err(w, dto.ErrInvalid, "Another worker already has that name.", map[string]string{"name": "Another worker already has that name."})
				return
			}
			httpx.FromError(w, err)
			return
		}
	}
	if req.Slots != nil {
		// Takes effect on the next claim and reaches the worker with its next
		// heartbeat; steps that already run are not stopped.
		if err := q.SetWorkerSlots(r.Context(), id, *req.Slots); err != nil {
			httpx.FromError(w, err)
			return
		}
	}
	a.Hub.Publish(dto.EventWorker, dto.HintWorker{ID: id})
	a.getWorker(w, r)
}

func (a *App) pauseWorker(paused bool) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r, "id")
		if !ok {
			return
		}
		q := a.St.Q()
		wk, err := q.WorkerByID(r.Context(), id)
		if err != nil || wk.RevokedAt != nil {
			httpx.Err(w, dto.ErrNotFound, "That worker does not exist (it may have been removed).", nil)
			return
		}
		if err := q.SetWorkerPaused(r.Context(), id, paused); err != nil {
			httpx.FromError(w, err)
			return
		}
		a.Hub.Publish(dto.EventWorker, dto.HintWorker{ID: id})
		a.getWorker(w, r)
	}
}

func (a *App) removeWorker(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	wk, err := a.St.Q().WorkerByID(r.Context(), id)
	if err != nil || wk.RevokedAt != nil {
		httpx.Err(w, dto.ErrNotFound, "That worker does not exist (it may have been removed).", nil)
		return
	}
	if err := a.F.RemoveWorker(r.Context(), id); err != nil {
		httpx.FromError(w, err)
		return
	}
	// a worker is revoked, not deleted, so its services (and their secrets) go here
	users, err := switchedProjects(r.Context(), a.St.Q(), a.workerServiceNames(r.Context(), id)...)
	if err == nil {
		err = a.St.Q().DeleteServicesOfWorker(r.Context(), id)
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	for _, p := range users {
		a.Hub.Publish(dto.EventProject, dto.HintProject{ID: p})
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- worker tokens ----

const tokenLife = time.Hour

func (a *App) createWorkerToken(w http.ResponseWriter, r *http.Request) {
	tok := crypt.Token(protocol.TokenPrefix)
	now := a.F.Now()
	row, err := a.St.Q().CreateWorkerToken(r.Context(), crypt.Hash(tok), now, now.Add(tokenLife))
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, dto.WorkerTokenCreated{
		ID: row.ID, Token: tok, ExpiresAt: utc(row.ExpiresAt),
		Command: fmt.Sprintf("curl -fsSL %s/install.sh | sh -s -- --token %s", a.Cfg.PublicURL, tok),
	})
}

func (a *App) getWorkerToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	q := a.St.Q()
	t, err := q.WorkerTokenByID(r.Context(), id)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	out := dto.WorkerTokenStatus{Status: dto.TokenWaiting}
	switch {
	case t.UsedAt != nil:
		out.Status = dto.TokenUsed
		if t.WorkerID != nil {
			if wk, err := q.WorkerByID(r.Context(), *t.WorkerID); err == nil {
				out.Worker = &dto.WorkerRef{ID: wk.ID, Name: wk.Name}
			}
		}
	case !a.F.Now().Before(t.ExpiresAt):
		out.Status = dto.TokenExpired
	}
	httpx.JSON(w, http.StatusOK, out)
}

// ---- overview ----

func (a *App) overview(w http.ResponseWriter, r *http.Request) {
	ctx, q := r.Context(), a.St.Q()
	now := a.F.Now()
	counters, err := q.OverviewCounters(ctx)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	series, err := q.Series(ctx, now)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	card := func(status string) dto.Counter {
		c := dto.Counter{Series: make([]int, 12)}
		if s, ok := series[status]; ok {
			c.Series = s
		}
		if row, ok := counters[status]; ok {
			c.Count, c.Since = row.Count, utcp(row.Since)
		}
		return c
	}
	out := dto.Overview{Counters: dto.Counters{
		NeedsHuman: card(dto.TaskNeedsHuman), Failed: card(dto.TaskFailed), Running: card(dto.TaskRunning), Queued: card(dto.TaskQueued)},
		Alerts: []dto.Alert{}}
	views, err := dispatch.Views(ctx, q, now, a.Cfg.Lease)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	read, err := q.ReadAlertIDs(ctx)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	for _, v := range views {
		wid := v.W.ID
		ws := strconv.FormatInt(wid, 10)
		if v.Live && v.UpdateRequired() {
			out.Alerts = append(out.Alerts, dto.Alert{ID: alertID("update", ws, strconv.Itoa(v.Info.Revision), strconv.Itoa(protocol.Revision)), Code: dto.AlertWorkerUpdateRequired, Severity: dto.SeverityWarning, Title: "Worker needs an update",
				Detail: v.W.Name + " runs an older farm-node and gets no new tasks.", Fix: "Run on that machine: " + a.updateCommand(), WorkerID: &wid, Since: utc(v.Info.HelloAt)})
		}
		if !v.Live {
			if v.W.LastSeenAt != nil && !v.W.Paused {
				out.Alerts = append(out.Alerts, dto.Alert{ID: alertID("offline", ws, strconv.FormatInt(v.W.LastSeenAt.UnixNano(), 10)), Code: "worker_offline", Severity: dto.SeverityWarning, Title: "Worker offline",
					Detail: v.W.Name + ", last seen " + ago(now.Sub(*v.W.LastSeenAt)), Fix: "Start it on that machine: farm-node run (or farm-node service start if it runs as a service)", WorkerID: &wid, Since: utc(*v.W.LastSeenAt)})
			}
			continue
		}
		for _, p := range v.Problems {
			if hiddenProblem(p.Code) {
				continue
			}
			def, known := protocol.ProblemCatalog[p.Code]
			title, fix := p.Message, p.Fix
			detail := v.W.Name
			if known {
				title, fix = def.Message, firstNonEmpty(p.Fix, def.Fix)
				if p.Message != "" && p.Message != def.Message {
					detail += ", " + p.Message
				}
			}
			sev := dto.SeverityWarning
			if p.Blocking {
				sev = dto.SeverityError
			}
			out.Alerts = append(out.Alerts, dto.Alert{ID: alertID("problem", ws, store.ProblemIdentity(p.Code, p.Message), strconv.FormatInt(p.Since.UnixNano(), 10)), Code: p.Code, Severity: sev, Title: title, Detail: detail, Fix: fix, WorkerID: &wid, Since: utc(p.Since)})
		}
	}
	textAlerts, err := outdatedTexts(ctx, q)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	out.Alerts = append(out.Alerts, textAlerts...)
	for i := range out.Alerts {
		out.Alerts[i].Read = read[out.Alerts[i].ID]
	}
	sort.SliceStable(out.Alerts, func(i, j int) bool {
		if (out.Alerts[i].Severity == dto.SeverityError) != (out.Alerts[j].Severity == dto.SeverityError) {
			return out.Alerts[i].Severity == dto.SeverityError
		}
		return out.Alerts[i].Since.Before(out.Alerts[j].Since)
	})
	httpx.JSON(w, http.StatusOK, out)
}

// outdatedTexts is one alert for every shared text the user changed that lacks
// something this version of the farm needs, so the built-in text is used.
func outdatedTexts(ctx context.Context, q store.Q) ([]dto.Alert, error) {
	changed, err := q.SharedTexts(ctx)
	if err != nil {
		return nil, err
	}
	keys := texts.Set(changed).Outdated()
	if len(keys) == 0 {
		return nil, nil
	}
	since, err := q.SharedTextTimes(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]dto.Alert, len(keys))
	for i, key := range keys {
		t, _ := texts.Find(key)
		var need []string
		for _, m := range texts.Check(key, changed[key]) {
			need = append(need, m.Text)
		}
		detail := t.Title + ": the farm uses its built-in text until you correct yours."
		if len(need) > 0 {
			detail = t.Title + ": the farm uses its built-in text until you add " + strings.Join(need, ", ") + "."
		}
		out[i] = dto.Alert{ID: alertID("text", key, strconv.FormatInt(since[key].UnixNano(), 10)), Code: dto.AlertTextOutdated, Severity: dto.SeverityWarning, Title: "A shared text needs an update",
			Detail: detail, Fix: "Open Agents, Shared texts", Since: utc(since[key])}
	}
	return out, nil
}

// markAlertsRead is POST /api/alerts/read.
func (a *App) markAlertsRead(w http.ResponseWriter, r *http.Request) {
	var req dto.AlertsRead
	if !httpx.Read(w, r, &req, 64<<10) {
		return
	}
	if len(req.IDs) == 0 || len(req.IDs) > maxReadAlerts {
		httpx.Err(w, dto.ErrInvalid, "Send between 1 and 500 alert ids.", nil)
		return
	}
	for _, id := range req.IDs {
		if id == "" || len(id) > 64 {
			httpx.Err(w, dto.ErrInvalid, "An alert id is 1 to 64 characters.", nil)
			return
		}
	}
	if err := a.St.Q().MarkAlertsRead(r.Context(), req.IDs, a.F.Now()); err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(dto.EventWorker, dto.HintWorker{})
	w.WriteHeader(http.StatusNoContent)
}

const maxReadAlerts = 500

func round2(f float64) float64 { return math.Round(f*100) / 100 }

// limitsDTO turns the offsets of the hello (taken at helloAt) into instants. The
// worker's clock is never compared with the server's.
func limitsDTO(l *protocol.ProfileLimits, helloAt time.Time) *dto.ProfileLimits {
	if l == nil || helloAt.IsZero() {
		return nil
	}
	out := &dto.ProfileLimits{ObservedAt: helloAt.Add(-time.Duration(l.AgeS) * time.Second).UTC(), Windows: []dto.LimitWindow{}}
	for _, w := range l.Windows {
		x := dto.LimitWindow{Kind: w.Kind, Label: w.Label, Percent: w.Percent, Status: w.Status}
		if w.ResetsInS != nil {
			t := helloAt.Add(time.Duration(*w.ResetsInS) * time.Second).UTC()
			x.ResetsAt = &t
		}
		out.Windows = append(out.Windows, x)
	}
	if e := l.Extra; e != nil {
		out.Extra = &dto.ExtraUsage{InUse: e.InUse, UsedCents: e.UsedCents, LimitCents: e.LimitCents, Currency: e.Currency}
	}
	return out
}
