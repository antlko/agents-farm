// Review fixes of round 2 (web): each test fails without its fix. Style checks read the stylesheet text, because the
// test DOM does not paint (css: false in vite.config.ts).
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { vi } from 'vitest'
import { cssRule as rule, cssText as css, renderApp, renderWith } from '../test-utils'
import { Tracker } from '../components/Tracker'
import { LogView } from '../components/LogView'
import { defaultTab, visibleSubtitle } from '../pages/Task'
import { runWord } from '../lib/labels'
import type { StepDetail, TaskDetail } from '../api/types'

const componentsCss = css('components')
const taskCss = css('task')
const pagesCss = css('pages')
const projectCss = css('project')

describe('New task: a half-written task asks before a link is followed', () => {
  afterEach(() => vi.unstubAllGlobals())
  const menu = (name: string) => within(screen.getByRole('navigation', { name: 'Main' })).getByRole('link', { name })

  it('nothing is asked while the form is empty', async () => {
    const user = userEvent.setup()
    const confirm = vi.fn(() => false)
    vi.stubGlobal('confirm', confirm)
    renderApp('/tasks/new')
    await screen.findByLabelText(/What should be done/i)
    await user.click(menu('Projects'))
    expect(confirm).not.toHaveBeenCalled()
  })

  it('asks once a description is typed', async () => {
    const user = userEvent.setup()
    const confirm = vi.fn(() => false)
    vi.stubGlobal('confirm', confirm)
    renderApp('/tasks/new')
    await user.type(await screen.findByLabelText(/What should be done/i), 'Fix the refund endpoint')
    await user.click(menu('Agents'))
    expect(confirm).toHaveBeenCalledTimes(1)
    expect(screen.getByLabelText(/What should be done/i)).toHaveValue('Fix the refund endpoint')
  })
})

describe('Tracker: a test that found problems is amber', () => {
  const step = (over: Partial<StepDetail>): StepDetail =>
    ({ id: 1, key: 'look', name: 'Look at the site', type: 'check', status: 'passed', runs: [{ attempt: 1, status: 'rejected', duration_s: 40 }], loops_used: 0, phase: null, found_problems: true, ...over }) as unknown as StepDetail
  const task = (steps: StepDetail[]) =>
    ({ status: 'running', repository: { provider: 'github' }, pipeline: { steps: [] }, pr_url: null, question: null, segments: steps.map(() => 'passed'), steps }) as unknown as TaskDetail

  it('says "Found problems" with the amber mark, not "Passed"', () => {
    const { container } = render(<Tracker task={task([step({})])} selected={null} onOpenLog={() => {}} onOpenResult={() => {}} />)
    expect(screen.getByText('Found problems')).toBeInTheDocument()
    expect(screen.queryByText('Passed')).not.toBeInTheDocument()
    expect(container.querySelector('.node-passed.node-warn')).not.toBeNull()
  })

  it('a check that passed is still green', () => {
    const { container } = render(<Tracker task={task([step({ found_problems: false, runs: [{ attempt: 1, status: 'passed', duration_s: 4 }] as never })])} selected={null} onOpenLog={() => {}} onOpenResult={() => {}} />)
    expect(screen.getByText('Passed')).toBeInTheDocument()
    expect(container.querySelector('.node-warn')).toBeNull()
  })

  it('the Runs table uses the same words as the Checks card', () => {
    const review = { verdict: 'changes', remarks: 'x' } as never
    expect(runWord({ type: 'check' }, { status: 'rejected', review })).toBe('Found problems')
    expect(runWord({ type: 'check' }, { status: 'rejected', review: null })).toBe('Failed') // a script that failed has no review
    expect(runWord({ type: 'reviewer' }, { status: 'rejected', review: null })).toBe('Asked for changes')
    expect(runWord({ type: 'agent' }, { status: 'rejected', review: null })).toBe('Sent back')
    expect(runWord({ type: 'check' }, { status: 'passed', review: null })).toBe('passed')
  })

  it('the attempt list of the Log tab uses the same words', async () => {
    const real = globalThis.fetch
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : (input as Request).url
      if (/\/steps\/\d+\/log/.test(url)) return new Response('', { status: 200, headers: { 'X-Log-Size': '0', 'X-Log-Complete': 'true' } })
      return real(input, init)
    })
    const runs = [
      { attempt: 1, status: 'rejected', duration_s: 4, review: null },
      { attempt: 2, status: 'rejected', duration_s: 5, review: { verdict: 'changes', remarks: 'Broken' } },
    ]
    const t = { id: 1, status: 'running', steps: [step({ runs: runs as never, found_problems: false, status: 'running' })] } as unknown as TaskDetail
    renderWith(<LogView task={t} />)
    expect(await screen.findByRole('button', { name: /Attempt 1 Failed/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Attempt 2 Found problems/ })).toBeInTheDocument()
    vi.restoreAllMocks()
  })
})

