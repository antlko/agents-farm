// The findings of the reviews of round 3 in the dashboard, one test for each, and the copy of a pipeline. Against the mock API.
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onTestFinished, vi } from 'vitest'
import { anchorOf } from '../lib/anchor'
import { changedTwice, copyName, rebaseSpec, updateStep } from '../lib/pipelineEdit'
import { profileLabels } from '../lib/status'
import { MockServer, SEED_DEFAULT_SPEC, type MockResponse } from '../mock/server'
import { cssRule, cssText, renderApp } from '../test-utils'
import type { Worker } from '../api/types'

// whole pages against the mock: slow when the machine is busy with other test files
vi.setConfig({ testTimeout: 30_000 })

type User = ReturnType<typeof userEvent.setup>
type Options = Parameters<typeof renderApp>[1]
const SLOW = { timeout: 4000 }
const down: MockResponse = { status: 503, body: { error: 'down', message: 'The farm is starting.' } }

const list = () => screen.getByRole('list', { name: 'Pipeline steps' })
const names = () => [...list().querySelectorAll('.step-name')].map((n) => n.textContent)
const yamlField = () => screen.getByLabelText('Pipeline YAML') as HTMLTextAreaElement
const yaml = () => yamlField().value
const typeYaml = (text: string) => fireEvent.change(yamlField(), { target: { value: text } })
const step = (user: User, name: RegExp) => user.click(within(list()).getByRole('button', { name }))
const more = async (user: User) => {
  const b = screen.getByRole('button', { name: /^More/ })
  if (b.getAttribute('aria-expanded') === 'false') await user.click(b)
}
async function pipeline(path = '/pipelines/1', opts: Options = {}) {
  const user = userEvent.setup()
  const r = renderApp(path, { seed: 'demo', ...opts })
  await screen.findByRole('list', { name: 'Pipeline steps' }, SLOW)
  await waitFor(() => expect(screen.getByText('Valid')).toBeInTheDocument(), SLOW)
  return { user, ...r }
}
const panel = () => within(screen.getByRole('complementary', { name: 'Task summary' }))
const description = () => screen.getByLabelText('What should be done, and why?')
/** Holds the answers of one call back until they are let go. */
function hold(method: string, path: string) {
  const inner = globalThis.fetch
  const waiting: (() => void)[] = []
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const answer = await inner(input, init)
    if (String(input) === path && (init?.method ?? 'GET') === method) await new Promise<void>((go) => waiting.push(go))
    return answer
  }) as typeof fetch
  return waiting
}

beforeEach(() => localStorage.setItem('farm.yaml', 'show'))
afterEach(() => {
  localStorage.clear()
  vi.restoreAllMocks()
})

describe('styles', () => {
  /** jsdom works the cascade out when it gets the stylesheet */
  function styled(name: string, html: string): Element {
    const style = document.createElement('style')
    style.textContent = cssText(name)
    const box = document.createElement('div')
    box.innerHTML = html
    document.head.append(style)
    document.body.append(box)
    onTestFinished(() => {
      style.remove()
      box.remove()
    })
    return box.firstElementChild!
  }
  it('a dialog wraps its text also inside a table cell that does not', () => {
    const rule = cssRule(cssText('components'), '.overlay')
    expect(rule).toContain('white-space: normal;')
    expect(rule).toContain('text-align: left;')
  })
  it('a hidden file input takes no room, so the page of the farm files does not scroll sideways', () => {
    const css = getComputedStyle(styled('base', '<input type="file" class="visually-hidden">'))
    expect([css.width, css.minHeight, css.paddingLeft]).toEqual(['1px', '0px', '0px'])
  })
  it('a locked text field, text area or list looks locked; the arrow of the list stays', () => {
    const css = cssText('base')
    for (const selector of ["input:not([type='checkbox'], [type='radio']):disabled", 'textarea:disabled', 'select:not([multiple]):not([size]):disabled']) {
      const rule = cssRule(css, selector)
      expect(rule, selector).toContain('background-color: var(--bg-disabled);')
      expect(rule, selector).toContain('color: var(--text-disabled);')
      expect(rule, selector).toContain('opacity: 1;')
    }
  })
})

