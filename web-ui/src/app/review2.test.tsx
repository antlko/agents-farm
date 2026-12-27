import { render, screen } from '@testing-library/react'
import { Tracker } from '../components/Tracker'
import type { PipelineStep, Project, TaskDetail } from '../api/types'
import { TaskActions } from '../components/TaskActions'
import { TaskSidePanel } from '../components/TaskSidePanel'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'

function step(over: Record<string, unknown>) {
  return { id: 1, key: 'code', name: 'Code', type: 'agent', status: 'pending', runs: [], loops_used: 0, phase: null, ...over }
}

describe('Tracker in a fix loop', () => {
  it('shows a step that failed and will run again with its round, not "Not started"', () => {
    const task = {
      status: 'queued',
      repository: { provider: 'github' },
      pipeline: { steps: [{ id: 'tests', on_fail: { max: 3 } }] },
      pr_url: null,
      question: null,
      segments: ['running', 'pending'],
      steps: [
        step({ id: 1, key: 'code', name: 'Code', status: 'running', runs: [{ attempt: 2, status: 'running' }] }),
        step({ id: 2, key: 'tests', name: 'Tests', type: 'check', loops_used: 1, runs: [{ attempt: 1, status: 'rejected', duration_s: 3 }] }),
      ],
    } as unknown as TaskDetail
    render(<Tracker task={task} selected={null} onOpenLog={() => {}} onOpenResult={() => {}} />)
    expect(screen.getByText('Failed, runs again')).toBeInTheDocument()
    expect(screen.getByText('Round 2 of 4')).toBeInTheDocument()
    expect(screen.queryByText('Not started')).not.toBeInTheDocument()
  })
})

describe('Tracker after a fix loop sent the work back', () => {
  it('says "Runs again" for earlier steps even when loops_used is 0', () => {
    const task = {
      status: 'queued',
      repository: { provider: 'github' },
      pipeline: { steps: [] },
      pr_url: null,
      question: null,
      segments: ['pending', 'pending'],
      steps: [
        step({ id: 1, key: 'code', name: 'Code', runs: [{ attempt: 1, status: 'passed', duration_s: 3 }] }),
        step({ id: 2, key: 'tests', name: 'Tests', type: 'check', runs: [{ attempt: 1, status: 'passed', duration_s: 3 }] }),
      ],
    } as unknown as TaskDetail
    render(<Tracker task={task} selected={null} onOpenLog={() => {}} onOpenResult={() => {}} />)
    expect(screen.getAllByText('Runs again')).toHaveLength(2)
    expect(screen.queryByText('Not started')).not.toBeInTheDocument()
  })
})

describe('Result tab while the agent waits for answers', () => {
  it('does not claim the agent wrote no report', async () => {
    const { ResultTab } = await import('../components/ResultTab')
    const task = {
      status: 'needs_human',
      question: 'Which db?',
      questions: [],
      actions: ['answer'],
      report: null,
      plan: null,
      steps: [{ id: 1, key: 'plan', name: 'Plan', type: 'plan', runs: [{ attempt: 1, status: 'question' }] }],
      artifacts: [],
      proposals: [],
      earlier_reports: [],
      additions: 0,
      deletions: 0,
      patch_sha256: null,
      tests_changed: false,
    } as unknown as TaskDetail
    render(<ResultTab task={task} />)
    expect(screen.queryByText('What was done')).not.toBeInTheDocument()
    expect(screen.queryByText('The agent did not write a report.')).not.toBeInTheDocument()
  })
})

describe('Tracker when the task is over', () => {
  it.each(['failed', 'completed'])('says "Did not run again" for a pending step that ran, task %s', (status) => {
    const task = {
      status,
      repository: { provider: 'github' },
      pipeline: { steps: [] },
      pr_url: null,
      question: null,
      segments: ['pending'],
      steps: [step({ id: 1, key: 'code', runs: [{ attempt: 1, status: 'passed', duration_s: 3 }] })],
    } as unknown as TaskDetail
    render(<Tracker task={task} selected={null} onOpenLog={() => {}} onOpenResult={() => {}} />)
    expect(screen.getByText('Did not run again')).toBeInTheDocument()
    expect(screen.queryByText(/Runs again|runs again/)).not.toBeInTheDocument()
    expect(screen.getByText('1')).toBeInTheDocument()
  })
})

