// The larger data set of the mock API (`seed: 'demo'`, used by `npm run dev:mock`). All data is invented.
//
// Pipelines of 1 step (Research), 4 steps (Default), 10 and 40 steps, one with the user's own component, one with two
// approvals, one that pushes without asking and one without a pull request. A component and a helper of the user. A
// changed text and an outdated one. Project "payments" changed, switched off and added agents. A git account, for the
// comparison of farm files. Tasks that end with a report or a patch, wait for approval of a plan, or have earlier reports.
import type { MachineRun, Report, TaskDetail, WorkerProblem } from '../api/types'
import type { AgentValues } from './agentFile'
import { readPipeline } from './pipeline'
import { ARTIFACT_PNG } from './taskFixtures'
import type { MockServer } from './server'

const DEFAULT_2 = `name: Default 2
description: Tests first, then a review, your approval and a pull request.
on_node_lost: ask
steps:
  - id: code
    type: agent
    component: coder-2
    profile: claude
    subagents: [researcher, db-expert]
  - id: review
    type: reviewer
    profile: claude
    on_reject: {goto: code, max: 2}
  - id: approve
    type: approval
  - id: pr
    type: pull_request
`
const TEN = `name: Ten steps
description: Plan, code, script checks, a test in the browser, review, a fix after the approval, then a pull request.
on_node_lost: wait
steps:
  - id: plan
    type: plan
    profile: claude
    subagents: [researcher, adviser]
  - id: agree
    type: approval
    name: Agree on the plan
  - id: code
    type: agent
    component: coder-2
    profile: claude
    secrets: [STRIPE_TEST_KEY]
    skills: [go-style]
    subagents: [researcher, adviser]
  - id: lint
    type: check
    name: Lint
    run: make lint
    on_fail: {goto: code, max: 3}
  - id: test
    type: check
    # the whole suite needs a database, so it takes a bigger share of the worker
    run: |
      make db
      make test
    slots: 2
    on_fail: {goto: code, max: 3}
  - id: look
    type: check
    name: Look at the site
    profile: claude
    prompt: Open http://127.0.0.1:3000, sign in as test@example.com and pay with a test card.
    run: ./scripts/start.sh
    needs: [browser]
    blocking: false
  - id: review
    type: reviewer
    profile: claude
    prompt: Look at money and rounding first.
    on_reject: {goto: code, max: 2}
  - id: approve
    type: approval
  - id: docs
    type: agent
    name: Write the docs
    profile: claude
    model: claude-haiku-5-5
    effort: low
  - id: pr
    type: pull_request
`
const TWO_APPROVALS = `name: Plan and code
description: You approve the plan, then the code.
on_node_lost: ask
steps:
  - {id: plan, type: plan, profile: claude, subagents: [researcher, adviser]}
  - {id: agree, type: approval, name: Agree on the plan}
  - {id: code, type: agent, profile: claude, subagents: [researcher, adviser]}
  - {id: approve, type: approval}
  - {id: pr, type: pull_request}
`
const NO_APPROVAL = `name: Straight to a branch
description: Code, then a pull request. Nobody is asked.
on_node_lost: retry
steps:
  - {id: code, type: agent, profile: claude}
  - {id: pr, type: pull_request}
`
const NO_PUSH = `name: Code and test
description: Changes the code and runs a script. You download the patch.
on_node_lost: ask
steps:
  - {id: code, type: agent, profile: claude}
  - {id: test, type: check, on_fail: {goto: code, max: 3}, run: make test}
`
/** 40 steps, the most a pipeline may have: a plan, 12 parts of code, script and review, docs, an approval, a pull request */
function forty(): string {
  const parts = ['Schema', 'Store', 'API', 'Rules', 'Import', 'Export', 'Search', 'Pages', 'Forms', 'Emails', 'Jobs', 'Metrics']
  const lines = ['name: Forty steps', 'description: A large change in twelve parts, each with a script and a review.', 'on_node_lost: ask', 'steps:', '  - {id: plan, type: plan, profile: claude, subagents: [researcher, adviser]}']
  parts.forEach((part, i) => {
    const code = `code-${i + 1}`
    lines.push(
      `  - {id: ${code}, type: agent, name: ${part}, profile: claude}`,
      `  - {id: test-${i + 1}, type: check, name: Test ${part}, on_fail: {goto: ${code}, max: 3}, run: make test}`,
      `  - {id: review-${i + 1}, type: reviewer, name: Review ${part}, profile: claude, on_reject: {goto: ${code}, max: 2}}`,
    )
  })
  lines.push('  - {id: docs, type: agent, name: Docs, profile: claude}', '  - {id: approve, type: approval}', '  - {id: pr, type: pull_request}')
  return `${lines.join('\n')}\n`
}