describe('Task page', () => {
  it('a queued task with no run starts on Details; one that ran keeps the Result tab', () => {
    expect(defaultTab({ status: 'queued', human_reason: null, steps: [] })).toBe('details')
    expect(defaultTab({ status: 'queued', human_reason: null, steps: [{ runs: [{}] }] as never })).toBe('result')
    expect(defaultTab({ status: 'running', human_reason: null })).toBe('log')
  })

  it('the Result tab of a task that has nothing yet says so', async () => {
    renderApp('/tasks/132?tab=result')
    expect(await screen.findByText('No result yet.')).toBeInTheDocument()
  })

  it('a queued task opens on Details', async () => {
    renderApp('/tasks/132')
    expect(await screen.findByRole('tab', { name: 'Details' })).toHaveAttribute('aria-selected', 'true')
  })

  it('a project function never says the agent is writing code', () => {
    const base = { subtitle: 'Agent is writing code', question: null, queue_reason: null, failure_message: null, branch: null, pr_url: null, status: 'running' as const }
    expect(visibleSubtitle({ ...base, action: 'setup' })).toBe('Agent is reading the project')
    expect(visibleSubtitle({ ...base, action: '' })).toBe('Agent is writing code')
  })
})

describe('Project overview and dialogs', () => {
  it('the Set up dialog shows the model and effort the function runs with', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1')
    await user.click(await screen.findByRole('button', { name: /^Set up/ }))
    const dialog = await screen.findByRole('dialog', { name: 'Set up project' })
    await waitFor(() => expect(within(dialog).getByLabelText('Model')).toHaveDisplayValue('Sonnet 5.6'))
    expect(within(dialog).getByLabelText('Effort')).toHaveDisplayValue('Medium')
  })
})

describe('Memory: a search puts its results before the suggestions', () => {
  it('Facts and notes comes before Suggestions while searching, and after it otherwise', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1/memory')
    const heading = (name: RegExp | string) => screen.findByRole('heading', { name })
    const before = async () => {
      const s = await heading(/^Suggestions \(\d+\)$/)
      const f = await heading('Facts and notes')
      return s.compareDocumentPosition(f) & Node.DOCUMENT_POSITION_FOLLOWING ? 'suggestions first' : 'facts first'
    }
    expect(await before()).toBe('suggestions first')
    await user.type(screen.getByLabelText('Search memory'), 'xyzzy')
    await waitFor(async () => expect(await before()).toBe('facts first'), { timeout: 3000 })
  })
})

describe('Suggestions: imported files', () => {
  it('each path is printed once in the import list', async () => {
    renderApp('/projects/1/memory')
    const card = (await screen.findByRole('heading', { name: /^Suggestions \(\d+\)$/ })).closest('section') as HTMLElement
    const group = within(card).getByText(/From the repository/).closest('li') as HTMLElement
    expect(within(group).getAllByText(/AGENTS\.md/)).toHaveLength(1)
  })
})

describe('Pages and components: markup', () => {
  it('the Checks header does not claim the remarks are not written by an agent', async () => {
    renderApp('/tasks/128?tab=result')
    const heading = await screen.findByRole('heading', { name: 'Checks' })
    expect(heading.closest('header')).not.toHaveTextContent('not written by the agent')
  })

  it('the Name and Colour fields of a project are spaced as a stack', async () => {
    renderApp('/projects/1/settings')
    const colour = await screen.findByRole('group', { name: 'Colour' })
    expect(colour.parentElement).toHaveClass('stack')
  })

  it('the menu brings the active item into view', async () => {
    const spy = vi.fn()
    const original = Element.prototype.scrollIntoView
    Element.prototype.scrollIntoView = spy
    renderApp('/connections')
    await screen.findByRole('heading', { name: /Connections/ })
    await waitFor(() => expect(spy).toHaveBeenCalled())
    expect((spy.mock.contexts as Element[]).some((el) => el.textContent === 'Connections')).toBe(true)
    Element.prototype.scrollIntoView = original
  })
})

describe('Styles', () => {
  it('a notice may be narrower than the command in it, so a phone does not scroll sideways', () => {
    expect(rule(componentsCss, '.notice > div')).toMatch(/min-width:\s*0/)
  })

  it('a card header keeps the title whole, the note beside it and the button at the right edge', () => {
    expect(rule(componentsCss, '.card-header')).toMatch(/flex-wrap:\s*wrap/)
    expect(rule(componentsCss, '.card-header')).not.toMatch(/space-between/)
    expect(rule(componentsCss, '.card-header h2')).toMatch(/flex:\s*none/)
    expect(rule(componentsCss, '.card-header > .btn')).toMatch(/margin-left:\s*auto/)
  })

  it('the remarks of a check are a normal list, not a row of the Checks list', () => {
    expect(taskCss).not.toMatch(/\.checks li[ {,>]/)
    expect(rule(taskCss, '.check-remarks ul')).toMatch(/list-style:\s*revert/)
  })

  it('the task table keeps names on one line and the empty Changes label and the tip about keys go on a phone', () => {
    expect(rule(pagesCss, ".tasks-table td[data-label='Worker']")).toMatch(/white-space:\s*nowrap/)
    expect(pagesCss).toMatch(/\.table-scroll \.table td\.cell-changes:empty\s*\{\s*display:\s*none/)
    expect(pagesCss).toMatch(/\.tasks-card > \.card-header \.help-tip\s*\{\s*display:\s*none/)
  })

  it('the project overview wraps the functions under the tasks before the table gets too narrow', () => {
    expect(rule(projectCss, '.overview-main')).toMatch(/flex:\s*999 1 880px/)
  })

  it('form spacing: checkboxes line up with their text, a legend has room', () => {
    expect(componentsCss).toMatch(/\.check-row > input\[type='checkbox'\],\s*\.radio-row > input\[type='radio'\]\s*\{\s*margin-top:\s*2px/)
    expect(rule(componentsCss, '.field > legend.field-label')).toMatch(/margin-bottom/)
  })
})