describe('A GitLab task', () => {
  const task = (provider: string, over: Record<string, unknown> = {}) =>
    ({
      id: 1,
      status: 'completed',
      repository: { provider },
      pipeline: { steps: [] },
      pr_url: null,
      question: null,
      segments: ['passed'],
      steps: [step({ key: 'pr', name: 'Open PR', type: 'pull_request', runs: [{ attempt: 1, status: 'passed', duration_s: 7199 }] })],
      actions: [],
      approve_at: null,
      patch_sha256: 'x',
      ...over,
    }) as unknown as TaskDetail

  it('names the last step by the merge request it opens', () => {
    render(<Tracker task={task('gitlab', { pr_url: 'https://gitlab.example/a/-/merge_requests/1' })} selected={null} onOpenLog={() => {}} onOpenResult={() => {}} />)
    expect(screen.getByRole('link', { name: 'Open PR, Passed, 2 h. Opens the pull request' })).toBeInTheDocument()
  })
  it.each(['git', 'local'])('still says Push branch for %s', (provider) => {
    render(<Tracker task={task(provider)} selected={null} onOpenLog={() => {}} onOpenResult={() => {}} />)
    expect(screen.getByText('Push branch')).toBeInTheDocument()
  })
  it('counts down to creating the PR', () => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <TaskActions task={task('gitlab', { actions: ['undo_approve'], approve_at: new Date().toISOString() })} />
      </QueryClientProvider>,
    )
    expect(screen.getByRole('status')).toHaveTextContent('Creating PR in')
  })
})

describe('Secrets card of a new task', () => {
  it('lists the setup secrets on the steps that run the setup script', () => {
    const steps = [
      { id: 'plan', name: 'Plan', type: 'plan', secrets: [] },
      { id: 'code', name: 'Code', type: 'agent', secrets: ['API_KEY', 'DEPLOY_KEY'] },
      { id: 'tests', name: 'Tests', type: 'check', secrets: [] },
      { id: 'review', name: 'Review', type: 'reviewer', secrets: [] },
    ] as unknown as PipelineStep[]
    const project = { name: 'p', all_workers: true, worker_ids: [], setup_secrets: ['DEPLOY_KEY'] } as unknown as Project
    render(
      <QueryClientProvider client={new QueryClient()}><MemoryRouter>
        <TaskSidePanel description="x" hasRepo hasPipeline preview={undefined} loading={false} failed={false} problems={0} project={project} steps={steps} workersConnected={1} submitting={false} error={null} onSubmit={() => {}} />
      </MemoryRouter></QueryClientProvider>,
    )
    expect(screen.getAllByText(/ gets /).map((e) => e.textContent)).toEqual(['Code gets API_KEY, DEPLOY_KEY', 'Tests gets DEPLOY_KEY'])
  })
})

describe('New task: workers for the first step when the check cannot be made', () => {
  const project = { name: 'p', all_workers: true, worker_ids: [], setup_secrets: [] } as unknown as Project
  const show = (extra: { problems: number; failure?: string }) =>
    render(
      <QueryClientProvider client={new QueryClient()}><MemoryRouter>
        <TaskSidePanel description="x" hasRepo hasPipeline preview={undefined} loading={false} failed project={project} steps={[]} workersConnected={1} submitting={false} error={null} onSubmit={() => {}} {...extra} />
      </MemoryRouter></QueryClientProvider>,
    )
  it('asks to fix the pipeline when a step has an error, not "could not check"', () => {
    show({ problems: 1 })
    expect(screen.getByText('Fix the pipeline to see which workers can take it.')).toBeInTheDocument()
    expect(screen.queryByText('Could not check the workers.')).not.toBeInTheDocument()
  })
  it('keeps the real failure message for a real failure', () => {
    show({ problems: 0, failure: 'The server is not answering. Check that it is running.' })
    expect(screen.getAllByText(/The server is not answering/).length).toBeGreaterThan(0)
    expect(screen.queryByText('Fix the pipeline to see which workers can take it.')).not.toBeInTheDocument()
  })
})
