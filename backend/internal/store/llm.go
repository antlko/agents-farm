package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"agent-farm/internal/protocol"
)

// LLM nodes. The table llm_nodes holds one row
// per registration token: pending until the node registers (used_at NULL, no
// name), then a node. Removing a node revokes it (the name is freed); removing a
// pending token deletes the row.
//
// Command state machine (one command at a time per node, kept in
// llm_nodes.command; protocol.LLMCmd*; the kind is load or unload):
//
//	pending  created by CreateLLMCommand; not yet given to the node
//	running  given in the answer of a report (set in the same transaction, so a
//	         command is given at most once)
//	done     the node's next report says so
//	failed   the node says so, or: pending not given within
//	         protocol.LLMCommandExpireS ("The machine did not pick it up in time."),
//	         or running and the next report does not mention it ("The machine did
//	         not confirm the command."), or running longer than
//	         protocol.LLMCommandMaxRunS ("The machine did not finish in time.")
//
// done and failed are final. A new command is allowed once the old one is final.

// Sentinel errors of CreateLLMCommand, mapped by the API to dto.ErrLLM* codes.
var (
	ErrLLMOffline = errors.New("llm node is offline")
	ErrLLMBusy    = errors.New("llm node has an active command")
	ErrLLMModel   = errors.New("model is not installed and ready")
	// ErrLLMNotLoaded: an unload names a model that is not in the last report's loaded list.
	ErrLLMNotLoaded = errors.New("model is not loaded")
	// ErrLLMNoContext: a load asks for a context length, and the machine's program does
	// not say it can apply one (an older farm-llm), or the context is out of range.
	ErrLLMNoContext = errors.New("the machine cannot apply a context length")
)

// HeldError is returned by CreateLLMCommand for a node that a task holds: the
// farm loads and unloads it by itself meanwhile.
type HeldError struct{ TaskID int64 }

func (e *HeldError) Error() string { return fmt.Sprintf("llm node is in use by task #%d", e.TaskID) }

// LLMNode is a row of llm_nodes.
type LLMNode struct {
	ID             int64      `db:"id"`
	CreatedAt      time.Time  `db:"created_at"`
	Name           string     `db:"name"`
	TokenHash      []byte     `db:"token_hash"`
	TokenExpiresAt *time.Time `db:"token_expires_at"`
	UsedAt         *time.Time `db:"used_at"`
	KeyHash        []byte     `db:"key_hash"`
	RevokedAt      *time.Time `db:"revoked_at"`
	LastSeenAt     *time.Time `db:"last_seen_at"`
	Info           []byte     `db:"info"`
	Report         []byte     `db:"report"`
	Command        []byte     `db:"command"`
	LastCommandID  int64      `db:"last_command_id"`
	// Models is the list pipelines may use on this machine (jsonb array of
	// names); the hold is the task whose pipeline has the machine now.
	Models        []byte     `db:"models"`
	HeldByTask    *int64     `db:"held_by_task"`
	HeldSince     *time.Time `db:"held_since"`
	HeldUsedAt    *time.Time `db:"held_used_at"`
	HeldCommandID *int64     `db:"held_command_id"`
	// ModelContexts is the context length (tokens) pipelines ask for per model name
	// (jsonb object); a name without a key is the model server's own choice.
	ModelContexts []byte `db:"model_contexts"`
}

// ParseLLMModelContexts decodes llm_nodes.model_contexts; never nil, and only values in range.
func ParseLLMModelContexts(b []byte) map[string]int {
	raw := map[string]int{}
	_ = json.Unmarshal(b, &raw)
	out := map[string]int{}
	for k, v := range raw {
		if v >= protocol.MinLLMContext && v <= protocol.MaxLLMContext {
			out[k] = v
		}
	}
	return out
}

// ParseLLMModels decodes llm_nodes.models; a column without content is an empty list (never nil).
func ParseLLMModels(b []byte) []string {
	out := []string{}
	_ = json.Unmarshal(b, &out)
	if out == nil {
		out = []string{}
	}
	return out
}

// LLMInfo is llm_nodes.info: what the node said when it registered.
type LLMInfo struct {
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Version string `json:"version"`
}