const CODER_2: Partial<AgentValues> = {
  kind: 'component', step_type: 'agent', title: 'Coder 2.0', description: 'Writes the change with the tests first.', receives: ['rules', 'plan', 'reports'],
  instructions: 'You are the author of this change.\n- Write the failing test first. Then make it pass with the smallest change.\n- Run the checks of this project before you finish.\n- Leave only intended changes.',
}

const report = (step_key: string, title: string, body: string, details = ''): Report => ({ title, body, details, source: 'file', step_key, attempt: 1, at: '2026-12-22T14:32:00Z' })

export function seedDemo(s: MockServer): void {
  s.agents.set(null, 'coder-2', CODER_2)
  s.agents.set(null, 'db-expert', { kind: 'helper', title: 'DB expert', description: 'Questions about the schema and slow queries.', tools: ['Read', 'Grep', 'Glob'], instructions: 'Answer from the migrations and the queries. Name the file and line.' })
  s.agents.set(null, 'reviewer', { model: 'claude-opus-5-6' })

  const ids = Object.fromEntries([DEFAULT_2, TEN, forty(), TWO_APPROVALS, NO_APPROVAL, NO_PUSH].map((y, i) => [readPipeline(y).spec!.name, s.addPipeline(y, 6 + i).id]))

  // payments: its own model and text for the Coder, no Tester, an own helper; game: no Adviser
  s.agents.set(1, 'coder', { model: 'claude-opus-5-6', instructions: 'You are the author of this change.\n- Money is an integer number of cents. Never use a float.\n- Run make test before you finish.' })
  s.agents.set(1, 'coder-2', { receives: ['rules', 'memory', 'plan', 'reports'] })
  s.agents.set(1, 'ledger-expert', { kind: 'helper', title: 'Ledger expert', description: 'Knows how entries are booked.', instructions: 'Answer from internal/ledger and docs/ledger.md.' })
  s.agents.off.set(1, new Set(['tester', 'adviser']))
  s.agents.off.set(2, new Set(['adviser']))

  s.texts.changed.set('finish', s.texts.get('finish').replace('at most 80 words', 'at most 40 words, plain English'))
  // written for an earlier version of the farm: it lacks the field "updates"
  s.texts.changed.set('facts-format', 'Write the facts to /farm/out/facts.json as exactly this JSON:\n[{"text": "one or two sentences"}]')

  const [payments, game] = s.projects
  if (payments) {
    payments.instructions = 'Use tabs. Run make test before you finish.\nMoney is an integer number of cents.'
    payments.default_pipeline_id = ids['Default 2']!
    payments.skills = [{ name: 'go-style', description: 'How Go code is written in this project', updated_at: s.startedAt.toISOString(), offer: true, source_path: '', source_task: null }]
    s.skillBodies.set('1/go-style', { ...payments.skills[0]!, body: '---\nname: go-style\ndescription: How Go code is written in this project\n---\nUse tabs. Wrap errors with %w.' })
  }
  if (game) {
    game.default_pipeline_id = 3 // Plan first: the farm files of the mock leave it out, so removing it is blocked
    game.secrets = [{ name: 'DEPLOY_TOKEN', updated_at: s.startedAt.toISOString() }, { name: 'STAGING_PASSWORD', updated_at: s.startedAt.toISOString() }]
  }

  s.gitAccounts.push({ id: 501, provider: 'github', base_url: 'https://github.com', name: 'acme', username: 'acme-bot', checked_at: s.startedAt.toISOString(), check_error: '', repositories: 0 })
  s.gitRepos.set(501, ['farm', 'farm-same', 'farm-errors', 'payments'].map((n) => ({ full_name: `acme/${n}`, owner: 'acme', url: `https://github.com/acme/${n}`, default_branch: 'main', private: true, can_push: n === 'payments' })))

  s.workers.push({ ...s.workers[0]!, id: 6, name: 'old-nas', status: 'idle', status_text: 'Ready for a task', slots_used: 0, running: [], node_version: '0.3.0', profiles: s.workers[0]!.profiles.map((p) => (p.limits ? { ...p, limits: { ...p.limits, extra: null, windows: p.limits.windows.filter((w) => w.kind === 'session').map((w) => ({ ...w, percent: null })) } } : p)), outdated: true, update_command: 'curl -fsSL https://farm.example.ts.net/install.sh | sh', outdated_text: 'An update is available. Until then this worker does not run steps with special file rights, such as Research.' })

  seedTasks(s, ids)
  s.recount()
}

