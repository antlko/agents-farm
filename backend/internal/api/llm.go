package api

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/crypt"
	"agent-farm/internal/dispatch"
	"agent-farm/internal/httpx"
	"agent-farm/internal/llmapi"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// The LLM node dashboard routes and the Windows installer of the program.
// The node protocol itself is package llmapi.

//go:embed install-llm.ps1
var installLLMScript string

func (a *App) llmRoutes() []Route {
	pub := func(p string, h http.HandlerFunc) Route { return Route{p, "public", a.public(h)} }
	return []Route{
		pub("GET "+protocol.PathInstallLLM, a.installLLM),
		a.sessionRoute("GET /api/llm-nodes", a.listLLMNodes),
		a.sessionRoute("GET /api/llm-nodes/{id}", a.getLLMNode),
		a.sessionRoute("PATCH /api/llm-nodes/{id}", a.patchLLMNode),
		a.sessionRoute("DELETE /api/llm-nodes/{id}", a.removeLLMNode),
		a.sessionRoute("POST /api/llm-nodes/{id}/load", a.loadLLMModel),
		a.sessionRoute("POST /api/llm-nodes/{id}/unload", a.unloadLLMModel),
		a.sessionRoute("PUT /api/llm-nodes/{id}/models", a.putLLMModels),
		a.sessionRoute("PUT /api/llm-nodes/{id}/model-context", a.putLLMModelContext),
		a.sessionRoute("POST /api/llm-nodes/{id}/release", a.releaseLLMNode),
		a.sessionRoute("POST /api/llm-tokens", a.createLLMToken),
		a.sessionRoute("GET /api/llm-tokens/{id}", a.getLLMToken),
	}
}

// LLMPatterns lists the LLM node API routes (they accept only an LLM node key).
func (a *App) LLMPatterns() []string { return a.llm.Patterns() }

// installLLM serves the ASCII PowerShell installer with the farm's address filled in.
func (a *App) installLLM(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(strings.ReplaceAll(installLLMScript, "__PUBLIC_URL__", a.Cfg.PublicURL)))
}

func llmStatusText(n store.LLMNode, rep protocol.LLMReportRequest, cmd store.LLMCommandRec, online bool, now time.Time) string {
	if !online {
		if n.LastSeenAt != nil {
			return "Offline, last seen " + ago(now.Sub(*n.LastSeenAt))
		}
		return "Offline"
	}
	switch {
	case rep.Host == protocol.HostNotRunning:
		return hostName(rep.HostKind) + " is not running on that machine."
	case rep.Host == protocol.HostUnexpected:
		return hostName(rep.HostKind) + " answered in a way this version does not understand."
	case rep.Host == protocol.HostNeedsKey:
		return hostName(rep.HostKind) + " wants an API key, and the model machine program sends none."
	case cmd.Active() && cmd.Kind == protocol.LLMCommandUnload:
		return "Unloading " + cmd.Model
	case cmd.Active():
		return "Loading " + cmd.Model
	}
	return "Online"
}

// hostName is how a status text names the model server of a kind.
func hostName(kind string) string {
	switch kind {
	case protocol.HostStrata:
		return "Strata"
	case protocol.HostOllama:
		return "Ollama"
	}
	return "The model server"
}

// modelReady is true for an instance the host says is ready.
func modelReady(m protocol.LLMLoaded) bool { return strings.EqualFold(m.Status, "ready") }

// llmExtra is what a node's DTO needs besides its row: the title of the task that
// holds it and the tasks waiting for it.
type llmExtra struct {
	titles  map[int64]string
	waiting map[string][]dispatch.MachineTask
}

// llmNodes builds the DTOs of nodes, with the hold and the queue.
func (a *App) llmNodes(ctx context.Context, ns []store.LLMNode, now time.Time) ([]dto.LLMNode, error) {
	q := a.St.Q()
	var held []int64
	holders := map[string]int64{}
	for _, n := range ns {
		if n.HeldByTask != nil {
			held = append(held, *n.HeldByTask)
			holders[n.Name] = *n.HeldByTask
		}
	}
	x := llmExtra{titles: map[int64]string{}}
	var err error
	if len(held) > 0 {
		if x.titles, err = q.LLMHeldTitles(ctx, held); err != nil {
			return nil, err
		}
	}
	if x.waiting, err = dispatch.MachineQueue(ctx, q, holders); err != nil {
		return nil, err
	}
	out := make([]dto.LLMNode, len(ns))
	for i, n := range ns {
		out[i] = a.llmNodeDTO(n, now, x)
	}
	return out, nil
}

