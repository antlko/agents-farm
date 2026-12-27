package flow_test

import (
	"testing"

	"agent-farm/internal/flow"
	"agent-farm/internal/testkit"
)

// Spec 3.7: a task created before round 1 stores steps without the new fields.
func TestSpecOfNormalisesOldPipelineJSON(t *testing.T) {
	k := testkit.New(t)
	p, r := k.Project("shop", nil)
	task := k.Task(p, r, k.DefaultSpec(), nil)
	old := `{"name":"Default","on_node_lost":"ask","steps":[{"id":"code","type":"agent","name":"Code","profile":"claude","prompt":"","run":"","slots":1,"needs":[],"secrets":[],"on_fail":null}]}`
	_, err := k.Pool.Exec(k.Ctx, `UPDATE tasks SET pipeline=$2::jsonb WHERE id=$1`, task.ID, old)
	k.Must(err)
	spec, err := flow.SpecOf(k.Reload(task.ID))
	k.Must(err)
	st := spec.Steps[0]
	if st.Skills == nil || st.Subagents == nil || st.Needs == nil || st.Secrets == nil || st.Name != "Code" {
		t.Fatalf("slices must never be nil: %+v", st)
	}
}