function seedTasks(s: MockServer, ids: Record<string, number>): void {
  const spec = (id: number) => s.pipelines.find((p) => p.id === id)!.spec
  const add = (t: TaskDetail, patch: Partial<TaskDetail>) => {
    Object.assign(t, patch)
    t.actions = s.actionsFor(t)
    s.tasks.push(t)
  }
  add(s.buildTask({ id: 160, title: 'Which queue should we use for payouts?', projectId: 1, status: 'completed', stage: 0, age: 1200, worker: 1, spec: spec(5) }), {
    stage_label: 'Report ready', subtitle: 'Report ready, no code changes', done_when: '',
    report: report('research', 'Use the outbox table that is already there', '## Summary\nThe outbox in `internal/outbox` already gives at-least-once delivery. A new queue adds a service and no guarantee you lack.\n\n## Not done\nThroughput above 50 messages per second was not measured.', '## Options\n\n| Option | Delivery | New service |\n|---|---|---|\n| Outbox table | at least once | no |\n| Redis list | at most once | yes |\n| NATS | at least once | yes |\n\nThe outbox polls every second (`internal/outbox/worker.go:41`).'),
  })
  add(s.buildTask({ id: 161, title: 'Round fees half to even', projectId: 1, status: 'completed', stage: 1, age: 2400, worker: 1, additions: 31, deletions: 12, spec: spec(ids['Code and test']!) }), {
    subtitle: 'Changes ready, not pushed', base_sha: '1a2b3c4d5e6f', patch_sha256: 'sha-161',
    report: report('code', 'Fees are rounded half to even', '## Summary\nAll fee calculations use one function now.\n\n## Decisions\n- The old rounding stays for invoices before 2026.\n\n## Checks run\n- `make test`: passed\n\n## Not done\nNothing'),
  })
  s.diffs.set(161, s.diffs.get(128)!.slice(0, 2))
  const plan = s.buildTask({ id: 162, title: 'Split the ledger package', projectId: 3, status: 'needs_human', stage: 1, age: 900, spec: spec(ids['Plan and code']!) })
  add(plan, {
    subtitle: 'The plan is ready', patch_sha256: null,
    plan: report('plan', 'Plan: split the ledger in three packages', '## Summary\nMove booking, reports and import into packages of their own.\n\n## Steps\n1. Move `booking.go`.\n2. Move `report.go`.\n3. Fix the imports.\n\n## Checks\n`make test`\n\n## Assumptions\nNo public API changes.'),
  })
  // the loads of a model on a model machine, as the task's Details shows them: one done, one running, one failed
  const machineRun = (t: TaskDetail, over: Partial<MachineRun>) => {
    const step = t.steps.find((x) => x.key === 'code') ?? t.steps[0]!
    step.machine_runs.push({ attempt: Math.max(step.attempt, 1), machine: { id: 50, name: 'gaming-pc' }, machine_name: 'gaming-pc', model: 'qwen3-coder-30b', replaced: [],
      status: 'done', message: '', started_at: new Date(Date.now() - 20 * 60_000).toISOString(), finished_at: new Date(Date.now() - 19 * 60_000).toISOString(), duration_s: 48, ...over })
  }
  const first = s.tasks.find((x) => x.id === 161)!
  machineRun(first, { replaced: ['gpt-oss-20b'], started_at: new Date(Date.now() - 40 * 60_000).toISOString(), finished_at: new Date(Date.now() - 39 * 60_000).toISOString() })
  machineRun(plan, { status: 'running', finished_at: null, duration_s: 35, started_at: new Date(Date.now() - 35_000).toISOString() })
  machineRun(plan, { status: 'failed', model: 'qwen3-30b-a3b-2507', message: 'Strata could not load the model: out of video memory.', attempt: 1, duration_s: 12 })
  const late = s.buildTask({ id: 163, title: 'Payout page with a CSV export', projectId: 1, status: 'needs_human', stage: 7, age: 500, worker: 1, additions: 214, deletions: 38, spec: spec(ids['Ten steps']!) })
  add(late, {
    report: report('code', 'Added the payout page', '## Summary\nA page with a table and a CSV export.\n\n## Checks run\n- `make lint`: passed\n- `make test`: passed\n\n## Not done\nThe export has no paging.'),
    artifacts: [ARTIFACT_PNG, { ...ARTIFACT_PNG, id: 8, name: 'payout-page.png' }],
    earlier_reports: [report('research', 'What the payout page needs', '## Summary\nThe data is there; only the fee column is missing.'), report('schema', 'Added the fee column', '## Summary\nOne migration, no lock on the table.')],
  })
  s.diffs.set(163, s.diffs.get(128)!)
  // the browser test found something, but it only reports
  const look = late.steps.find((x) => x.key === 'look')
  if (look?.runs[0]) {
    look.found_problems = true
    Object.assign(look.runs[0], { status: 'rejected', review: { verdict: 'changes', remarks: 'The CSV has no header row.' }, message: null })
  }
}

