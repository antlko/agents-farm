import { Check } from 'lucide-react'
import { Link } from 'react-router'
import { Button, Card, CardHeader, LinkButton } from '../ui'
import { useConnectWorker } from '../app/ConnectWorker'

export interface FirstRunState {
  workers: number
  projects: number
  tasks: number
}

/** Each step checks itself off from real data. Shown until all three are done. */
export function GettingStarted({ state }: { state: FirstRunState }) {
  const connect = useConnectWorker()
  const steps = [
    {
      done: state.workers > 0,
      title: 'Connect your first worker',
      text: 'A worker is a computer with Docker that runs the agents. You paste one command on it.',
      action: (
        <Button variant="primary" onClick={connect}>
          Connect worker
        </Button>
      ),
    },
    {
      done: state.projects > 0,
      title: 'Create a project',
      text: 'A project is one or more git repositories plus a setup script and notes for the agent.',
      action: (
        <LinkButton to="/projects/new" variant="primary">
          New project
        </LinkButton>
      ),
    },
    {
      done: state.tasks > 0,
      title: 'Start a task',
      text: 'Describe a change in plain words. An agent writes it and checks it, then you review the changes.',
      action: (
        <LinkButton to="/tasks/new" variant="primary">
          New task
        </LinkButton>
      ),
    },
  ]
  const current = steps.findIndex((s) => !s.done)
  return (
    <Card className="getting-started">
      <CardHeader title="Get started" note={`${steps.filter((s) => s.done).length} of 3 done`} />
      <ol className="checklist">
        {steps.map((s, i) => (
          <li key={s.title} className={s.done ? 'is-done' : i === current ? 'is-current' : 'is-later'}>
            <span className="check" aria-hidden="true">
              {s.done ? <Check size={14} /> : i + 1}
            </span>
            <div className="check-body">
              <p className="check-title">
                {s.title}
                {s.done && <span className="visually-hidden"> (done)</span>}
              </p>
              {!s.done && <p className="muted">{s.text}</p>}
              {i === current && <div className="check-action">{s.action}</div>}
            </div>
          </li>
        ))}
      </ol>
      {state.workers === 0 && (
        <p className="getting-started-foot muted">
          Questions about the worker program? Run <code>farm-node --help</code> on the worker machine, or open <Link to="/projects">Projects</Link> to prepare while you wait.
        </p>
      )}
    </Card>
  )
}