// LLMCommandRec is llm_nodes.command: the newest command. The zero value (ID 0)
// means the node never had one.
type LLMCommandRec struct {
	ID          int64      `json:"id"`
	Kind        string     `json:"kind"`
	Model       string     `json:"model"`
	Keep        bool       `json:"keep"`
	Context     int        `json:"context,omitempty"` // a load: the context length asked for (0: the server's own choice)
	State       string     `json:"state"`
	Message     string     `json:"message"`
	CreatedAt   time.Time  `json:"created_at"`
	DeliveredAt *time.Time `json:"delivered_at"`
	FinishedAt  *time.Time `json:"finished_at"`
}

// Active reports whether the command is pending or running.
func (c LLMCommandRec) Active() bool {
	return c.ID != 0 && (c.State == protocol.LLMCmdPending || c.State == protocol.LLMCmdRunning)
}

// At applies the time limits: a pending command older than LLMCommandExpireS or
// a running one older than LLMCommandMaxRunS (since delivery) is failed. It is
// a pure function, so the API shows the same state the store would write.
func (c LLMCommandRec) At(now time.Time) LLMCommandRec {
	switch {
	case c.ID == 0:
	case c.State == protocol.LLMCmdPending && now.Sub(c.CreatedAt) > protocol.LLMCommandExpireS*time.Second:
		c.fail(LLMNotPickedText, now)
	case c.State == protocol.LLMCmdRunning && c.DeliveredAt != nil && now.Sub(*c.DeliveredAt) > protocol.LLMCommandMaxRunS*time.Second:
		c.fail("The machine did not finish in time.", now)
	}
	return c
}

// LLMNotPickedText is the reason of a command the machine never took.
const LLMNotPickedText = "The machine did not pick it up in time."

// LLMSilentText is the reason of a running command whose machine stopped
// reporting. The command may in fact have worked: the machine's next report
// says (see LLMReport), so this is shown, not stored.
const LLMSilentText = "The machine stopped reporting, so the farm cannot tell whether it finished. If it did, this changes when the machine reports again."

// AtNode is At for a command of a node: a running command of a node that is
// offline (no report for protocol.LLMOfflineAfterS) is shown as failed with
// LLMSilentText, at once, without waiting for LLMCommandMaxRunS. Nothing is
// stored: when the node reports again, its own word on the command wins.
func (c LLMCommandRec) AtNode(n LLMNode, now time.Time) LLMCommandRec {
	c = c.At(now)
	if c.ID != 0 && c.State == protocol.LLMCmdRunning && !LLMOnline(n, now) {
		c.fail(LLMSilentText, now)
	}
	return c
}

func (c *LLMCommandRec) fail(msg string, now time.Time) {
	c.State, c.Message, c.FinishedAt = protocol.LLMCmdFailed, msg, &now
}

// ParseLLMInfo, ParseLLMReport and ParseLLMCommand decode the jsonb columns; a
// column that never had content gives the zero value (a report with host ""
// and empty lists).
func ParseLLMInfo(b []byte) LLMInfo {
	var i LLMInfo
	_ = json.Unmarshal(b, &i)
	return i
}

func ParseLLMReport(b []byte) protocol.LLMReportRequest {
	var r protocol.LLMReportRequest
	_ = json.Unmarshal(b, &r)
	return protocol.EnsureLLMReport(r)
}

func ParseLLMCommand(b []byte) LLMCommandRec {
	var c LLMCommandRec
	_ = json.Unmarshal(b, &c)
	return c
}

// LLMOnline is true when the node reported within protocol.LLMOfflineAfterS.
func LLMOnline(n LLMNode, now time.Time) bool {
	return n.LastSeenAt != nil && now.Sub(*n.LastSeenAt) <= protocol.LLMOfflineAfterS*time.Second
}

const llmLive = ` AND revoked_at IS NULL`

// CreateLLMToken adds a pending row for a registration token.
func (q Q) CreateLLMToken(ctx context.Context, hash []byte, now, expires time.Time) (LLMNode, error) {
	return one[LLMNode](ctx, q.db, `INSERT INTO llm_nodes (token_hash, created_at, token_expires_at) VALUES ($1,$2,$3) RETURNING `+cols[LLMNode](),
		hash, now, expires)
}

