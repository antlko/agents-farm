// Questions of a step ("Needs you"), the time limit choices and the text of a task that waits for a usage limit.
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { vi } from 'vitest'
import { renderApp } from '../test-utils'
import { yourPart } from '../components/TaskSidePanel'
import { QueueReason } from '../pages/Task'
import { makeStep, readPipeline, specToYaml } from '../mock/pipeline'
import { TIME_LIMITS } from '../lib/labels'
import { DEFAULT_VALUES } from '../lib/projectForm'
import type { Agent, PipelineStep, PreviewResponse } from '../api/types'

vi.setConfig({ testTimeout: 30_000 })

describe('Questions of a step', () => {
  it('shows the value that counts and stores a different one on the step only', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1')
    const questions = await screen.findByLabelText('Questions')
    expect(questions).toHaveDisplayValue('Never asks')
    await user.selectOptions(questions, 'May ask once')
    expect(screen.getByLabelText('Questions')).toHaveDisplayValue('May ask once')
    // the side panel now says an agent can stop with a question
    await waitFor(() => expect(screen.getByRole('complementary', { name: 'Task summary' })).toHaveTextContent('An agent can also stop and ask you something.'))
    // back to the component's own value: nothing stays on the step
    await user.selectOptions(screen.getByLabelText('Questions'), 'Never asks')
    await waitFor(() => expect(screen.getByRole('complementary', { name: 'Task summary' })).not.toHaveTextContent('stop and ask you'))
  })

  it('has no such control on a reviewer or an approval', async () => {
    renderApp('/tasks/new?project=1')
    await screen.findByLabelText('Questions')
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: /^Review/ }))
    expect(screen.queryByLabelText('Questions')).not.toBeInTheDocument()
  })
})

describe('asks in the pipeline text', () => {
  const yaml = 'name: T\nsteps:\n  - {id: plan, type: plan, profile: claude, asks: once}\n  - {id: code, type: agent, profile: claude}\n'
  it('is read, written back, and refused where it makes no sense', () => {
    const r = readPipeline(yaml)
    expect(r.errors).toEqual([])
    expect(r.spec!.steps.map((s) => s.asks)).toEqual(['once', ''])
    expect(specToYaml(r.spec!)).toContain('asks: once')
    const bad = readPipeline('name: T\nsteps:\n  - {id: code, type: agent, profile: claude, asks: always}\n  - {id: rv, type: reviewer, profile: claude, asks: once}\n')
    expect(bad.errors.map((e) => e.message)).toEqual([
      'asks must be one of: never, once, unless_planned (not \'always\').',
      "'asks' is only for plan and agent steps; step 'rv' is a reviewer step.",
    ])
    expect(makeStep('a', 'agent').asks).toBe('')
  })
})

describe('Your part', () => {
  const preview = { warnings: [] } as unknown as PreviewResponse
  const step = (type: PipelineStep['type'], asks: PipelineStep['asks'] = ''): PipelineStep => makeStep(type, type, { asks })
  const steps = (asks: PipelineStep['asks']) => [step('agent', asks), step('approval'), step('pull_request')]
  const agents = [{ name: 'coder', kind: 'component', step_type: 'agent', asks: 'never' }] as unknown as Agent[]
  it('says an agent can ask only when a step may ask', () => {
    expect(yourPart(steps(''), preview, agents, false)!.text).toBe('You approve the changes before a pull request is created.')
    expect(yourPart(steps('never'), preview, agents, false)!.text).not.toContain('ask you')
    expect(yourPart(steps('once'), preview, agents, false)!.text).toContain('An agent can also stop and ask you something.')
    expect(yourPart(steps('unless_planned'), preview, [{ ...agents[0]!, asks: 'once' }] as Agent[], false)!.text).toContain('ask you')
    expect(yourPart(steps(''), preview, [{ ...agents[0]!, asks: 'once' }] as Agent[], false)!.text).toContain('ask you')
    expect(yourPart(steps('never'), preview, [{ ...agents[0]!, asks: 'once' }] as Agent[], false)!.text).not.toContain('ask you')
  })
})

describe('time limit', () => {
  it('offers 8, 24 and 72 hours and no more', () => {
    expect(TIME_LIMITS).toEqual(expect.arrayContaining([28800, 86400, 259200]))
    expect(Math.max(...TIME_LIMITS)).toBe(72 * 3600)
  })
  it('a new project starts with 8 hours', () => {
    expect(DEFAULT_VALUES.time_limit_s).toBe(8 * 3600)
  })
})

describe('a task that waits for a usage limit', () => {
  it('shows the provider address as a link, and nothing else changes', () => {
    render(<QueueReason text="Waiting: Claude on pc reached its weekly limit. It resets Mon 4 Jan, 14:05 UTC. You can turn on usage credits in your provider account (https://claude.ai/settings/usage)." />)
    const a = screen.getByRole('link')
    expect(a).toHaveAttribute('href', 'https://claude.ai/settings/usage')
    expect(a).toHaveAttribute('rel', 'noreferrer')
    expect(document.body).toHaveTextContent('You can turn on usage credits in your provider account: https://claude.ai/settings/usage')
    expect(within(document.body).queryByText(/buy/i)).not.toBeInTheDocument()
    render(<QueueReason text="Starts when pc is free" />)
    expect(screen.getAllByRole('link')).toHaveLength(1)
  })
})