const PROBLEMS: Omit<WorkerProblem, 'since'>[] = [
  { code: 'docker_down', message: 'Docker is not running', fix: 'sudo systemctl start docker', blocking: true },
  { code: 'low_memory', message: 'Not enough memory for the slots', fix: 'Give Docker more memory or run farm-node setup --slots 1', blocking: false },
  { code: 'image_missing', message: 'The runner image is not built', fix: 'farm-node doctor', blocking: true },
  { code: 'login_expired', message: 'Claude Code is signed out', fix: 'farm-node login claude', blocking: false },
  { code: 'clock_skew', message: 'The clock of this machine is wrong', fix: 'Turn on automatic time on that machine', blocking: false },
  { code: 'old_docker', message: 'Docker is older than version 24', fix: 'Update Docker on that machine', blocking: false },
  { code: 'browser_missing', message: 'The browser image is not installed', fix: 'farm-node setup --browser', blocking: false },
  { code: 'disk_slow', message: 'The disk is very slow', fix: 'Move the work folder to a faster disk', blocking: false },
]
/** Exactly `count` alerts, up to eight on each worker; extra workers are added for them. */
export function setAlerts(s: MockServer, count: number): void {
  const more = count - s.overview().alerts.length
  for (let i = 0, n = 1; i < more; n++) {
    const problems = PROBLEMS.slice(0, Math.min(PROBLEMS.length, more - i))
      // every other worker has only warnings
      .map((p, k) => ({ ...p, blocking: p.blocking && n % 2 === 1, since: new Date(s.startedAt.getTime() - (n * 40 + k * 7) * 60_000).toISOString() }))
    i += problems.length
    s.workers.push({ ...s.workers[0]!, id: 20 + n, name: `rack-${String(n).padStart(2, '0')}`, status: 'needs_attention', status_text: problems[0]!.message, slots_used: 0, running: [], problems })
  }
}