// LLMNodeByTokenHash finds the row of a token (used or not); ErrNotFound if unknown or removed.
func (q Q) LLMNodeByTokenHash(ctx context.Context, hash []byte) (LLMNode, error) {
	return one[LLMNode](ctx, q.db, `SELECT `+cols[LLMNode]()+` FROM llm_nodes WHERE token_hash=$1`+llmLive, hash)
}

// LLMNodeByID returns a pending row or a node; ErrNotFound if removed.
func (q Q) LLMNodeByID(ctx context.Context, id int64) (LLMNode, error) {
	return one[LLMNode](ctx, q.db, `SELECT `+cols[LLMNode]()+` FROM llm_nodes WHERE id=$1`+llmLive, id)
}

// LLMNodeByKeyHash authenticates a node key; removed nodes have no key.
func (q Q) LLMNodeByKeyHash(ctx context.Context, hash []byte) (LLMNode, error) {
	return one[LLMNode](ctx, q.db, `SELECT `+cols[LLMNode]()+` FROM llm_nodes WHERE key_hash=$1 AND used_at IS NOT NULL`+llmLive, hash)
}

// ListLLMNodes returns the registered nodes by name (never an empty nil slice).
func (q Q) ListLLMNodes(ctx context.Context) ([]LLMNode, error) {
	return many[LLMNode](ctx, q.db, `SELECT `+cols[LLMNode]()+` FROM llm_nodes WHERE used_at IS NOT NULL`+llmLive+` ORDER BY lower(name), id`)
}

// RegisterLLMNode turns a pending row into a node in one statement: it needs an
// unused, unexpired token. ErrNotFound if the row cannot be used any more
// (the caller tells used from expired from unknown with LLMNodeByTokenHash
// first); ErrDuplicate if the name is taken.
func (q Q) RegisterLLMNode(ctx context.Context, id int64, name string, keyHash, info []byte, now time.Time) (LLMNode, error) {
	return one[LLMNode](ctx, q.db, `UPDATE llm_nodes SET name=$2, key_hash=$3, info=$4, used_at=$5, last_seen_at=NULL
		WHERE id=$1 AND used_at IS NULL AND revoked_at IS NULL AND token_expires_at > $5 RETURNING `+cols[LLMNode](),
		id, name, keyHash, info, now)
}

// FreeLLMName returns name, or name-2, name-3, ... when a live node has it
// (registration never fails on a name, like a worker's).
func (q Q) FreeLLMName(ctx context.Context, name string) (string, error) {
	cand := name
	for i := 2; i < 1000; i++ {
		taken, err := scalar[bool](ctx, q.db, `SELECT EXISTS (SELECT 1 FROM llm_nodes WHERE name=$1 AND revoked_at IS NULL)`, cand)
		if err != nil {
			return "", err
		}
		if !taken {
			return cand, nil
		}
		cand = fmt.Sprintf("%s-%d", name, i)
	}
	return "", fmt.Errorf("too many LLM nodes named %s", name)
}

// RenameLLMNode changes the name of a registered node (ErrDuplicate, ErrNotFound,
// *HeldError while a task holds it: a pipeline names the machine, so the name
// cannot change under a running step).
func (q Q) RenameLLMNode(ctx context.Context, id int64, name string) error {
	n, err := exec(ctx, q.db, `UPDATE llm_nodes SET name=$2 WHERE id=$1 AND used_at IS NOT NULL AND held_by_task IS NULL`+llmLive, id, name)
	if err != nil || n > 0 {
		return err
	}
	cur, err := q.LLMNodeByID(ctx, id)
	if err != nil {
		return err
	}
	if cur.HeldByTask != nil {
		return &HeldError{TaskID: *cur.HeldByTask}
	}
	return ErrNotFound
}

