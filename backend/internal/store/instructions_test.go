package store_test

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

func TestInstructionsLifecycle(t *testing.T) {
	k := testkit.New(t)
	q := k.St.Q()
	w := k.Worker("w", 2, nil)
	now := k.Clock.Now()
	add := store.InstructionRec{WorkerID: w.ID, Kind: "add_local", Name: "local-a", Endpoint: "http://h:1", Model: "a", Machine: "pc", ModelName: "a"}
	first, err := q.AddInstruction(k.Ctx, add, now)
	k.Must(err)
	// pending -> sent on the first take, again on the next, until a result
	for i := 0; i < 2; i++ {
		got, err := q.TakeInstructions(k.Ctx, w.ID, now)
		k.Must(err)
		if len(got) != 1 || got[0].ID != first.ID || got[0].State != store.InstrSent {
			t.Fatalf("take %d: %+v", i, got)
		}
	}
	// a newer request for the same profile replaces the open one
	second, err := q.AddInstruction(k.Ctx, add, now)
	k.Must(err)
	if old, _ := q.InstructionByID(k.Ctx, first.ID); old.State != store.InstrCanceled {
		t.Fatalf("%+v", old)
	}
	// a result of another worker, or a bad state, changes nothing
	k.Must(q.FinishInstruction(k.Ctx, w.ID+99, second.ID, "done", "", now))
	k.Must(q.FinishInstruction(k.Ctx, w.ID, second.ID, "bogus", "", now))
	if got, _ := q.InstructionByID(k.Ctx, second.ID); !got.Open() {
		t.Fatalf("%+v", got)
	}
	k.Must(q.FinishInstruction(k.Ctx, w.ID, second.ID, "done", "", now))
	added, err := q.AddedLocals(k.Ctx)
	k.Must(err)
	if len(added) != 1 || added[0].Name != "local-a" || added[0].Machine != "pc" {
		t.Fatalf("%+v", added)
	}
	// a finished remove undoes it
	rm, err := q.AddInstruction(k.Ctx, store.InstructionRec{WorkerID: w.ID, Kind: "remove_local", Name: "local-a"}, now)
	k.Must(err)
	k.Must(q.FinishInstruction(k.Ctx, w.ID, rm.ID, "done", "", now))
	if added, _ = q.AddedLocals(k.Ctx); len(added) != 0 {
		t.Fatalf("%+v", added)
	}
	// a sent instruction without a result fails after a while
	lost, err := q.AddInstruction(k.Ctx, store.InstructionRec{WorkerID: w.ID, Kind: "remove_local", Name: "local-b"}, now)
	k.Must(err)
	_, err = q.TakeInstructions(k.Ctx, w.ID, now)
	k.Must(err)
	_, err = q.TakeInstructions(k.Ctx, w.ID, now.Add(time.Duration(store.InstructionLostS+1)*time.Second))
	k.Must(err)
	if got, _ := q.InstructionByID(k.Ctx, lost.ID); got.State != store.InstrFailed || got.Message == "" {
		t.Fatalf("%+v", got)
	}
}

func TestInstructionTextsAreCleanedAndALateDoneStillCounts(t *testing.T) {
	k := testkit.New(t)
	q := k.St.Q()
	w := k.Worker("w", 2, nil)
	now := k.Clock.Now()
	in, err := q.AddInstruction(k.Ctx, store.InstructionRec{WorkerID: w.ID, Kind: "add_local", Name: "local-a"}, now)
	k.Must(err)
	_, err = q.TakeInstructions(k.Ctx, w.ID, now)
	k.Must(err)
	// a long text of two-byte letters with a NUL and a broken byte: the database must accept it
	bad := strings.Repeat("é", 400) + "\x00x\xff"
	k.Must(q.FinishInstruction(k.Ctx, w.ID, in.ID, "failed", bad, now))
	got, _ := q.InstructionByID(k.Ctx, in.ID)
	if got.State != "failed" || !utf8.ValidString(got.Message) || strings.ContainsRune(got.Message, 0) || len([]rune(got.Message)) > 500 {
		t.Fatalf("%q", got.Message)
	}
	// silence fails a sent request; a done that arrives later is believed
	late, err := q.AddInstruction(k.Ctx, store.InstructionRec{WorkerID: w.ID, Kind: "add_local", Name: "local-b"}, now)
	k.Must(err)
	_, _ = q.TakeInstructions(k.Ctx, w.ID, now)
	_, _ = q.TakeInstructions(k.Ctx, w.ID, now.Add(time.Duration(store.InstructionLostS+1)*time.Second))
	if g, _ := q.InstructionByID(k.Ctx, late.ID); g.State != "failed" {
		t.Fatalf("%+v", g)
	}
	k.Must(q.FinishInstruction(k.Ctx, w.ID, late.ID, "done", "", now))
	if g, _ := q.InstructionByID(k.Ctx, late.ID); g.State != "done" {
		t.Fatalf("a late success is lost: %+v", g)
	}
	// only a request that was not given yet can be cancelled
	sent, err := q.AddInstruction(k.Ctx, store.InstructionRec{WorkerID: w.ID, Kind: "add_local", Name: "local-c"}, now)
	k.Must(err)
	_, _ = q.TakeInstructions(k.Ctx, w.ID, now)
	if ok, _ := q.CancelInstruction(k.Ctx, w.ID, sent.ID, now); ok {
		t.Fatal("a request the worker has was reported cancelled")
	}
}

// Adding or removing a name by hand must not wipe the context saved for a model the machine itself lists.
func TestSavedContextsOfTheMachinesOwnModelsSurviveChangesOfTheList(t *testing.T) {
	k := testkit.New(t)
	q := k.St.Q()
	n := llmNode(t, k, "pc")
	k.Must(q.SetLLMModels(k.Ctx, n.ID, []string{"typed", "a"}))
	k.Must(q.SetLLMModelContext(k.Ctx, n.ID, "a", 32768))
	k.Must(q.SetLLMModelContext(k.Ctx, n.ID, "typed", 8192))
	// the machine lists "a" and "b"; "typed" leaves the saved names
	k.Must(q.SetLLMModelsKeeping(k.Ctx, n.ID, []string{"b"}, []string{"a", "b"}))
	got, _ := q.LLMNodeByID(k.Ctx, n.ID)
	ctxs := store.ParseLLMModelContexts(got.ModelContexts)
	if ctxs["a"] != 32768 {
		t.Errorf("the context of a model the machine lists was wiped: %v", ctxs)
	}
	if _, ok := ctxs["typed"]; ok {
		t.Errorf("the context of a removed name stays: %v", ctxs)
	}
}