describe('what is typed while the server saves', () => {
  it('a shared text keeps it and says that it is not saved', async () => {
    const { server } = renderApp('/agents/texts#finish', { seed: 'demo' })
    const text = server.handle('GET', '/api/texts', undefined).body as { key: string; title: string; body: string }[]
    const { title, body } = text.find((t) => t.key === 'finish')!
    const field = await screen.findByRole('textbox', { name: title })
    const waiting = hold('PUT', '/api/texts/finish')
    fireEvent.change(field, { target: { value: `${body}First.` } })
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(waiting).toHaveLength(1))
    fireEvent.change(field, { target: { value: `${body}First. Second.` } })
    waiting[0]!()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled())
    expect(field).toHaveValue(`${body}First. Second.`)
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(waiting).toHaveLength(2))
    waiting[1]!()
    expect(await screen.findByText('Saved')).toBeInTheDocument()
  })

  it('a new pipeline is locked until its own page opens; a refused one can be changed again', async () => {
    const { server } = await pipeline('/pipelines/new')
    const waiting = hold('POST', '/api/pipelines')
    const create = () => fireEvent.click(screen.getByRole('button', { name: 'Create pipeline' }))
    server.pipelines[0]!.name = 'My pipeline' // the name is taken
    create()
    await waitFor(() => expect(waiting).toHaveLength(1))
    expect(yamlField()).toHaveAttribute('readonly')
    expect(screen.getByLabelText('Name')).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Add a step' })).toBeDisabled()
    waiting[0]!()
    expect(await screen.findByText(/already exists/)).toBeInTheDocument()
    expect(yamlField()).not.toHaveAttribute('readonly')
    expect(screen.getByLabelText('Name')).toBeEnabled()
    server.pipelines[0]!.name = 'Default'
    create()
    await waitFor(() => expect(waiting).toHaveLength(2))
    waiting[1]!()
    expect(await screen.findByRole('heading', { level: 1, name: 'My pipeline' })).toBeInTheDocument()
    expect(yamlField()).not.toHaveAttribute('readonly')
  })

  it('a new agent is locked until its own page opens', async () => {
    renderApp('/agents/new?kind=helper', { seed: 'demo' })
    await screen.findByRole('heading', { name: 'New helper' })
    const file = () => screen.getByRole('textbox', { name: /^File / })
    await waitFor(() => expect((file() as HTMLTextAreaElement).value).toContain('---\n'))
    fireEvent.change(screen.getByLabelText('Title'), { target: { value: 'Oracle' } })
    fireEvent.change(screen.getByLabelText('When should it be called?'), { target: { value: 'Always.' } })
    fireEvent.change(screen.getByLabelText('Instructions'), { target: { value: 'Short.' } })
    const waiting = hold('PUT', '/api/agents/oracle')
    fireEvent.click(screen.getByRole('button', { name: 'Add helper' }))
    await waitFor(() => expect(waiting).toHaveLength(1))
    expect(screen.getByLabelText('Instructions')).toBeDisabled()
    expect(file()).toHaveAttribute('readonly')
    waiting[0]!()
    expect(await screen.findByRole('heading', { level: 1, name: 'Oracle' })).toBeInTheDocument()
    expect(screen.getByLabelText('Instructions')).toBeEnabled()
  })

  it('so is a new helper of a project', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1/agents')
    await user.click(await screen.findByRole('button', { name: 'New helper' }))
    const dialog = within(await screen.findByRole('dialog'))
    await user.type(dialog.getByLabelText('Name'), 'oracle')
    await user.type(dialog.getByLabelText('When to call it'), 'Always.')
    await user.type(dialog.getByLabelText('Instructions'), 'Short.')
    const waiting = hold('PUT', '/api/projects/1/agents/oracle')
    await user.click(dialog.getByRole('button', { name: 'Add helper' }))
    await waitFor(() => expect(waiting).toHaveLength(1))
    expect(dialog.getByLabelText('Instructions')).toBeDisabled()
    waiting[0]!()
    expect(await screen.findByRole('heading', { level: 2, name: 'oracle' })).toBeInTheDocument()
  })
})