// RemoveLLMNode deletes a pending row, or revokes a node: its key stops working
// and its name is freed (like RevokeWorker). ErrNotFound if already removed.
func (q Q) RemoveLLMNode(ctx context.Context, id int64, now time.Time) error {
	n, err := exec(ctx, q.db, `DELETE FROM llm_nodes WHERE id=$1 AND used_at IS NULL`, id)
	if err != nil || n == 1 {
		return err
	}
	n, err = exec(ctx, q.db, `UPDATE llm_nodes SET revoked_at=$2, key_hash=NULL, name = name || ' (removed #' || id || ')' WHERE id=$1`+llmLive, id, now)
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

func lockLLMNode(ctx context.Context, q Q, id int64) (LLMNode, error) {
	return one[LLMNode](ctx, q.db, `SELECT `+cols[LLMNode]()+` FROM llm_nodes WHERE id=$1 AND used_at IS NOT NULL`+llmLive+` FOR UPDATE`, id)
}

func saveLLMCommand(ctx context.Context, q Q, id int64, c LLMCommandRec) error {
	b, _ := json.Marshal(c)
	_, err := exec(ctx, q.db, `UPDATE llm_nodes SET command=$2 WHERE id=$1`, id, b)
	return err
}

// LLMReport stores a node's report, moves its command along (see the state
// machine above) and returns the command to give in the answer, or nil. One
// transaction holding the row lock, so a command is given at most once.
// The caller has validated the report (limits, finite numbers).
func (s *Store) LLMReport(ctx context.Context, id int64, rep protocol.LLMReportRequest, now time.Time) (*protocol.LLMCommand, error) {
	give, _, err := s.LLMReportTask(ctx, id, rep, now)
	return give, err
}

// LLMReportTask is LLMReport that also returns the task whose machine run this
// report ended (0: none), so the caller can tell the task's page.
func (s *Store) LLMReportTask(ctx context.Context, id int64, rep protocol.LLMReportRequest, now time.Time) (*protocol.LLMCommand, int64, error) {
	var give *protocol.LLMCommand
	var closed int64
	err := s.Tx(ctx, func(q Q) error {
		n, err := lockLLMNode(ctx, q, id)
		if err != nil {
			return err
		}
		cmd := ParseLLMCommand(n.Command)
		if cmd.State == protocol.LLMCmdRunning {
			// The node's own word that it finished wins over the time limit and over a
			// long silence: a machine that was silent for a while and then says "done"
			// did the work.
			if r := rep.Command; r != nil && r.ID == cmd.ID && (r.State == protocol.LLMCmdDone || r.State == protocol.LLMCmdFailed) {
				cmd.State, cmd.Message, cmd.FinishedAt = r.State, r.Message, &now
			}
		}
		cmd = cmd.At(now)
		if cmd.State == protocol.LLMCmdRunning {
			// the node holds it if it says so; a report without it means it was lost
			if r := rep.Command; r == nil || r.ID != cmd.ID {
				cmd.fail("The machine did not confirm the command.", now)
			}
		}
		if cmd.State == protocol.LLMCmdPending {
			cmd.State, cmd.DeliveredAt = protocol.LLMCmdRunning, &now
			give = &protocol.LLMCommand{ID: cmd.ID, Kind: cmd.Kind, Model: cmd.Model, Keep: cmd.Keep, Context: cmd.Context}
		}
		if cmd.ID != 0 {
			if err := saveLLMCommand(ctx, q, id, cmd); err != nil {
				return err
			}
			if cmd.State == protocol.LLMCmdDone || cmd.State == protocol.LLMCmdFailed {
				if closed, err = q.CloseMachineRunOfCommand(ctx, id, cmd.ID, cmd.State, cmd.Message, now); err != nil {
					return err
				}
			}
		}
		b, _ := json.Marshal(protocol.EnsureLLMReport(rep))
		_, err = exec(ctx, q.db, `UPDATE llm_nodes SET report=$2, last_seen_at=$3 WHERE id=$1`, id, b, now)
		return err
	})
	return give, closed, err
}

// CreateLLMCommand adds a pending command to a node (kind load or unload; keep
// matters for a load only). It fails with ErrNotFound (no such node),
// *HeldError (a task holds the node: the farm switches its models itself),
// ErrLLMOffline (no report for LLMOfflineAfterS), ErrLLMBusy (the newest command
// is pending or running; expiry is applied first), ErrLLMModel (a load: the model
// is not in the last report's installed list with Ready true) or ErrLLMNotLoaded
// (an unload: the model is not in the last report's loaded list). The check and
// the insert are one transaction under the row lock, so two clicks cannot both
// succeed.
func (s *Store) CreateLLMCommand(ctx context.Context, id int64, kind, model string, keep bool, now time.Time) (LLMCommandRec, error) {
	return s.CreateLLMCommandCtx(ctx, id, kind, model, keep, 0, now)
}

// CreateLLMCommandCtx is CreateLLMCommand for a load with a context length (0: the
// server's own choice). It also fails with ErrLLMNoContext.
func (s *Store) CreateLLMCommandCtx(ctx context.Context, id int64, kind, model string, keep bool, ctxLen int, now time.Time) (LLMCommandRec, error) {
	var out LLMCommandRec
	err := s.Tx(ctx, func(q Q) error {
		var err error
		out, err = q.IssueLLMCommandCtx(ctx, id, kind, model, keep, ctxLen, now, nil)
		return err
	})
	return out, err
}

// IssueLLMCommand is CreateLLMCommand inside a transaction the caller owns. byTask
// is the task that holds the node and asks for its own load: the hold does not
// refuse it, and the command's id is kept as the hold's command. nil = a person
// (refused with *HeldError while a task holds the node).
func (q Q) IssueLLMCommand(ctx context.Context, id int64, kind, model string, keep bool, now time.Time, byTask *int64) (LLMCommandRec, error) {
	return q.IssueLLMCommandCtx(ctx, id, kind, model, keep, 0, now, byTask)
}

// IssueLLMCommandCtx is IssueLLMCommand for a load with a context length (0: the
// server's own choice). A context is refused with ErrLLMNoContext when it is out of
// range, when the command is not a load, or when the node's last report does not say
// it can apply one: such a node would load the model and ignore the number.
func (q Q) IssueLLMCommandCtx(ctx context.Context, id int64, kind, model string, keep bool, ctxLen int, now time.Time, byTask *int64) (LLMCommandRec, error) {
	n, err := lockLLMNode(ctx, q, id)
	if err != nil {
		return LLMCommandRec{}, err
	}
	if n.HeldByTask != nil && (byTask == nil || *byTask != *n.HeldByTask) {
		return LLMCommandRec{}, &HeldError{TaskID: *n.HeldByTask}
	}
	if !LLMOnline(n, now) {
		return LLMCommandRec{}, ErrLLMOffline
	}
	if old := ParseLLMCommand(n.Command).At(now); old.Active() {
		return LLMCommandRec{}, ErrLLMBusy
	}
	rep := ParseLLMReport(n.Report)
	ok := false
	if ctxLen != 0 && (kind != protocol.LLMCommandLoad || !rep.CanContext || ctxLen < protocol.MinLLMContext || ctxLen > protocol.MaxLLMContext) {
		return LLMCommandRec{}, ErrLLMNoContext
	}
	if kind == protocol.LLMCommandUnload {
		keep = false
		for _, m := range rep.Loaded {
			ok = ok || m.Model == model
		}
		if !ok {
			return LLMCommandRec{}, ErrLLMNotLoaded
		}
	} else {
		for _, m := range rep.Installed {
			ok = ok || (m.Model == model && m.Ready)
		}
		if !ok {
			return LLMCommandRec{}, ErrLLMModel
		}
	}
	out := LLMCommandRec{ID: n.LastCommandID + 1, Kind: kind, Model: model, Keep: keep, Context: ctxLen, State: protocol.LLMCmdPending, CreatedAt: now}
	if err := saveLLMCommand(ctx, q, id, out); err != nil {
		return out, err
	}
	if _, err = exec(ctx, q.db, `UPDATE llm_nodes SET last_command_id=$2 WHERE id=$1`, id, out.ID); err != nil {
		return out, err
	}
	if byTask != nil {
		_, err = exec(ctx, q.db, `UPDATE llm_nodes SET held_command_id=$2 WHERE id=$1`, id, out.ID)
	}
	return out, err
}

// SetLLMModels stores the machine's model list (the caller has validated it).
func (q Q) SetLLMModels(ctx context.Context, id int64, models []string) error {
	return q.SetLLMModelsKeeping(ctx, id, models, nil)
}

// SetLLMModelsKeeping is SetLLMModels that also keeps the saved context of every name in
// keep (the models the machine itself lists: they stay in the list whatever is added by
// hand, so their context must not go when a name is added or removed).
func (q Q) SetLLMModelsKeeping(ctx context.Context, id int64, models, keep []string) error {
	b, _ := json.Marshal(models)
	// only the saved context of a name that WAS in the old list, is not in the new one and is not
	// listed by the machine goes (a machine whose server is closed reports nothing: the contexts of its
	// own models, which were never in the list, must survive that)
	n, err := exec(ctx, q.db, `UPDATE llm_nodes SET models=$2,
		model_contexts = COALESCE((SELECT jsonb_object_agg(k, v) FROM jsonb_each(model_contexts) AS e(k, v) WHERE k = ANY($3::text[]) OR NOT jsonb_exists(models, k)), '{}'::jsonb)
		WHERE id=$1 AND used_at IS NOT NULL`+llmLive, id, b, append(append([]string{}, models...), keep...))
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

// SetLLMModelContext saves the context length pipelines ask for when the farm loads
// a model on this machine; 0 removes it (the model server's own choice). The caller
// has validated the range and that the name is in the machine's list.
func (q Q) SetLLMModelContext(ctx context.Context, id int64, model string, ctxLen int) error {
	var sql string
	args := []any{id, model}
	if ctxLen == 0 {
		sql = `UPDATE llm_nodes SET model_contexts = model_contexts - $2::text WHERE id=$1 AND used_at IS NOT NULL` + llmLive
	} else {
		sql = `UPDATE llm_nodes SET model_contexts = jsonb_set(model_contexts, ARRAY[$2::text], to_jsonb($3::int)) WHERE id=$1 AND used_at IS NOT NULL` + llmLive
		args = append(args, ctxLen)
	}
	n, err := exec(ctx, q.db, sql, args...)
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

// LLMNodesByIDs returns live nodes in id order.
func (q Q) LLMNodesByIDs(ctx context.Context, ids []int64) ([]LLMNode, error) {
	return many[LLMNode](ctx, q.db, `SELECT `+cols[LLMNode]()+` FROM llm_nodes WHERE id = ANY($1) AND used_at IS NOT NULL`+llmLive+` ORDER BY id`, ids)
}

// HoldLLMNodes gives the task every node of ids, or none of them: it locks the
// rows one by one in id order (so two tasks that want the same nodes in any
// order cannot deadlock), reads them again under the locks, and sets the hold
// only when no node is held by another task. It returns the nodes as they are
// after the call and whether the task holds all of them. A node the task already
// holds keeps its hold as it is; a new hold has no command yet. Ids of nodes
// that are gone are skipped. Only the flow lock holder calls it.
func (q Q) HoldLLMNodes(ctx context.Context, task int64, ids []int64, now time.Time) (nodes []LLMNode, held bool, err error) {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	for _, id := range ids {
		n, err := lockLLMNode(ctx, q, id)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, false, err
		}
		nodes = append(nodes, n)
	}
	for _, n := range nodes {
		if n.HeldByTask != nil && *n.HeldByTask != task {
			return nodes, false, nil
		}
	}
	for i, n := range nodes {
		if n.HeldByTask != nil {
			continue
		}
		if _, err := exec(ctx, q.db, `UPDATE llm_nodes SET held_by_task=$2, held_since=$3, held_used_at=$3, held_command_id=NULL WHERE id=$1`, n.ID, task, now); err != nil {
			return nil, false, err
		}
		nodes[i].HeldByTask, nodes[i].HeldSince, nodes[i].HeldUsedAt, nodes[i].HeldCommandID = &task, &now, &now, nil
	}
	return nodes, true, nil
}

type idRow struct {
	ID int64 `db:"id"`
}

func idsOf(ctx context.Context, db DBTX, sql string, args ...any) ([]int64, error) {
	rows, err := many[idRow](ctx, db, sql, args...)
	out := make([]int64, len(rows))
	for i, r := range rows {
		out[i] = r.ID
	}
	return out, err
}

// ReleaseLLMTask lets go of every node the task holds and returns their ids.
func (q Q) ReleaseLLMTask(ctx context.Context, task int64) ([]int64, error) {
	return idsOf(ctx, q.db, `UPDATE llm_nodes SET held_by_task=NULL, held_since=NULL, held_used_at=NULL, held_command_id=NULL
		WHERE held_by_task=$1 RETURNING id`, task)
}

// ReleaseLLMTaskExcept lets go of the nodes the task holds that are not in keep.
func (q Q) ReleaseLLMTaskExcept(ctx context.Context, task int64, keep []int64) ([]int64, error) {
	if keep == nil {
		keep = []int64{}
	}
	return idsOf(ctx, q.db, `UPDATE llm_nodes SET held_by_task=NULL, held_since=NULL, held_used_at=NULL, held_command_id=NULL
		WHERE held_by_task=$1 AND NOT (id = ANY($2)) RETURNING id`, task, keep)
}

// ReleaseLLMNode lets go of one node (the Release button) and returns the task
// that held it (0 = it was free).
func (q Q) ReleaseLLMNode(ctx context.Context, id int64) (int64, error) {
	n, err := lockLLMNode(ctx, q, id)
	if err != nil {
		return 0, err
	}
	if n.HeldByTask == nil {
		return 0, nil
	}
	_, err = exec(ctx, q.db, `UPDATE llm_nodes SET held_by_task=NULL, held_since=NULL, held_used_at=NULL, held_command_id=NULL WHERE id=$1`, id)
	return *n.HeldByTask, err
}

// TouchLLMHold says the task's steps ran now (an assignment or a result): the idle clock restarts.
func (q Q) TouchLLMHold(ctx context.Context, task int64, now time.Time) error {
	_, err := exec(ctx, q.db, `UPDATE llm_nodes SET held_used_at=$2 WHERE held_by_task=$1`, task, now)
	return err
}

// ClearLLMHoldCommand forgets the load command of the task's hold: the step it
// was for has started, so a model that is gone later is loaded again instead of
// failing the task.
func (q Q) ClearLLMHoldCommand(ctx context.Context, task int64) error {
	_, err := exec(ctx, q.db, `UPDATE llm_nodes SET held_command_id=NULL WHERE held_by_task=$1 AND held_command_id IS NOT NULL`, task)
	return err
}

// ReleaseIdleLLM lets go of the nodes whose task has had no step running or lost
// since before `before` (held_used_at); a step lost for longer than that no longer counts and returns their ids.
func (q Q) ReleaseIdleLLM(ctx context.Context, before time.Time) ([]int64, error) {
	return idsOf(ctx, q.db, `UPDATE llm_nodes n SET held_by_task=NULL, held_since=NULL, held_used_at=NULL, held_command_id=NULL
		WHERE n.held_by_task IS NOT NULL AND n.held_used_at < $1
		AND NOT EXISTS (SELECT 1 FROM steps s WHERE s.task_id=n.held_by_task AND (s.status = 'running' OR (s.status = 'lost'
			AND EXISTS (SELECT 1 FROM step_runs r WHERE r.step_id=s.id AND r.attempt=s.attempt AND COALESCE(r.finished_at, $1) >= $1))))
		RETURNING n.id AS id`, before)
}

// LLMHeldTitles gives the title of each task in ids.
func (q Q) LLMHeldTitles(ctx context.Context, ids []int64) (map[int64]string, error) {
	type row struct {
		ID    int64  `db:"id"`
		Title string `db:"title"`
	}
	rows, err := many[row](ctx, q.db, `SELECT id, title FROM tasks WHERE id = ANY($1)`, ids)
	out := map[int64]string{}
	for _, r := range rows {
		out[r.ID] = r.Title
	}
	return out, err
}

// LLMNodeIDsByNames maps live node names to ids.
func (q Q) LLMNodeIDsByNames(ctx context.Context, names []string) (map[string]int64, error) {
	type row struct {
		ID   int64  `db:"id"`
		Name string `db:"name"`
	}
	rows, err := many[row](ctx, q.db, `SELECT id, name FROM llm_nodes WHERE name = ANY($1) AND used_at IS NOT NULL`+llmLive, names)
	out := map[string]int64{}
	for _, r := range rows {
		out[r.Name] = r.ID
	}
	return out, err
}