func (a *App) llmNodeOne(ctx context.Context, n store.LLMNode, now time.Time) (dto.LLMNode, error) {
	out, err := a.llmNodes(ctx, []store.LLMNode{n}, now)
	if err != nil {
		return dto.LLMNode{}, err
	}
	return out[0], nil
}

func (a *App) llmNodeDTO(n store.LLMNode, now time.Time, x llmExtra) dto.LLMNode {
	info := store.ParseLLMInfo(n.Info)
	rep := store.ParseLLMReport(n.Report)
	rec := store.ParseLLMCommand(n.Command).AtNode(n, now)
	online := store.LLMOnline(n, now)
	if !online {
		// a machine that does not report has no "now": what it had loaded, how full its
		// memory was and what it was loading are old news, and are not shown as current
		rep.Loaded = []protocol.LLMLoaded{}
		rep.VRAMUsedGB, rep.VRAMTotalGB, rep.RAMUsedGB, rep.RAMTotalGB = nil, nil, nil, nil
	}
	out := dto.LLMNode{
		ID: n.ID, Name: n.Name, Status: dto.LLMOffline, LastSeenAt: utcp(n.LastSeenAt),
		OS: info.OS, Arch: info.Arch, Version: info.Version, Host: rep.Host, HostKind: rep.HostKind, Can: llmCan(rep),
		VRAMUsedGB: rep.VRAMUsedGB, VRAMTotalGB: rep.VRAMTotalGB, RAMUsedGB: rep.RAMUsedGB, RAMTotalGB: rep.RAMTotalGB,
		Loaded: make([]dto.LLMLoaded, len(rep.Loaded)), Installed: make([]dto.LLMInstalled, len(rep.Installed)),
		Share:   dto.LLMShare{URL: rep.Share.URL, State: rep.Share.State},
		Models:  []dto.LLMModelEntry{},
		Waiting: []dto.LLMWaiting{},
	}
	ctxs := store.ParseLLMModelContexts(n.ModelContexts)
	saved := store.ParseLLMModels(n.Models)
	for _, m := range rep.ModelNames(saved) {
		if !pipeline.MachineModelPattern.MatchString(m) {
			continue // a name no step may use: it is not offered
		}
		e := dto.LLMModelEntry{Model: m, State: dispatch.ModelState(rep, m), Efforts: []string{}, Saved: slices.Contains(saved, m)}
		if levels, ok := rep.EffortsOf(m); ok {
			e.Efforts = append(e.Efforts, levels...)
		}
		if c, ok := ctxs[m]; ok {
			e.Context = &c
		}
		for _, in := range rep.Installed {
			if in.Model == m {
				e.DiskGB = in.DiskGB
			}
		}
		_, _, why := shareTarget(rep, m)
		e.Install, e.InstallNote = why == "", why
		out.Models = append(out.Models, e)
	}
	if n.HeldByTask != nil && n.HeldSince != nil {
		out.HeldBy = &dto.LLMHeldBy{TaskID: *n.HeldByTask, Title: x.titles[*n.HeldByTask], Since: utc(*n.HeldSince)}
	}
	for _, w := range x.waiting[n.Name] {
		out.Waiting = append(out.Waiting, dto.LLMWaiting{TaskID: w.ID, Title: w.Title})
	}
	if online {
		out.Status = dto.LLMOnline
	}
	shareOn := rep.Share.State == protocol.ShareOn && rep.Share.URL != ""
	slugs := localSlugs(rep.Loaded)
	for i, m := range rep.Loaded {
		out.Loaded[i] = dto.LLMLoaded{Model: m.Model, APIModelID: m.APIModelID, Label: m.Label, Status: m.Status, Context: m.Context}
		// only a model that is ready can answer a worker: not one that is loading,
		// unloading or in error
		if shareOn && modelReady(m) {
			out.Loaded[i].LocalCommand = localModelCommand(rep.Share.URL, m.APIModelID, slugs[i])
		}
	}
	for i, m := range rep.Installed {
		out.Installed[i] = dto.LLMInstalled{Model: m.Model, Name: m.Name, Ready: m.Ready, DiskGB: m.DiskGB}
	}
	out.StatusText = llmStatusText(n, rep, rec, online, now)
	// "auto" follows whatever is loaded: it makes sense only with exactly one model loaded
	if shareOn && len(rep.Loaded) == 1 && modelReady(rep.Loaded[0]) && shellWord(rep.Share.URL) {
		out.LocalCommand = "farm-node setup --local-url " + strings.TrimRight(rep.Share.URL, "/") + " --local-model auto"
	}
	if rec.ID != 0 {
		c := &dto.LLMCommandInfo{ID: rec.ID, Kind: rec.Kind, Model: rec.Model, Keep: rec.Keep, State: rec.State, Message: rec.Message,
			CreatedAt: utc(rec.CreatedAt), FinishedAt: utcp(rec.FinishedAt)}
		out.Command = c
	}
	return out
}