describe('the settings of a step', () => {
  it('"Other model..." takes an ID that starts with the one of the component; exactly that one sets nothing', async () => {
    const { user } = await pipeline()
    await waitFor(() => expect(screen.getByLabelText('Model')).toHaveDisplayValue('Sonnet 5.6'))
    await user.selectOptions(screen.getByLabelText('Model'), 'Other model...')
    await user.type(screen.getByLabelText('Model ID'), 'claude-sonnet-5-6[[1m]')
    expect(screen.getByLabelText('Model ID')).toHaveValue('claude-sonnet-5-6[1m]')
    await waitFor(() => expect(yaml()).toContain('claude-sonnet-5-6[1m]'))
    await user.clear(screen.getByLabelText('Model ID'))
    await user.type(screen.getByLabelText('Model ID'), 'claude-sonnet-5-6')
    expect(screen.getByLabelText('Model ID')).toHaveValue('claude-sonnet-5-6')
    await user.tab()
    expect(screen.queryByLabelText('Model ID')).not.toBeInTheDocument()
    expect(screen.getByLabelText('Model')).toHaveDisplayValue('Sonnet 5.6')
    await waitFor(() => expect(yaml()).not.toContain('model:'))
  })

  it('another program drops the model of the step and says so; the same program keeps it', async () => {
    const all = new MockServer({ seed: 'full' }).handle('GET', '/api/workers', undefined).body as Worker[]
    const two = all.map((w) => ({ ...w, profiles: w.profiles.flatMap((p) => (p.name === 'claude' ? [p, { ...p, name: 'claude-work' }] : [p])) }))
    const { user } = await pipeline('/pipelines/1', { fail: (m, p) => (m === 'GET' && p === '/api/workers' ? { status: 200, body: two } : null) })
    await user.selectOptions(screen.getByLabelText('Model'), 'Opus 5.6')
    await user.selectOptions(screen.getByLabelText('Effort'), 'Max')
    const runs = screen.getByLabelText('Runs with')
    await waitFor(() => expect(within(runs).getByRole('option', { name: 'Claude Code (claude-work)' })).toBeInTheDocument())
    await user.selectOptions(runs, 'claude-work')
    await waitFor(() => expect(yaml()).toMatch(/profile: claude-work[\s\S]*model: claude-opus-5-6/))
    expect(screen.queryByText(/This step had a model/)).not.toBeInTheDocument()
    await user.selectOptions(runs, 'codex')
    expect(screen.getByText("This step had a model or effort for Claude Code. The component's own are used now.")).toBeInTheDocument()
    expect(screen.getByLabelText('Model')).toHaveDisplayValue('GPT-6.2 Sol')
    await waitFor(() => expect(yaml()).toContain('profile: codex'))
    expect(yaml()).not.toMatch(/model:|effort:/)
  })

  it('a Codex step says that its helpers are not used', async () => {
    const { user } = await pipeline()
    await more(user)
    await user.selectOptions(screen.getByLabelText('Runs with'), 'codex')
    expect(screen.getByText('Codex steps run without helpers. Researcher and Adviser are not used here.')).toBeInTheDocument()
    expect(screen.queryByRole('group', { name: 'Helpers' })).not.toBeInTheDocument()
    typeYaml(yaml().replace('subagents: [researcher, adviser]', 'subagents: [adviser]'))
    expect(await screen.findByText('Codex steps run without helpers. Adviser is not used here.', undefined, SLOW)).toBeInTheDocument()
    typeYaml(yaml().replace(/ *subagents: \[adviser\]\n/, ''))
    await waitFor(() => expect(screen.queryByText(/Codex steps run without helpers/)).not.toBeInTheDocument(), SLOW)
  })

  it('Enter adds the new name that was typed, not one that only contains it', async () => {
    const { user } = await pipeline()
    await more(user)
    const secrets = screen.getByLabelText('Secrets')
    await user.type(secrets, 'STRIPE')
    expect(screen.getByRole('option', { name: /STRIPE_TEST_KEY/ })).toHaveAttribute('aria-selected', 'false')
    expect(screen.getByRole('option', { name: 'Use a new name: STRIPE' })).toHaveAttribute('aria-selected', 'true')
    await user.keyboard('{Enter}')
    expect(screen.getByRole('button', { name: 'Remove STRIPE' })).toBeInTheDocument()
    // the same name again is not replaced by another one either
    await user.type(secrets, 'STRIPE{Enter}')
    expect(screen.getByText(/STRIPE is already chosen\./)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Remove STRIPE_TEST_KEY' })).not.toBeInTheDocument()
    // the whole name of the list, and one chosen with an arrow
    await user.clear(secrets)
    await user.type(secrets, 'STRIPE_T{ArrowUp}{Enter}')
    expect(screen.getByRole('button', { name: 'Remove STRIPE_TEST_KEY' })).toBeInTheDocument()
  })

  it('the list does not jump to the entry for a new name while typing, only with an arrow', async () => {
    const { user } = await pipeline()
    await more(user)
    const spy = vi.fn()
    const original = Element.prototype.scrollIntoView
    Element.prototype.scrollIntoView = spy
    onTestFinished(() => {
      Element.prototype.scrollIntoView = original
    })
    await user.type(screen.getByLabelText('Secrets'), 'KEY')
    expect(screen.getByRole('option', { name: 'Use a new name: KEY' })).toHaveAttribute('aria-selected', 'true')
    expect(spy).not.toHaveBeenCalled()
    await user.keyboard('{ArrowUp}')
    expect(spy).toHaveBeenCalled()
  })

  it('a new step does not get the refused text of a removed one; Undo of the removal does', async () => {
    const { user } = await pipeline()
    await step(user, /^Review/)
    await more(user)
    await user.type(screen.getByLabelText('Secrets'), 'éàç')
    expect(screen.getByRole('button', { name: 'Fix 1 problem to save.' })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Remove Review' }))
    await user.click(screen.getByRole('button', { name: 'Undo' }))
    await step(user, /^Review/)
    expect(screen.getByLabelText('Secrets')).toHaveValue('éàç')
    await user.click(screen.getByRole('button', { name: 'Remove Review' }))
    await user.click(screen.getByRole('button', { name: 'Add a step' }))
    await user.click(screen.getByRole('menuitem', { name: /^Reviewer/ }))
    expect(names()).toContain('Reviewer')
    await more(user)
    expect(screen.getByLabelText('Secrets')).toHaveValue('')
    expect(screen.queryByRole('button', { name: /to save\.$/ })).not.toBeInTheDocument()
  })
})

describe('the form and the YAML change the same step', () => {
  const s = SEED_DEFAULT_SPEC
  it('is merged field by field; the form wins where both changed the same one, and that field is named', () => {
    const mine = updateStep(s, 'code', { prompt: 'From the form', model: 'a' })
    const theirs = updateStep({ ...s, name: 'Other' }, 'code', { slots: 3, subagents: ['researcher'], model: 'b' })
    const merged = rebaseSpec(s, mine, theirs)!
    expect(merged.name).toBe('Other')
    expect(merged.steps.find((x) => x.id === 'code')).toMatchObject({ prompt: 'From the form', slots: 3, subagents: ['researcher'], model: 'a' })
    expect(changedTwice(s, mine, theirs)).toEqual(['Model of Code'])
    expect(changedTwice(s, mine, mine)).toEqual([]) // the same change on both sides
    expect(changedTwice(s, { ...s, name: 'x' }, { ...s, name: 'y' })).toEqual(['Name'])
  })

  it('a change that waited for the server keeps what was typed in the YAML meanwhile', async () => {
    let broken = true
    const { user } = await pipeline('/pipelines/1', { fail: (m, p) => (broken && m === 'POST' && p === '/api/pipelines/edit' ? down : null) })
    await user.type(screen.getByLabelText('Extra instructions'), 'From the form')
    expect(await screen.findByText('Not written to the YAML yet.')).toBeInTheDocument()
    typeYaml(yaml().replace('subagents: [researcher, adviser]', 'subagents: [researcher]\n    slots: 3'))
    await new Promise((r) => setTimeout(r, 600))
    broken = false
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    await waitFor(() => expect(yaml()).toContain('prompt: From the form'))
    expect(yaml()).toContain('slots: 3')
    expect(yaml()).toContain('subagents: [researcher]')
    expect(screen.queryByText(/Changed in the form and in the YAML/)).not.toBeInTheDocument()
  })

  it('says which field both changed', async () => {
    // the server does not write the form's change until the YAML was typed, however slow the machine is
    let broken = true
    const { user } = await pipeline('/pipelines/1', { fail: (m, p) => (broken && m === 'POST' && p === '/api/pipelines/edit' ? down : null) })
    await user.type(screen.getByLabelText('Extra instructions'), 'x')
    expect(await screen.findByText('Not written to the YAML yet.', undefined, SLOW)).toBeInTheDocument()
    typeYaml(yaml().replace('type: agent', 'type: agent\n    prompt: typed'))
    await new Promise((r) => setTimeout(r, 600))
    broken = false
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('Changed in the form and in the YAML at the same time: Extra instructions of Code. The value of the form is used.', undefined, SLOW)).toBeInTheDocument()
    await waitFor(() => expect(yaml()).toContain('prompt: x'))
  })
})

describe('New task', () => {
  async function refusedTask() {
    const user = userEvent.setup()
    const no: MockResponse = { status: 400, body: { error: 'invalid', message: 'The secret X is not set in this project.', fields: { 'steps.code.secrets': 'The secret X is not set in this project.' } } }
    const r = renderApp('/tasks/new?project=1', { fail: (m, p) => (m === 'POST' && p === '/api/tasks' ? no : null) })
    await user.type(await screen.findByLabelText('What should be done, and why?'), 'Anything')
    await screen.findByText('Starts right away')
    await user.click(panel().getByRole('button', { name: 'Start task' }))
    expect(await panel().findByText('Fix 1 problem to start')).toBeInTheDocument()
    return { user, ...r }
  }
  const free = async () => {
    await waitFor(() => expect(panel().queryByText('Fix 1 problem to start')).not.toBeInTheDocument(), SLOW)
    expect(await panel().findByRole('button', { name: /Start task|Add to queue/ })).toBeEnabled()
    expect(screen.queryByText(/The secret X is not set/)).not.toBeInTheDocument()
  }

  it('has one label for work of every kind', async () => {
    renderApp('/tasks/new?project=1', { seed: 'demo' })
    await userEvent.setup().selectOptions(await screen.findByLabelText('Pipeline'), 'Research')
    expect(description()).toBeInTheDocument()
    expect(screen.queryByLabelText(/What should change/)).not.toBeInTheDocument()
  })
  it('forgets the refusal of an earlier try when another project is chosen', async () => {
    const { user } = await refusedTask()
    await user.selectOptions(screen.getByRole('combobox', { name: 'Project' }), 'game')
    await free()
  })
  it('and when another worker is chosen', async () => {
    const { user } = await refusedTask()
    await user.selectOptions(screen.getByLabelText('Worker'), 'pve-vm')
    await free()
  })
  it('and when a newer preview is fine, for example after a secret was added in another tab', async () => {
    const { client } = await refusedTask()
    await new Promise((r) => setTimeout(r, 5))
    await client.invalidateQueries({ queryKey: ['preview'] })
    await free()
  })
  it('"Undo changes" also drops a refused text', async () => {
    const user = userEvent.setup()
    renderApp('/tasks/new?project=1')
    await user.type(await screen.findByLabelText('What should be done, and why?'), 'Anything')
    await user.type(await screen.findByLabelText('Extra instructions'), 'x')
    await more(user)
    await user.type(screen.getByLabelText('Secrets'), 'éàç')
    expect(await panel().findByText('Fix 1 problem to start')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Undo changes' }))
    expect(screen.getByLabelText('Secrets')).toHaveValue('')
    expect(await panel().findByText('Starts right away')).toBeInTheDocument()
  })
})

describe('agents', () => {
  it('a name written in the file stays when the title changes', async () => {
    const user = userEvent.setup()
    renderApp('/agents/new?kind=helper', { seed: 'demo' })
    await screen.findByRole('heading', { name: 'New helper' })
    const file = () => screen.getByRole('textbox', { name: /^File / }) as HTMLTextAreaElement
    await waitFor(() => expect(file().value).toContain('---\n'))
    fireEvent.change(file(), { target: { value: '---\nname: db-oracle\ndescription: Knows the schema.\n---\n\nAnswer.\n' } })
    await waitFor(() => expect(screen.getByLabelText('Name')).toHaveValue('db-oracle'))
    await user.type(screen.getByLabelText('Title'), ' X')
    expect(screen.getByLabelText('Name')).toHaveValue('db-oracle')
    await waitFor(() => expect(file().value).toMatch(/title: .* X/))
    expect(file().value).toContain('name: db-oracle\n')
    // an emptied name follows the title again
    await user.clear(screen.getByLabelText('Name'))
    fireEvent.change(screen.getByLabelText('Title'), { target: { value: 'Sage' } })
    expect(screen.getByLabelText('Name')).toHaveValue('sage')
  })

  it('switching off a component asks also when the pipelines cannot be loaded', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/projects/1/agents', { seed: 'demo', fail: (m, p) => (m === 'GET' && p === '/api/pipelines' ? down : null) })
    await user.click(await screen.findByRole('switch', { name: 'Use Reviewer in this project' }))
    const dialog = await screen.findByRole('dialog', { name: 'Switch off Reviewer?' })
    expect(dialog).toHaveTextContent('The default pipeline may use Reviewer. New tasks with it are refused in this project until you switch it on or choose another component.')
    expect(server.calls.some((c) => c.method === 'PUT')).toBe(false)
    await user.click(within(dialog).getByRole('button', { name: 'Switch off' }))
    await waitFor(() => expect(server.calls.some((c) => c.method === 'PUT' && c.path === '/api/projects/1/agents/reviewer/enabled')).toBe(true))
  })

  it('and keeps its text when they arrive while it is open', async () => {
    let broken = true
    const { client } = renderApp('/projects/1/agents', { seed: 'demo', fail: (m, p) => (broken && m === 'GET' && p === '/api/pipelines' ? down : null) })
    await userEvent.setup().click(await screen.findByRole('switch', { name: 'Use Planner in this project' }))
    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveTextContent('may use Planner')
    broken = false
    await client.invalidateQueries({ queryKey: ['pipelines'] })
    await waitFor(() => expect(client.isFetching()).toBe(0))
    expect(dialog).toHaveTextContent('New tasks with it are refused')
  })

  it('after Reset and Delete the focus stays near', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1/agents', { seed: 'demo' })
    const reset = await screen.findByRole('button', { name: 'Reset Coder' })
    reset.focus()
    await user.keyboard('{Enter}')
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Reset' }))
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Reset Coder' })).not.toBeInTheDocument())
    expect(screen.getByRole('link', { name: 'Edit Coder' })).toHaveFocus()
    await user.click(screen.getByRole('button', { name: 'Delete Ledger expert' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(screen.queryByText('Ledger expert')).not.toBeInTheDocument())
    expect(screen.getByRole('button', { name: 'New helper' })).toHaveFocus()
  })
})

describe('small things', () => {
  it('an address with a damaged anchor opens its page', async () => {
    expect(anchorOf('#a%20b')).toBe('a b')
    expect(anchorOf('#100%')).toBe('100%')
    renderApp('/agents/texts#100%')
    expect(await screen.findByText("There is no shared text '100%'")).toBeInTheDocument()
  })
  it('so does the FAQ', async () => {
    renderApp('/faq#100%')
    expect(await screen.findByRole('heading', { level: 1, name: 'FAQ' }, { timeout: 8000 })).toBeInTheDocument()
  })
  it('two profiles of one program have their names in brackets', () => {
    expect(profileLabels(['claude', 'work', 'codex', 'odd'], (p) => (p === 'work' ? 'claude' : p === 'odd' ? '' : p))).toEqual(['Claude Code (claude)', 'Claude Code (work)', 'Codex', 'odd'])
  })
  it('a project function asks for the program, not for an "agent"', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1')
    await user.click(await screen.findByRole('button', { name: 'Analyse: Analyse project' }))
    const dialog = within(await screen.findByRole('dialog', { name: 'Analyse project' }))
    expect(within(dialog.getByLabelText('Runs with')).getAllByRole('option').map((o) => o.textContent)).toEqual(['Claude Code', 'Codex'])
    expect(dialog.getByRole('button', { name: 'Help: Runs with' })).toBeInTheDocument()
    expect(dialog.queryByLabelText('Agent')).not.toBeInTheDocument()
  })
  it('the page of a worker says its state once and its abilities in plain words', async () => {
    const { server } = renderApp('/workers/1')
    server.workers[0]!.capabilities = ['docker', 'local_repos', 'gpu', 'browser']
    expect(await screen.findAllByText('Working')).toHaveLength(1)
    expect(screen.getByText('Abilities').closest('dt')!.nextElementSibling).toHaveTextContent(/^Docker, repositories on its own disk, gpu$/)
  })
  it('a status that says more than its label is shown', async () => {
    renderApp('/workers/3')
    expect(await screen.findByText('Needs attention')).toBeInTheDocument()
    expect(screen.getByText('Docker is not running', { selector: '.task-meta .muted' })).toBeInTheDocument()
  })
  it('no sentence for a person says "the diff"', async () => {
    renderApp('/', { seed: 'empty' })
    expect(await screen.findByText('Describe a change in plain words. An agent writes it and checks it, then you review the changes.')).toBeInTheDocument()
    for (const dir of ['pages', 'components']) {
      for (const f of readdirSync(join('src', dir)).filter((x) => x.endsWith('.tsx'))) {
        const code = readFileSync(join('src', dir, f), 'utf8').replace(/\/\*[\s\S]*?\*\/|\/\/ .*/g, '')
        expect(code, f).not.toMatch(/\bthe (new )?diff\b/i)
      }
    }
  })
})

describe('the copy of a pipeline', () => {
  it('makes the first free name', () => {
    expect(copyName('Default', ['Default'])).toBe('Default 2')
    expect(copyName('Default', ['Default', 'default 2'])).toBe('Default 3')
    expect(copyName('Default 2', ['Default', 'Default 2'])).toBe('Default 3')
    expect(copyName('x'.repeat(60), [])).toBe(`${'x'.repeat(58)} 2`)
  })

  it('opens the saved text with a new name, comments and description included, and stores it only on "Create pipeline"', async () => {
    const { user, server } = await pipeline('/pipelines/5')
    const saved = server.pipelines.find((p) => p.id === 5)!
    server.savePipeline(saved.name, `# why it exists\n${saved.yaml}# the end\n`)
    const before = server.pipelines.length
    const copy = screen.getByRole('link', { name: 'Copy' })
    expect(copy.nextElementSibling).toHaveTextContent('Delete')
    await user.click(copy)
    expect(await screen.findByRole('heading', { level: 1, name: 'New pipeline' })).toBeInTheDocument()
    await waitFor(() => expect(yamlField().value).toContain('# why it exists'))
    expect(yaml()).toMatch(new RegExp(`^name: ${saved.name} 2$`, 'm'))
    expect(yaml()).toContain('# the end')
    expect(yaml().replace(`name: ${saved.name} 2`, `name: ${saved.name}`)).toBe(server.pipelines.find((p) => p.id === 5)!.yaml)
    expect(names()).toEqual(saved.spec.steps.map((s) => s.name || 'Research'))
    expect(server.pipelines).toHaveLength(before)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Create pipeline' })).toBeEnabled())
    await user.click(screen.getByRole('button', { name: 'Create pipeline' }))
    expect(await screen.findByRole('heading', { level: 1, name: `${saved.name} 2` })).toBeInTheDocument()
    expect(server.pipelines).toHaveLength(before + 1)
  })

  it('asks before unsaved changes are left', async () => {
    const { user } = await pipeline()
    const ask = vi.spyOn(window, 'confirm').mockReturnValue(false)
    await user.click(screen.getByRole('link', { name: 'Copy' }))
    // nothing was changed: no question
    expect(ask).not.toHaveBeenCalled()
    await screen.findByRole('heading', { level: 1, name: 'New pipeline' })
  })
  it('and stays when the answer is no', async () => {
    const { user } = await pipeline()
    const ask = vi.spyOn(window, 'confirm').mockReturnValue(false)
    typeYaml(`${yaml()}# mine\n`)
    await user.click(screen.getByRole('link', { name: 'Copy' }))
    expect(ask).toHaveBeenCalledTimes(1)
    expect(yaml()).toContain('# mine')
  })

  it('a text the form cannot write gets its name in the line itself', async () => {
    const flow = 'name: Flow\nsteps: [{id: code, type: agent, profile: claude}]\n'
    const { server } = await pipeline('/pipelines/1')
    server.savePipeline('Default', flow)
    await userEvent.setup().click(screen.getByRole('link', { name: 'Copy' }))
    await waitFor(() => expect(yaml()).toBe('name: "Flow 2"\nsteps: [{id: code, type: agent, profile: claude}]\n'), SLOW)
    await screen.findByRole('list', { name: 'Pipeline steps' })
  })

  it('says so when the pipeline does not exist', async () => {
    renderApp('/pipelines/new?from=999')
    expect(await screen.findByText('This pipeline does not exist')).toBeInTheDocument()
  })
})

describe('an open editor and a read that fails later', () => {
  const gone: MockResponse = { status: 404, body: { error: 'not_found', message: 'Not found.' } }
  for (const [path, answer] of [['/pipelines/1', down], ['/pipelines/new?from=1', down], ['/pipelines/new?from=1', gone]] as const)
    it(`${path} keeps what was typed (${answer.status})`, async () => {
      let broken = false
      const { client } = renderApp(path, { seed: 'demo', fail: (m, p) => (broken && m === 'GET' && p === '/api/pipelines/1' ? answer : null) })
      await screen.findByRole('list', { name: 'Pipeline steps' }, SLOW)
      typeYaml(`${yaml()}# mine\n`)
      broken = true
      await client.invalidateQueries() // what the page does when the event stream is connected again
      await waitFor(() => expect(client.isFetching()).toBe(0))
      expect(yaml()).toContain('# mine')
    })
})
