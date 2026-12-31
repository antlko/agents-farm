import { Link } from 'react-router'
import type { MachineRun, StepDetail, TaskDetail } from '../api/types'
import { useModels } from '../api/hooks'
import { modelLabel } from '../api/models'
import { Card, CardHeader, CopyCommand } from '../ui'
import { dateTime, duration, hours, plainMarkdown } from '../lib/format'
import { POLICY_LABEL, runWord } from '../lib/labels'
import { FoldedText } from './FoldedText'

/** What a switch of the model says: what was unloaded and what was loaded, or what is going on. */
function machineRunText(r: MachineRun): string {
  switch (r.status) {
    case 'running':
      return `Loading ${r.model}`
    case 'done':
      return r.replaced.length > 0 ? `Unloaded ${r.replaced.join(', ')}, loaded ${r.model}` : `Loaded ${r.model}`
    case 'failed':
      return `Failed: ${r.message || 'the machine gave no reason'}`
    default:
      return `Stopped: ${r.model} was not loaded`
  }
}

const runsOf = (s: StepDetail): MachineRun[] => s.machine_runs ?? []

export function TaskDetails({ task }: { task: TaskDetail }) {
  const models = useModels().data ?? []
  return (
    <div className="details">
      <Card>
        <CardHeader title="Task" />
        <dl className="kv">
          <dt>What to change</dt>
          <dd>{task.description ? <FoldedText text={task.description} /> : 'No description'}</dd>
          <dt>Done when</dt>
          <dd>{task.done_when ? <FoldedText text={task.done_when} /> : <span className="muted">Not set</span>}</dd>
          {task.retry_messages.length > 0 && (
            <>
              <dt>Added on retry</dt>
              <dd>
                <ul className="retry-messages">
                  {task.retry_messages.map((m, i) => (
                    <li key={i}>
                      <span className="sub">{dateTime(m.at)}</span>
                      <FoldedText text={m.text} lines={6} />
                    </li>
                  ))}
                </ul>
              </dd>
            </>
          )}
          <dt>Repository</dt>
          <dd>
            <code>{task.repository.url}</code> from <code>{task.repository.base_branch}</code>
          </dd>
          {task.branch && (
            <>
              <dt>Branch</dt>
              <dd>
                <CopyCommand command={task.branch} label="Copy branch name" />
              </dd>
            </>
          )}
          <dt>Pipeline</dt>
          <dd>{task.pipeline_name}</dd>
          <dt>Suggest facts</dt>
          <dd>{task.suggest_facts ? 'Yes' : 'No'}</dd>
          <dt>Worker</dt>
          <dd>{task.worker_pin ? `${task.worker_pin.name} (chosen)` : 'Any suitable worker'}</dd>
          <dt>If the worker disappears</dt>
          <dd>{POLICY_LABEL[task.on_node_lost]}</dd>
          <dt>Time limit</dt>
          <dd>
            {hours(task.time_limit_s)}, used {duration(task.run_time_s) || '0 s'} of run time
          </dd>
          {(task.tokens.input > 0 || task.tokens.output > 0) && (
            <>
              <dt>Tokens</dt>
              <dd>
                {task.tokens.input.toLocaleString()} in, {task.tokens.output.toLocaleString()} out
                {task.tokens.cost_usd > 0 && <div className="sub">about ${task.tokens.cost_usd.toFixed(2)} at API prices</div>}
              </dd>
            </>
          )}
        </dl>
      </Card>

      <Card>
        <CardHeader title="Runs" />
        {task.steps.every((s) => s.runs.length === 0 && runsOf(s).length === 0) ? (
          <p className="pad muted">Nothing has run yet.</p>
        ) : (
          <div className="table-scroll">
            <table className="table runs-table">
              <thead>
                <tr>
                  <th>Step</th>
                  <th>Attempt</th>
                  <th>Worker</th>
                  <th>Result</th>
                  <th>Time</th>
                </tr>
              </thead>
              <tbody>
                {task.steps.flatMap((s) =>
                  [...new Set([...runsOf(s).map((m) => m.attempt), ...s.runs.map((r) => r.attempt)])].sort((a, b) => a - b).flatMap((attempt) => [
                    ...runsOf(s)
                      .filter((m) => m.attempt === attempt)
                      .map((m, i) => (
                        <tr key={`${s.key}-${attempt}-machine-${i}`} className="machine-run">
                          <td>{s.name}: switch model</td>
                          <td data-label="Attempt">{attempt}</td>
                          <td data-label="Machine">{m.machine ? <Link to={`/llm-nodes/${m.machine.id}`}>{m.machine.name}</Link> : m.machine_name}</td>
                          <td data-label="Result">
                            <span className="strong">{machineRunText(m)}</span>
                          </td>
                          <td data-label="Time" className="muted">
                            {m.status === 'running' ? 'running' : m.duration_s != null ? duration(m.duration_s) : ''}
                          </td>
                        </tr>
                      )),
                    ...s.runs
                      .filter((r) => r.attempt === attempt)
                      .map((r) => (
                    <tr key={`${s.key}-${r.attempt}`}>
                      <td>
                        {s.name}
                        {s.component && s.component !== s.name && <div className="sub">{s.component}</div>}
                      </td>
                      <td data-label="Attempt">{r.attempt}</td>
                      <td data-label="Worker">{r.worker ? <Link to={`/workers/${r.worker.id}`}>{r.worker.name}</Link> : ''}</td>
                      <td data-label="Result">
                        <span className="strong">{runWord(s, r)}</span>
                        {r.reason_code && <span className="muted"> ({r.reason_code})</span>}
                        {r.message && <div className="sub">{r.message}</div>}
                        {r.review && r.review.remarks && (
                          <div className="sub">
                            {s.type === 'check' ? 'Tester' : 'Reviewer'} says {r.review.verdict === 'ok' ? 'ok' : 'changes needed'}: {plainMarkdown(r.review.remarks)}
                          </div>
                        )}
                        {r.model && (
                          <div className="sub">
                            Model: {modelLabel(models, r.model)}
                            {modelLabel(models, r.model) !== r.model && <span className="mono model-id"> {r.model}</span>}
                          </div>
                        )}
                        {r.question && <div className="sub">Question: {r.question}</div>}
                        {r.answer && <div className="sub">Your answer: {r.answer}</div>}
                      </td>
                      <td data-label="Time" className="muted">
                        {r.duration_s != null ? duration(r.duration_s) : 'running'}
                      </td>
                    </tr>
                      )),
                  ]),
                )}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <Card>
        <CardHeader title="Timeline" />
        {task.events.length === 0 ? (
          <p className="pad muted">No events yet.</p>
        ) : (
          <ol className="timeline">
            {[...task.events].reverse().map((e, i) => (
              <li key={i}>
                <span className="muted">{dateTime(e.at)}</span>
                <span>{e.text}</span>
              </li>
            ))}
          </ol>
        )}
      </Card>
    </div>
  )
}
