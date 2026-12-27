package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"agent-farm/internal/agents"
	"agent-farm/internal/api/dto"
	"agent-farm/internal/catalog"
	"agent-farm/internal/flow"
	"agent-farm/internal/httpx"
	"agent-farm/internal/pipeline"
	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
)

// memoryRoutes: memory, the facts, task summaries, repository file copies and
// suggestions of a project (round 2, spec 4.7 and 5.4).
func (a *App) memoryRoutes() []Route {
	return []Route{
		a.sessionRoute("GET /api/projects/{id}/memory", a.getMemory),
		a.sessionRoute("POST /api/projects/{id}/facts", a.addFact),
		a.sessionRoute("PUT /api/projects/{id}/facts/{fid}", a.putFact),
		a.sessionRoute("DELETE /api/projects/{id}/facts/{fid}", a.deleteFact),
		a.sessionRoute("DELETE /api/projects/{id}/summaries/{task}", a.deleteSummary),
		a.sessionRoute("DELETE /api/projects/{id}/files/{fid}", a.deleteFile),
		a.sessionRoute("GET /api/projects/{id}/proposals", a.listProposals),
		a.sessionRoute("POST /api/projects/{id}/proposals/import", a.importProposals),
		a.sessionRoute("POST /api/proposals/{id}/approve", a.approveProposal),
		a.sessionRoute("POST /api/proposals/{id}/reject", a.rejectProposal),
	}
}

// ---- helpers ----

// projectParam loads the project of the path (it must exist and not be archived).
func (a *App) projectParam(w http.ResponseWriter, r *http.Request) (store.Project, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return store.Project{}, false
	}
	p, err := a.St.Q().ProjectByID(r.Context(), id)
	if err != nil {
		httpx.FromError(w, err)
		return p, false
	}
	return p, true
}

func invalidField(field, msg string) error {
	return &flow.Error{Code: dto.ErrInvalid, Msg: msg, Fields: map[string]string{field: msg}}
}

func (a *App) refreshProject(id int64) { a.Hub.Publish(dto.EventProject, dto.HintProject{ID: id}) }

// hiddenRune is true for characters that can hide text from a reader or flip
// its direction: controls other than a line break and a tab, line and
// paragraph separators, bidirectional overrides, tag characters, variation
// selectors and blank letters.
func hiddenRune(r rune) bool {
	switch {
	case r == '\n' || r == '\t':
		return false
	case r == 0xFEFF || (r >= 0x2028 && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) || (r >= 0xE0000 && r <= 0xE007F):
		return true
	case flow.Invisible(r):
		return true
	}
	return unicode.IsControl(r)
}

// cleanFact checks the text of a fact written by a person (or an approved
// suggestion): 1 to 1000 characters, valid text, no hidden characters. It
// returns the trimmed text, or the message to show.
func cleanFact(body string) (string, string) {
	body = strings.TrimSpace(body)
	switch {
	case body == "":
		return "", "Write the fact."
	case !utf8.ValidString(body):
		return "", "Use plain text."
	case utf8.RuneCountInString(body) > dto.MaxFactChars:
		return "", "A fact has at most 1000 characters. Shorten it."
	case strings.IndexFunc(body, hiddenRune) >= 0:
		return "", "The text has characters that cannot be shown. Remove them."
	}
	return body, ""
}

// ---- memory ----