// shareTarget is where a worker reaches a model of the machine: the share address
// without /v1 and the id the model has on it. why is "" when both are known, else the
// reason in a few words. A loaded model has its id from the host; for Ollama and
// OpenAI-compatible servers the id is the name; Strata says it only while loaded.
func shareTarget(rep protocol.LLMReportRequest, name string) (endpoint, id, why string) {
	if rep.Share.State != protocol.ShareOn || rep.Share.URL == "" {
		return "", "", "Turn on sharing on the machine first."
	}
	endpoint = strings.TrimSuffix(strings.TrimRight(rep.Share.URL, "/"), "/v1")
	if !shellWord(endpoint) {
		return "", "", "The machine's share address is not a plain address."
	}
	for _, m := range rep.Loaded {
		if (m.Model == name || m.APIModelID == name) && m.APIModelID != "" {
			id = m.APIModelID
			break
		}
	}
	if id == "" && (rep.HostKind == protocol.HostOllama || rep.HostKind == protocol.HostOpenAI) {
		id = name
	}
	switch {
	case id == "":
		return "", "", "Load it once so the farm learns its id."
	case !pipeline.MachineModelPattern.MatchString(id):
		return "", "", "Its id has characters a worker does not accept."
	}
	return endpoint, id, ""
}

func llmCan(rep protocol.LLMReportRequest) dto.LLMCan {
	c := protocol.LLMCaps(rep.HostKind)
	return dto.LLMCan{Installed: c.Installed, Load: c.Load, Unload: c.Unload, Memory: c.Memory, Context: c.Load && rep.CanContext}
}

// llmNode loads a registered node (a pending token row is not a node).
func (a *App) llmNode(w http.ResponseWriter, r *http.Request) (store.LLMNode, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return store.LLMNode{}, false
	}
	n, err := a.St.Q().LLMNodeByID(r.Context(), id)
	if err != nil || n.UsedAt == nil {
		if err == nil || errors.Is(err, store.ErrNotFound) {
			httpx.Err(w, dto.ErrNotFound, "That LLM node does not exist (it may have been removed).", nil)
		} else {
			httpx.FromError(w, err)
		}
		return store.LLMNode{}, false
	}
	return n, true
}

func (a *App) listLLMNodes(w http.ResponseWriter, r *http.Request) {
	ns, err := a.St.Q().ListLLMNodes(r.Context())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	out, err := a.llmNodes(r.Context(), ns, a.F.Now())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (a *App) getLLMNode(w http.ResponseWriter, r *http.Request) {
	if n, ok := a.llmNode(w, r); ok {
		a.respondLLMNode(w, r, n, http.StatusOK)
	}
}

func (a *App) respondLLMNode(w http.ResponseWriter, r *http.Request, n store.LLMNode, status int) {
	out, err := a.llmNodeOne(r.Context(), n, a.F.Now())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, status, out)
}

