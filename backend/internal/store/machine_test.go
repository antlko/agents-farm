package store_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"agent-farm/internal/protocol"
	"agent-farm/internal/store"
	"agent-farm/internal/testkit"
)

func TestModelListIsOrderedAndNeverNil(t *testing.T) {
	k := testkit.New(t)
	n := llmNode(t, k, "pc")
	if got := store.ParseLLMModels(n.Models); got == nil || len(got) != 0 {
		t.Fatalf("%#v", got)
	}
	k.Must(k.St.Q().SetLLMModels(k.Ctx, n.ID, []string{"b", "a"}))
	got, err := k.St.Q().LLMNodeByID(k.Ctx, n.ID)
	k.Must(err)
	if m := store.ParseLLMModels(got.Models); len(m) != 2 || m[0] != "b" || m[1] != "a" {
		t.Fatalf("%v", m)
	}
	if err := k.St.Q().SetLLMModels(k.Ctx, 9999, nil); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestHoldIsAllOrNoneAndRefusesManualCommands(t *testing.T) {
	k := testkit.New(t)
	q := k.St.Q()
	p, r := k.Project("shop", nil)
	one := k.Task(p, r, k.DefaultSpec(), nil)
	two := k.Task(p, r, k.DefaultSpec(), nil)
	a, b := llmNode(t, k, "a"), llmNode(t, k, "b")
	for _, n := range []store.LLMNode{a, b} {
		_, err := k.St.LLMReport(k.Ctx, n.ID, report("qwen"), k.Clock.Now())
		k.Must(err)
	}
	now := k.Clock.Now()
	hold := func(task store.Task, ids ...int64) ([]store.LLMNode, bool) {
		var nodes []store.LLMNode
		var ok bool
		k.Must(k.St.Tx(k.Ctx, func(q store.Q) error {
			var err error
			nodes, ok, err = q.HoldLLMNodes(k.Ctx, task.ID, ids, now)
			return err
		}))
		return nodes, ok
	}
	if _, ok := hold(one, b.ID, a.ID); !ok {
		t.Fatal("free machines are taken")
	}
	// a task that wants one of them and a free one gets neither
	c := llmNode(t, k, "c")
	nodes, ok := hold(two, c.ID, b.ID)
	if ok {
		t.Fatal("b is held by another task")
	}
	for _, n := range nodes {
		if n.Name == "c" && n.HeldByTask != nil {
			t.Fatal("all or none")
		}
	}
	if got, _ := q.LLMNodeByID(k.Ctx, c.ID); got.HeldByTask != nil {
		t.Fatal("c must stay free")
	}
	// taking again what the task holds is fine
	if _, ok := hold(one, a.ID, b.ID, c.ID); !ok {
		t.Fatal("the holder asks again")
	}
	// a person's command is refused while held; the holder's own is not
	var held *store.HeldError
	if _, err := k.St.CreateLLMCommand(k.Ctx, a.ID, protocol.LLMCommandLoad, "qwen", false, now); !errors.As(err, &held) || held.TaskID != one.ID {
		t.Fatalf("%v", err)
	}
	if _, err := k.St.CreateLLMCommand(k.Ctx, a.ID, protocol.LLMCommandUnload, "qwen", false, now); !errors.As(err, &held) {
		t.Fatalf("%v", err)
	}
	k.Must(k.St.Tx(k.Ctx, func(q store.Q) error {
		id := one.ID
		cmd, err := q.IssueLLMCommand(k.Ctx, a.ID, protocol.LLMCommandLoad, "qwen", false, now, &id)
		if err != nil {
			return err
		}
		got, err := q.LLMNodeByID(k.Ctx, a.ID)
		if err != nil {
			return err
		}
		if got.HeldCommandID == nil || *got.HeldCommandID != cmd.ID {
			t.Errorf("the hold keeps the command id: %v", got.HeldCommandID)
		}
		return nil
	}))
	// release by task
	ids, err := q.ReleaseLLMTask(k.Ctx, one.ID)
	k.Must(err)
	if len(ids) != 3 {
		t.Fatalf("%v", ids)
	}
	got, _ := q.LLMNodeByID(k.Ctx, a.ID)
	if got.HeldByTask != nil || got.HeldSince != nil || got.HeldUsedAt != nil || got.HeldCommandID != nil {
		t.Fatalf("%+v", got)
	}
}

func TestHoldRaceGivesTheMachinesToOneTask(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	a, b := llmNode(t, k, "a"), llmNode(t, k, "b")
	var tasks []store.Task
	for range 8 {
		tasks = append(tasks, k.Task(p, r, k.DefaultSpec(), nil))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	winners := 0
	for i, task := range tasks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids := []int64{a.ID, b.ID}
			if i%2 == 1 {
				ids = []int64{b.ID, a.ID} // the opposite order
			}
			err := k.St.Tx(k.Ctx, func(q store.Q) error {
				_, ok, err := q.HoldLLMNodes(k.Ctx, task.ID, ids, k.Clock.Now())
				if ok {
					mu.Lock()
					winners++
					mu.Unlock()
				}
				return err
			})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if winners != 1 {
		t.Fatalf("%d tasks hold the machines", winners)
	}
	ga, _ := k.St.Q().LLMNodeByID(k.Ctx, a.ID)
	gb, _ := k.St.Q().LLMNodeByID(k.Ctx, b.ID)
	if ga.HeldByTask == nil || gb.HeldByTask == nil || *ga.HeldByTask != *gb.HeldByTask {
		t.Fatalf("%v %v", ga.HeldByTask, gb.HeldByTask)
	}
}

func TestIdleReleaseSparesATaskWithAStepRunning(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	running := k.Task(p, r, k.DefaultSpec(), nil) // first in the queue: its step starts
	quiet := k.Task(p, r, k.DefaultSpec(), nil)
	a, b := llmNode(t, k, "a"), llmNode(t, k, "b")
	q := k.St.Q()
	now := k.Clock.Now()
	k.Must(k.St.Tx(k.Ctx, func(q store.Q) error {
		if _, _, err := q.HoldLLMNodes(k.Ctx, running.ID, []int64{a.ID}, now); err != nil {
			return err
		}
		_, _, err := q.HoldLLMNodes(k.Ctx, quiet.ID, []int64{b.ID}, now)
		return err
	}))
	if got := k.MustClaim(k.Worker("w", 2, nil)); got.TaskID != running.ID {
		t.Fatalf("task %d", got.TaskID)
	}
	ids, err := q.ReleaseIdleLLM(k.Ctx, now.Add(time.Hour).Add(-30*time.Minute))
	k.Must(err)
	if len(ids) != 1 || ids[0] != b.ID {
		t.Fatalf("only the node of the task with nothing running goes: %v", ids)
	}
	if got, _ := q.LLMNodeByID(k.Ctx, a.ID); got.HeldByTask == nil {
		t.Fatal("a running step keeps its machine")
	}
	// before the limit nothing is released
	if ids, _ := q.ReleaseIdleLLM(k.Ctx, now.Add(-time.Minute)); len(ids) != 0 {
		t.Fatalf("%v", ids)
	}
}