func (a *App) getMemory(w http.ResponseWriter, r *http.Request) {
	p, ok := a.projectParam(w, r)
	if !ok {
		return
	}
	ctx, q := r.Context(), a.St.Q()
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	factsOff := intParam(r, "facts_offset", 0, 0, 1<<30)
	tasksOff := intParam(r, "tasks_offset", 0, 0, 1<<30)
	facts, nf, err := q.SearchFacts(ctx, p.ID, query, dto.MemoryPageSize, factsOff)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	sums, ns, err := q.SearchSummaries(ctx, p.ID, query, dto.MemoryPageSize, tasksOff)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	files, err := q.ListProjectFiles(ctx, p.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	var ids []int64
	for _, f := range facts {
		if f.TaskID != nil {
			ids = append(ids, *f.TaskID)
		}
	}
	for _, s := range sums {
		ids = append(ids, s.TaskID)
	}
	for _, f := range files {
		if f.TaskID != nil {
			ids = append(ids, *f.TaskID)
		}
	}
	titles, err := q.TaskTitles(ctx, ids)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	ref := func(id *int64) *dto.TaskRef {
		if id == nil {
			return nil
		}
		if t, ok := titles[*id]; ok {
			return &dto.TaskRef{ID: *id, Title: t}
		}
		return nil
	}
	out := dto.Memory{Rules: p.Instructions, Facts: make([]dto.Fact, len(facts)), FactsTotal: nf,
		Summaries: make([]dto.SummaryEntry, len(sums)), SummariesTotal: ns, Files: make([]dto.MemoryFile, len(files))}
	for i, f := range facts {
		out.Facts[i] = dto.Fact{ID: f.ID, Body: f.Body, Task: ref(f.TaskID), CreatedAt: utc(f.CreatedAt), UpdatedAt: utc(f.UpdatedAt)}
	}
	for i, s := range sums {
		tr := dto.TaskRef{ID: s.TaskID, Title: titles[s.TaskID]}
		out.Summaries[i] = dto.SummaryEntry{Task: tr, Title: s.Title, Body: s.Body, InPrompts: s.InPrompts, CreatedAt: utc(s.CreatedAt)}
	}
	for i, f := range files {
		out.Files[i] = dto.MemoryFile{ID: f.ID, Path: f.Path, Body: f.Body, Task: ref(f.TaskID), UpdatedAt: utc(f.UpdatedAt)}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func factDTO(f store.Fact, task *dto.TaskRef) dto.Fact {
	return dto.Fact{ID: f.ID, Body: f.Body, Task: task, CreatedAt: utc(f.CreatedAt), UpdatedAt: utc(f.UpdatedAt)}
}

func (a *App) factTask(ctx context.Context, q store.Q, f store.Fact) *dto.TaskRef {
	if f.TaskID == nil {
		return nil
	}
	titles, err := q.TaskTitles(ctx, []int64{*f.TaskID})
	if err != nil {
		return nil
	}
	if t, ok := titles[*f.TaskID]; ok {
		return &dto.TaskRef{ID: *f.TaskID, Title: t}
	}
	return nil
}

func (a *App) addFact(w http.ResponseWriter, r *http.Request) {
	p, ok := a.projectParam(w, r)
	if !ok {
		return
	}
	var in dto.FactInput
	if !httpx.Read(w, r, &in, 16<<10) {
		return
	}
	body, msg := cleanFact(in.Body)
	if msg != "" {
		httpx.Err(w, dto.ErrInvalid, msg, map[string]string{"body": msg})
		return
	}
	f, err := a.St.Q().InsertFact(r.Context(), p.ID, body, nil, a.F.Now())
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.refreshProject(p.ID)
	httpx.JSON(w, http.StatusCreated, factDTO(f, nil))
}

func (a *App) putFact(w http.ResponseWriter, r *http.Request) {
	p, ok := a.projectParam(w, r)
	if !ok {
		return
	}
	fid, ok := pathID(w, r, "fid")
	if !ok {
		return
	}
	var in dto.FactInput
	if !httpx.Read(w, r, &in, 16<<10) {
		return
	}
	body, msg := cleanFact(in.Body)
	if msg != "" {
		httpx.Err(w, dto.ErrInvalid, msg, map[string]string{"body": msg})
		return
	}
	ctx, q := r.Context(), a.St.Q()
	f, err := q.UpdateFactBody(ctx, p.ID, fid, body, a.F.Now())
	if errors.Is(err, store.ErrNotFound) {
		httpx.Err(w, dto.ErrNotFound, "That fact does not exist (any more).", nil)
		return
	}
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.refreshProject(p.ID)
	httpx.JSON(w, http.StatusOK, factDTO(f, a.factTask(ctx, q, f)))
}

func (a *App) deleteFact(w http.ResponseWriter, r *http.Request) {
	a.deleteItem(w, r, "fid", "That fact does not exist (any more).", func(ctx context.Context, q store.Q, pid, id int64) (bool, error) {
		return q.DeleteFact(ctx, pid, id)
	})
}

func (a *App) deleteSummary(w http.ResponseWriter, r *http.Request) {
	a.deleteItem(w, r, "task", "That task has no summary in the memory.", func(ctx context.Context, q store.Q, pid, id int64) (bool, error) {
		return q.HideSummary(ctx, pid, id)
	})
}

func (a *App) deleteFile(w http.ResponseWriter, r *http.Request) {
	a.deleteItem(w, r, "fid", "That file does not exist (any more).", func(ctx context.Context, q store.Q, pid, id int64) (bool, error) {
		return q.DeleteProjectFile(ctx, pid, id)
	})
}

func (a *App) deleteItem(w http.ResponseWriter, r *http.Request, param, notFound string, del func(context.Context, store.Q, int64, int64) (bool, error)) {
	p, ok := a.projectParam(w, r)
	if !ok {
		return
	}
	id, ok := pathID(w, r, param)
	if !ok {
		return
	}
	found, err := del(r.Context(), a.St.Q(), p.ID, id)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	if !found {
		httpx.Err(w, dto.ErrNotFound, notFound, nil)
		return
	}
	a.refreshProject(p.ID)
	w.WriteHeader(http.StatusNoContent)
}

// ---- suggestions: reading ----

// proposalDTOs turns suggestions into their dashboard shape: the task, the fact
// a suggestion corrects, and for an open one the current text it would replace.
func (a *App) proposalDTOs(ctx context.Context, q store.Q, list []store.Proposal) ([]dto.Proposal, error) {
	ids := make([]int64, 0, len(list))
	for _, p := range list {
		ids = append(ids, p.TaskID)
	}
	titles, err := q.TaskTitles(ctx, ids)
	if err != nil {
		return nil, err
	}
	projects := map[int64]store.Project{}
	out := make([]dto.Proposal, 0, len(list))
	for _, p := range list {
		d := dto.Proposal{ID: p.ID, Kind: p.Kind, Name: p.Name, Body: p.Body, Path: p.Path, Note: p.Note, Status: p.Status,
			Task: dto.TaskRef{ID: p.TaskID, Title: titles[p.TaskID]}, CreatedAt: utc(p.CreatedAt)}
		if len(p.Meta) > 0 {
			_ = json.Unmarshal(p.Meta, &d.Meta)
		}
		if p.UpdatesID != nil {
			if f, err := q.FactByID(ctx, p.ProjectID, *p.UpdatesID); err == nil {
				d.Updates = &dto.ProposalUpdates{ID: f.ID, Body: f.Body}
			} else if !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
		}
		if p.Status == dto.ProposalProposed {
			switch p.Kind {
			case protocol.ProposalSkill:
				if s, err := q.SkillByName(ctx, p.ProjectID, p.Name); err == nil {
					d.Replaces = s.Body
				} else if !errors.Is(err, store.ErrNotFound) {
					return nil, err
				}
			case protocol.ProposalAgent:
				// what approving would replace: the helper of this name that is in use now,
				// whether it is the project's, the farm's or a built-in one
				pid := p.ProjectID
				rows, err := q.AgentRows(ctx, &pid)
				if err != nil {
					return nil, err
				}
				if ag, ok := agents.Find(agents.Resolve(rows, nil), p.Name); ok && ag.Kind == agents.KindHelper {
					d.Replaces = ag.Instructions
				}
			case protocol.ProposalSetupScript:
				if _, ok := projects[p.ProjectID]; !ok {
					pr, err := q.ProjectByID(ctx, p.ProjectID)
					if err != nil && !errors.Is(err, store.ErrNotFound) {
						return nil, err
					}
					projects[p.ProjectID] = pr
				}
				d.Replaces = projects[p.ProjectID].SetupScript
			case protocol.ProposalRepoRules:
				if f, err := q.ProjectFileByPath(ctx, p.ProjectID, p.Path); err == nil {
					d.Replaces = f.Body
				} else if !errors.Is(err, store.ErrNotFound) {
					return nil, err
				}
			}
		}
		out = append(out, d)
	}
	return out, nil
}

func (a *App) listProposals(w http.ResponseWriter, r *http.Request) {
	p, ok := a.projectParam(w, r)
	if !ok {
		return
	}
	ctx, q := r.Context(), a.St.Q()
	list, err := q.OpenProposals(ctx, p.ID)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	out, err := a.proposalDTOs(ctx, q, list)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

// ---- suggestions: deciding ----

const staleProposal = "This suggestion was replaced by a newer one."

// readOptional decodes a JSON body that may be empty.
func readOptional(w http.ResponseWriter, r *http.Request, v any, max int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, max)
	err := json.NewDecoder(r.Body).Decode(v)
	if err == nil || errors.Is(err, io.EOF) {
		return true
	}
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		httpx.Err(w, dto.ErrTooLarge, "The request is too large.", nil)
		return false
	}
	httpx.Err(w, dto.ErrInvalid, "The request body is not valid JSON for this call.", nil)
	return false
}

// decide runs fn on the locked suggestion inside one transaction and marks it
// decided. fn returns an error to leave it open (the transaction rolls back).
func (a *App) decide(ctx context.Context, id int64, status string, fn func(q store.Q, p store.Proposal) error) (store.Proposal, error) {
	var out store.Proposal
	err := a.St.FlowTx(ctx, func(q store.Q) error {
		p, err := q.ProposalForUpdate(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return &flow.Error{Code: dto.ErrNotFound, Msg: staleProposal}
		}
		if err != nil {
			return err
		}
		if _, err := q.ProjectByID(ctx, p.ProjectID); err != nil {
			return err // archived: not found
		}
		if p.Status != dto.ProposalProposed {
			return &flow.Error{Code: dto.ErrAlreadyDecided, Msg: "Someone already decided this suggestion. Reload the list."}
		}
		if fn != nil {
			if err := fn(q, p); err != nil {
				return err
			}
		}
		ok, err := q.DecideProposal(ctx, id, status, a.F.Now())
		if err != nil {
			return err
		}
		if !ok {
			return &flow.Error{Code: dto.ErrAlreadyDecided, Msg: "Someone already decided this suggestion. Reload the list."}
		}
		p.Status = status
		out = p
		return nil
	})
	return out, err
}

func (a *App) proposalAnswer(w http.ResponseWriter, ctx context.Context, p store.Proposal) {
	list, err := a.proposalDTOs(ctx, a.St.Q(), []store.Proposal{p})
	if err != nil || len(list) != 1 {
		httpx.FromError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list[0])
}

func (a *App) approveProposal(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var in dto.ProposalApprove
	if !readOptional(w, r, &in, 512<<10) {
		return
	}
	p, err := a.approve1(r.Context(), id, in)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.refreshProject(p.ProjectID)
	a.proposalAnswer(w, r.Context(), p)
}

func (a *App) rejectProposal(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	p, err := a.decide(r.Context(), id, dto.ProposalRejected, nil)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	a.refreshProject(p.ProjectID)
	a.proposalAnswer(w, r.Context(), p)
}

// approve1 approves one suggestion: it applies the suggestion with the same
// checks as the normal edit forms and marks it approved, in one transaction
// with the row locked. An error leaves it open.
func (a *App) approve1(ctx context.Context, id int64, in dto.ProposalApprove) (store.Proposal, error) {
	return a.decide(ctx, id, dto.ProposalApproved, func(q store.Q, p store.Proposal) error {
		t, err := q.TaskByID(ctx, p.TaskID)
		if err != nil {
			return err
		}
		// a suggestion is saved only once its task is done or waits for approval (amendment 14)
		if t.Status != dto.TaskCompleted && !(t.Status == dto.TaskNeedsHuman && deref(t.HumanReason) == dto.HumanApproval) {
			return &flow.Error{Code: dto.ErrWrongState, Msg: "This suggestion can be saved when its task has finished or is waiting for your approval."}
		}
		return a.applyProposal(ctx, q, p, in)
	})
}

// applyProposal is what approving does for each kind (spec 5.4 "Deciding").
func (a *App) applyProposal(ctx context.Context, q store.Q, p store.Proposal, in dto.ProposalApprove) error {
	now := a.F.Now()
	body := p.Body
	if in.Body != nil {
		body = *in.Body
	}
	edited := in.Body != nil && strings.TrimSpace(*in.Body) != strings.TrimSpace(p.Body)
	name := p.Name
	if in.Name != nil {
		name = strings.TrimSpace(*in.Name)
	}
	taskID := p.TaskID
	switch p.Kind {
	case protocol.ProposalFact:
		text, msg := cleanFact(body)
		if msg != "" {
			return invalidField("body", msg)
		}
		if p.UpdatesID != nil {
			_, err := q.UpdateFactFromTask(ctx, p.ProjectID, *p.UpdatesID, text, taskID, now)
			if err == nil {
				return nil
			}
			if !errors.Is(err, store.ErrNotFound) {
				return err
			}
			// the fact it would correct was deleted: save it as a new one
		}
		// the same fact may have been saved after this was suggested (two tasks suggested it): never save it
		// twice. All facts are compared, not the best match only. A merely similar fact is another fact:
		// the user was shown a new one, so another is never replaced.
		if f, err := q.FactWithText(ctx, p.ProjectID, text); err != nil {
			return err
		} else if f != nil {
			return nil
		}
		_, err := q.InsertFact(ctx, p.ProjectID, text, &taskID, now)
		return err

	case protocol.ProposalRules:
		text := strings.TrimSpace(body)
		if text == "" {
			return invalidField("body", "Write the rules text.")
		}
		if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
			return invalidField("body", "Use plain text.")
		}
		proj, err := q.ProjectByID(ctx, p.ProjectID)
		if err != nil {
			return err
		}
		next := text
		if strings.TrimSpace(proj.Instructions) != "" {
			next = strings.TrimRight(proj.Instructions, " \n\t") + "\n\n" + text
		}
		if len(next) > 20000 {
			return invalidField("body", "With this text the project rules would be longer than 20000 characters. Shorten the text, or the rules on the Memory tab.")
		}
		proj.Instructions = next
		return q.UpdateProject(ctx, proj)

	case protocol.ProposalSetupScript:
		text := strings.TrimSpace(body)
		switch {
		case text == "":
			return invalidField("body", "Write the setup script.")
		case len(text) > 32<<10:
			return invalidField("body", "The setup script is too long (at most 32 KB).")
		case !utf8.ValidString(text) || strings.ContainsRune(text, 0):
			return invalidField("body", "Use plain text.")
		}
		proj, err := q.ProjectByID(ctx, p.ProjectID)
		if err != nil {
			return err
		}
		proj.SetupScript = text
		return q.UpdateProject(ctx, proj)

	case protocol.ProposalRepoRules:
		// a read-only copy of a repository file: what the worker read is saved as it is
		text := strings.TrimSpace(p.Body)
		if !flow.AllowedImportPath(p.Path) || text == "" {
			return invalidField("body", "This is not a file that can be copied into the memory.")
		}
		_, err := q.UpsertProjectFile(ctx, p.ProjectID, p.Path, text, &taskID, now)
		return err

	case protocol.ProposalSkill:
		return a.applySkill(ctx, q, p, name, body, edited)

	case protocol.ProposalAgent:
		return a.applyAgent(ctx, q, p, name, body, edited)
	}
	return invalidField("kind", "This kind of suggestion is not known.")
}

func (a *App) applySkill(ctx context.Context, q store.Q, p store.Proposal, name, body string, edited bool) error {
	text := strings.TrimSpace(body)
	switch {
	case !pipeline.SkillNamePattern.MatchString(name):
		return invalidField("name", "Use a skill name of lowercase letters, digits and dashes, starting with a letter, like style-guide.")
	case text == "":
		return invalidField("body", "Write the skill text.")
	case len(text) > dto.MaxSkillBytes:
		return invalidField("body", "The skill is too long (at most 64 KB).")
	case !utf8.ValidString(text) || strings.ContainsRune(text, 0):
		return invalidField("body", "Use plain text.")
	}
	if _, err := q.SkillByName(ctx, p.ProjectID, name); errors.Is(err, store.ErrNotFound) {
		n, err := q.CountSkills(ctx, p.ProjectID)
		if err != nil {
			return err
		}
		if n >= dto.MaxSkillsPerProject {
			return invalidField("name", "A project can have at most 50 skills. Delete one first.")
		}
	} else if err != nil {
		return err
	}
	w := store.SkillWrite{ProjectID: p.ProjectID, Name: name, Description: skillDescription(text), Body: text}
	taskID := p.TaskID
	w.SourceTaskID = &taskID
	// an imported skill that was not edited is a copy of a repository file: it stays
	// where agents find it and is not offered; one the agent wrote is offered to every step
	src := ""
	if p.Path != "" && !edited && name == p.Name {
		src = p.Path
	}
	w.SourcePath = &src
	if p.Path == "" {
		yes := true
		w.Offer = &yes
	}
	_, err := q.SaveSkill(ctx, w, a.F.Now())
	return err
}

func (a *App) applyAgent(ctx context.Context, q store.Q, p store.Proposal, name, body string, edited bool) error {
	if !agents.ValidName(name) {
		return invalidField("name", agentNameHelp)
	}
	var meta dto.ProposalMeta
	if len(p.Meta) > 0 {
		_ = json.Unmarshal(p.Meta, &meta)
	}
	in := dto.AgentInput{Title: meta.Title, Description: meta.Description, Model: meta.Model, Effort: meta.Effort, Tools: meta.Tools,
		Instructions: strings.TrimSpace(body)}
	if p.Path != "" {
		// an imported helper file: its front matter holds the description, model, effort
		// and tools; only the file counts, not what the agent wrote beside it (spec 7.4)
		fm, rest := flow.FrontMatter(body)
		in = dto.AgentInput{Title: meta.Title, Instructions: rest, Description: meta.Description, Tools: flow.FileTools(fm)}
		if edited { // else it is what the card shows: the file's own, on one line and cut to the limit
			in.Description = strings.Join(strings.Fields(fm["description"]), " ")
		}
		if m := fm["model"]; pipeline.ModelPattern.MatchString(m) && m != "inherit" {
			in.Model = m
		}
		if e := fm["effort"]; slices.Contains(pipeline.Efforts, e) && catalog.ValidEffort(in.Model, e) {
			in.Effort = e
		}
	}
	in.Description = firstNonEmpty(in.Description, firstLine(p.Note, agents.MaxDescriptionChars))
	if catalog.HarnessOf(in.Model) == protocol.HarnessCodex {
		// a suggestion has one model; one of Codex belongs in its own field
		in.CodexModel, in.CodexEffort, in.Model, in.Effort = in.Model, in.Effort, "", ""
	}
	pid := p.ProjectID
	rows, list, err := resolveAgents(ctx, q, &pid)
	if err != nil {
		return err
	}
	if have, ok := agents.Find(list, name); ok && have.Kind != agents.KindHelper {
		return invalidField("name", "The name "+name+" belongs to a component. Choose another name for this helper.")
	}
	e, f := agentFields(rows, &pid, name, in)
	if len(f) > 0 {
		for field, msg := range f {
			return invalidField(field, msg)
		}
	}
	row := e.row
	row.ProjectID = &pid
	taskID := p.TaskID
	row.SourceTaskID = &taskID
	if p.Path != "" && !edited && name == p.Name {
		row.SourcePath = p.Path // an unchanged import stays a readable copy: it is not sent to the agent
	}
	if _, err := q.AgentByName(ctx, &pid, name); errors.Is(err, store.ErrNotFound) {
		if !agents.IsBuiltin(name) && addedCount(rows, &pid) >= agents.MaxAddedPerScope {
			return invalidField("name", "A project can have at most 50 helpers. Delete one first.")
		}
	} else if err != nil {
		return err
	}
	_, err = q.UpsertAgent(ctx, row, a.F.Now())
	return err
}

// importProposals approves unchanged imports together (amendment 15): only
// repo_rules and skill suggestions that name a file. Each is its own
// transaction, so one that fails stays open and the others still go through.
func (a *App) importProposals(w http.ResponseWriter, r *http.Request) {
	proj, ok := a.projectParam(w, r)
	if !ok {
		return
	}
	var in dto.ProposalImport
	if !httpx.Read(w, r, &in, 64<<10) {
		return
	}
	const maxImport = 200
	if len(in.IDs) == 0 || len(in.IDs) > maxImport {
		httpx.Err(w, dto.ErrInvalid, "Choose between 1 and 200 files to import.", map[string]string{"ids": "Choose the files to import."})
		return
	}
	ctx, q := r.Context(), a.St.Q()
	seen := map[int64]bool{}
	skipped := map[int64]string{}
	var ids []int64
	for _, id := range in.IDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		p, err := q.ProposalByID(ctx, id)
		if err != nil || p.ProjectID != proj.ID {
			httpx.Err(w, dto.ErrInvalid, "One of these items is not a suggestion of this project. Reload the list.", map[string]string{"ids": "Unknown suggestion."})
			return
		}
		if (p.Kind != protocol.ProposalRepoRules && p.Kind != protocol.ProposalSkill) || p.Path == "" {
			httpx.Err(w, dto.ErrInvalid, "Only unchanged copies of repository files can be imported together. Approve the other items one by one.", map[string]string{"ids": "Not an import."})
			return
		}
		ids = append(ids, id)
		skip := ""
		if p.Kind == protocol.ProposalSkill {
			// a skill the user wrote in the farm is never replaced by a group import
			if s, err := q.SkillByName(ctx, proj.ID, p.Name); err == nil && s.SourcePath == "" {
				skip = "This would replace a skill you wrote. Open it and approve it on its own to see the difference."
			} else if err != nil && !errors.Is(err, store.ErrNotFound) {
				httpx.FromError(w, err)
				return
			}
		}
		if skip != "" {
			skipped[id] = skip
		}
	}
	out := dto.ProposalImportResult{Approved: []dto.Proposal{}, Failed: []dto.ProposalFailure{}}
	var done []store.Proposal
	for _, id := range ids {
		if msg, no := skipped[id]; no {
			out.Failed = append(out.Failed, dto.ProposalFailure{ID: id, Message: msg})
			continue
		}
		p, err := a.approve1(ctx, id, dto.ProposalApprove{})
		if err != nil {
			var fe *flow.Error
			msg := "This item could not be imported."
			switch {
			case errors.As(err, &fe):
				msg = fe.Msg
			case errors.Is(err, store.ErrNotFound):
			default:
				httpx.FromError(w, err)
				return
			}
			out.Failed = append(out.Failed, dto.ProposalFailure{ID: id, Message: msg})
			continue
		}
		done = append(done, p)
	}
	list, err := a.proposalDTOs(ctx, q, done)
	if err != nil {
		httpx.FromError(w, err)
		return
	}
	out.Approved = append(out.Approved, list...)
	if len(done) > 0 {
		a.refreshProject(proj.ID)
	}
	httpx.JSON(w, http.StatusOK, out)
}