// putLLMModels replaces the machine's model list (the models pipelines may use on it).
func (a *App) putLLMModels(w http.ResponseWriter, r *http.Request) {
	n, ok := a.llmNode(w, r)
	if !ok {
		return
	}
	var req dto.LLMModelsInput
	if !httpx.Read(w, r, &req, 64<<10) {
		return
	}
	bad := func(msg string) {
		httpx.Err(w, dto.ErrInvalid, msg, map[string]string{"models": msg})
	}
	if len(req.Models) > dto.MaxLLMModels {
		bad(fmt.Sprintf("A machine can list at most %d models.", dto.MaxLLMModels))
		return
	}
	list := make([]string, 0, len(req.Models))
	for _, m := range req.Models {
		m = strings.TrimSpace(m)
		switch {
		case !pipeline.MachineModelPattern.MatchString(m):
			bad(fmt.Sprintf("'%s' is not a valid model name. Use letters, digits and . _ : / @ + - (at most 128 characters).", m))
			return
		case slices.Contains(list, m):
			bad(fmt.Sprintf("'%s' is listed twice.", m))
			return
		}
		list = append(list, m)
	}
	if err := a.St.Q().SetLLMModelsKeeping(r.Context(), n.ID, list, store.ParseLLMReport(n.Report).ModelNames(nil)); err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(llmapi.EventLLMNode, dto.HintLLMNode{ID: n.ID})
	fresh, err := a.St.Q().LLMNodeByID(r.Context(), n.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.respondLLMNode(w, r, fresh, http.StatusOK)
}

// putLLMModelContext saves the context length pipelines ask for when the farm loads
// one model of the machine's list (null: the model server's own choice).
func (a *App) putLLMModelContext(w http.ResponseWriter, r *http.Request) {
	n, ok := a.llmNode(w, r)
	if !ok {
		return
	}
	var req dto.LLMModelContextInput
	if !httpx.Read(w, r, &req, 4<<10) {
		return
	}
	req.Model = strings.TrimSpace(req.Model)
	if !store.ParseLLMReport(n.Report).HasModel(req.Model, store.ParseLLMModels(n.Models)) {
		msg := "That model is not one of this machine's models."
		httpx.Err(w, dto.ErrInvalid, msg, map[string]string{"model": msg})
		return
	}
	c := 0
	if req.Context != nil {
		if c = *req.Context; c < dto.MinLLMContext || c > dto.MaxLLMContext {
			msg := fmt.Sprintf("Use a context of %d to %d tokens, or the server's choice.", dto.MinLLMContext, dto.MaxLLMContext)
			httpx.Err(w, dto.ErrInvalid, msg, map[string]string{"context": msg})
			return
		}
	}
	if err := a.St.Q().SetLLMModelContext(r.Context(), n.ID, req.Model, c); err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(llmapi.EventLLMNode, dto.HintLLMNode{ID: n.ID})
	fresh, err := a.St.Q().LLMNodeByID(r.Context(), n.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.respondLLMNode(w, r, fresh, http.StatusOK)
}

// releaseLLMNode lets go of the task's hold on the machine.
func (a *App) releaseLLMNode(w http.ResponseWriter, r *http.Request) {
	n, ok := a.llmNode(w, r)
	if !ok {
		return
	}
	if err := a.F.ReleaseMachine(r.Context(), n.ID); err != nil {
		httpx.FromError(w, err)
		return
	}
	fresh, err := a.St.Q().LLMNodeByID(r.Context(), n.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.respondLLMNode(w, r, fresh, http.StatusOK)
}

func (a *App) patchLLMNode(w http.ResponseWriter, r *http.Request) {
	n, ok := a.llmNode(w, r)
	if !ok {
		return
	}
	var req dto.LLMNodePatch
	if !httpx.Read(w, r, &req, 4<<10) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > protocol.LLMNameMaxBytes || !utf8.ValidString(name) {
		msg := fmt.Sprintf("Use a name of 1 to %d bytes.", protocol.LLMNameMaxBytes)
		httpx.Err(w, dto.ErrInvalid, msg, map[string]string{"name": msg})
		return
	}
	if err := a.St.Q().RenameLLMNode(r.Context(), n.ID, name); err != nil {
		var held *store.HeldError
		switch {
		case errors.As(err, &held):
			msg := fmt.Sprintf("%s is in use by task #%d. Release it first.", n.Name, held.TaskID)
			httpx.JSON(w, http.StatusConflict, dto.ErrorBody{Error: dto.ErrLLMInUse, Message: msg, Fields: map[string]string{"name": msg}})
		case errors.Is(err, store.ErrDuplicate):
			msg := "Another LLM node already has that name."
			httpx.Err(w, dto.ErrInvalid, msg, map[string]string{"name": msg})
		default:
			httpx.FromError(w, err)
		}
		return
	}
	a.Hub.Publish(llmapi.EventLLMNode, dto.HintLLMNode{ID: n.ID})
	a.getLLMNode(w, r)
}

// removeLLMNode deletes a pending token row or revokes a node (its key stops working).
func (a *App) removeLLMNode(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := a.St.Q().RemoveLLMNode(r.Context(), id, a.F.Now()); err != nil {
		httpx.FromError(w, err)
		return
	}
	a.Hub.Publish(llmapi.EventLLMNode, dto.HintLLMNode{ID: id})
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) createLLMToken(w http.ResponseWriter, r *http.Request) {
	tok := crypt.Token(protocol.LLMTokenPrefix)
	now := a.F.Now()
	row, err := a.St.Q().CreateLLMToken(r.Context(), crypt.Hash(tok), now, now.Add(tokenLife))
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, dto.LLMTokenCreated{
		ID: row.ID, Token: tok, ExpiresAt: utc(now.Add(tokenLife)),
		Command:   fmt.Sprintf("& ([scriptblock]::Create((irm %s%s))) -Token %s", a.Cfg.PublicURL, protocol.PathInstallLLM, tok),
		CommandSh: fmt.Sprintf("curl -fsSL %s%s | sh -s -- --token %s", a.Cfg.PublicURL, protocol.PathInstallLLMSh, tok),
	})
}

func (a *App) getLLMToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	n, err := a.St.Q().LLMNodeByID(r.Context(), id)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	out := dto.LLMTokenStatus{Status: dto.TokenWaiting}
	switch {
	case n.UsedAt != nil:
		out.Status = dto.TokenUsed
		out.Node = &dto.LLMRef{ID: n.ID, Name: n.Name}
	case n.TokenExpiresAt == nil || !a.F.Now().Before(*n.TokenExpiresAt):
		out.Status = dto.TokenExpired
	}
	httpx.JSON(w, http.StatusOK, out)
}

// shellWord reports whether s can be pasted into a shell as one plain word: only
// letters, digits and . _ : / @ + - , and it does not start with "-". A model id
// or an address that is anything else gets no ready command.
func shellWord(s string) bool {
	if s == "" || len(s) > protocol.MaxLLMString || s[0] == '-' {
		return false
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.ContainsRune("._:/@+-", c):
		default:
			return false
		}
	}
	return true
}

