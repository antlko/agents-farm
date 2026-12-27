# Model machine in a pipeline

Built 2026-12-26 (replaces the earlier plan: there is no link between a worker profile and a machine). A step names a
model machine and a model; the farm loads the model and tells the worker where to find it. Nothing is typed on the worker.

## Use
```yaml
steps:
  - {id: research, type: plan, worker: laptop, machine: gpu-box, model: qwen3-30b, profile: opencode}
  - {id: code, type: agent, machine: gpu-box, model: qwen3-coder-30b}
```
- `machine` is the name of a model machine, `model` one of the machine's list, `profile` `opencode` (also when empty),
  `claude` or `codex`. No `subagents`. `effort` (empty or a level the machine's model lists, protocol revision 6) goes to the worker in `assignment.local.effort`. `worker` is any worker, or the task's choice when empty.
- Machine page, **Models**: one list of everything the machine has (loaded, installed and ready) and the names added by hand.
  Nothing has to be set up: a step may use any of them (`protocol.LLMReportRequest.ModelNames`; the task start and the claim
  accept the same names, and the id a loaded model has on the share). A name the machine does not have stays in the list
  when added by hand (state Not installed) and its step waits. On a plain OpenAI-compatible server the state is Not checked.
  Step settings show **Model runs on** only when a machine exists, with the loaded model chosen first, and **Model** as
  exactly this list. Each row can be given to a worker (**Install to worker**, docs/WORKER.md, One profile per model).
- Each name of the list can carry a **context** (tokens, or the server's choice): a step whose model is loaded with another context makes the farm load it again with the saved one before the step starts; see docs/WORKER.md, Model machine, Context length.
- The worker gets `assignment.local {endpoint, model, context, harness, effort}` (protocol revision 5; `effort` since 6). Without a profile it builds
  the temporary profile, sends the placeholder key and logs "Local model: X on URL".

## Which servers can switch
| Server | Load and unload | In a pipeline |
|---|---|---|
| Strata, Ollama | yes (farm-llm) | the farm loads the model before the step |
| LM Studio, llama.cpp, vLLM, Basalt (`openai`) | not from the farm | never a load command; the step waits "<machine> cannot switch models. Load X there by hand" |

## The task holds the machine
- Taken when the first step on a machine is about to be claimed: every machine of the pipeline, all or none, in id order.
- A step needs its model loaded and ready, with the share on. Not loaded and can load: a load command (replace, not alongside)
  and the step waits "Loading X on <machine>". A failed or expired load fails the step with the server's words and lets the machine go.
- Other tasks wait "<machine> is in use by task #N" (also on the machine page: In use by task #N, **Release**, and the list of
  waiting tasks in queue order; the Control room card says Free or In use). Manual load and unload give 409 while held.
- Let go when the task ends, waits for approval (taken again after), on **Release**, or after 30 minutes with no step of the
  task running. A `goto` loop keeps it and only switches the model. An offline machine or a lost worker keeps it.
- Not enforced: the model port is open to anyone on the network. Real blocking would need a proxy in farm-llm with a key per task.

## Waiting reasons
`machine_offline`, `machine_busy`, `model_loading`, `model_unavailable` (not installed, not in the list, cannot switch, sharing
is off: "Turn on Share with other devices in Strata", needs a key). A step with its own worker shows "This step runs on W" for other workers.

## Tests
Two tasks race; opposite order; `goto` switches back; release on approval, cancel, failure, idle and button; failed load;
a revision-4 worker is refused; `openai` cannot switch; the step's worker wins over the task's; the worker builds env and
files for claude, codex and opencode and builds a missing OpenCode image (`backend/internal/node/runner/machine_test.go`);
e2e scenario 30.