// profileSlug makes the part of a profile name ("local-<slug>") from a model id:
// lowercase letters and digits, runs of anything else become one "-". The whole
// name must match ^[a-z][a-z0-9_-]{0,31}$, so the slug is at most 26 bytes; a
// longer one is cut and ends with a short hash of the id so two long ids differ.
func profileSlug(id string) string {
	var b strings.Builder
	dash := true
	for _, c := range strings.ToLower(id) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			b.WriteRune(c)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	const max = 26
	if slug == "" {
		return hashSlug("model", id, max)
	}
	if len(slug) > max {
		return hashSlug(slug, id, max)
	}
	return slug
}

// hashSlug is base cut to leave room for "-" and 5 hex digits of the id's hash.
func hashSlug(base, id string, max int) string {
	h := sha256.Sum256([]byte(id))
	keep := max - 6
	if len(base) < keep {
		keep = len(base)
	}
	return strings.TrimRight(base[:keep], "-") + "-" + hex.EncodeToString(h[:])[:5]
}

// localSlugs gives every loaded model its profile slug; two models whose slugs
// come out equal get the hash form, so the names on one worker never clash.
func localSlugs(loaded []protocol.LLMLoaded) []string {
	out := make([]string, len(loaded))
	count := map[string]int{}
	for i, m := range loaded {
		out[i] = profileSlug(m.APIModelID)
		count[out[i]]++
	}
	for i, m := range loaded {
		if count[out[i]] > 1 {
			out[i] = hashSlug(out[i], m.APIModelID, 26)
		}
	}
	return out
}

// localModelCommand is the command for a worker machine whose local profile uses
// exactly this model of the node's share. "" when the model has no id on the
// share, or the id or the address is not a plain shell word.
func localModelCommand(shareURL, apiModelID, slug string) string {
	url := strings.TrimRight(shareURL, "/")
	if apiModelID == "" || !shellWord(apiModelID) || !shellWord(url) {
		return ""
	}
	return "farm-node setup --local-url " + url + " --local-harness opencode --local-model " + apiModelID + " --local-name local-" + slug
}

// loadLLMModel asks the node to load an installed model: 202 with the node, whose
// command is the new pending one.
func (a *App) loadLLMModel(w http.ResponseWriter, r *http.Request) {
	var req dto.LLMLoadRequest
	a.llmCommand(w, r, protocol.LLMCommandLoad, &req, func() (string, bool, int) { return req.Model, req.Keep, req.Context })
}

// unloadLLMModel asks the node to unload one loaded model.
func (a *App) unloadLLMModel(w http.ResponseWriter, r *http.Request) {
	var req dto.LLMUnloadRequest
	a.llmCommand(w, r, protocol.LLMCommandUnload, &req, func() (string, bool, int) { return req.Model, false, 0 })
}

func (a *App) llmCommand(w http.ResponseWriter, r *http.Request, kind string, req any, get func() (string, bool, int)) {
	n, ok := a.llmNode(w, r)
	if !ok {
		return
	}
	if !httpx.Read(w, r, req, 4<<10) {
		return
	}
	model, keep, ctxLen := get()
	model = strings.TrimSpace(model)
	if model == "" || len(model) > protocol.MaxLLMString {
		msg := "Choose a model to load."
		if kind == protocol.LLMCommandUnload {
			msg = "Choose a model to unload."
		}
		httpx.Err(w, dto.ErrInvalid, msg, map[string]string{"model": msg})
		return
	}
	// a model server that cannot do it has no such thing in the dashboard: refuse
	// (before the first report the kind is not known: the usual checks decide)
	if kindOf := store.ParseLLMReport(n.Report).HostKind; kindOf != "" {
		caps := protocol.LLMCaps(kindOf)
		if kind == protocol.LLMCommandLoad && !caps.Load || kind == protocol.LLMCommandUnload && !caps.Unload {
			msg := hostName(kindOf) + " on that machine cannot load or unload models from here. Do it in the server's own app."
			httpx.Err(w, dto.ErrInvalid, msg, nil)
			return
		}
	}
	if ctxLen < 0 || ctxLen > 0 && (ctxLen < dto.MinLLMContext || ctxLen > dto.MaxLLMContext) {
		msg := fmt.Sprintf("Use a context of %d to %d tokens, or the server's choice.", dto.MinLLMContext, dto.MaxLLMContext)
		httpx.Err(w, dto.ErrInvalid, msg, map[string]string{"context": msg})
		return
	}
	now := a.F.Now()
	if _, err := a.St.CreateLLMCommandCtx(r.Context(), n.ID, kind, model, keep, ctxLen, now); err != nil {
		var held *store.HeldError
		switch {
		case errors.As(err, &held):
			httpx.JSON(w, http.StatusConflict, dto.ErrorBody{Error: dto.ErrLLMInUse,
				Message: fmt.Sprintf("%s is in use by task #%d. Release it first.", n.Name, held.TaskID)})
		case errors.Is(err, store.ErrLLMOffline):
			httpx.JSON(w, http.StatusConflict, dto.ErrorBody{Error: dto.ErrLLMOffline, Message: "That machine is offline, so it cannot change its models now."})
		case errors.Is(err, store.ErrLLMBusy):
			httpx.JSON(w, http.StatusConflict, dto.ErrorBody{Error: dto.ErrLLMBusy, Message: "That machine is still working on the last request. Wait for it to finish."})
		case errors.Is(err, store.ErrLLMModel):
			httpx.JSON(w, http.StatusBadRequest, dto.ErrorBody{Error: dto.ErrModelNotInstalled, Message: "That model is not installed and ready on that machine.",
				Fields: map[string]string{"model": "Choose an installed model that is ready."}})
		case errors.Is(err, store.ErrLLMNoContext):
			msg := "That machine cannot apply a context length. Update farm-llm on it."
			httpx.Err(w, dto.ErrInvalid, msg, map[string]string{"context": msg})
		case errors.Is(err, store.ErrLLMNotLoaded):
			httpx.JSON(w, http.StatusBadRequest, dto.ErrorBody{Error: dto.ErrModelNotLoaded, Message: "That model is not loaded on that machine.",
				Fields: map[string]string{"model": "Choose a model that is loaded."}})
		default:
			httpx.FromError(w, err)
		}
		return
	}
	a.Hub.Publish(llmapi.EventLLMNode, dto.HintLLMNode{ID: n.ID})
	fresh, err := a.St.Q().LLMNodeByID(r.Context(), n.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.respondLLMNode(w, r, fresh, http.StatusAccepted)
}
