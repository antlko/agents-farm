// The pipeline editor: the Pipelines page with its steps, settings and coloured YAML, and the model picker, all against
// the mock API. Steps inside New task: newtask-steps.test.tsx. The Agents pages: agents2.test.tsx.
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { vi } from 'vitest'
import { MemoryRouter } from 'react-router'
import { QueryClientProvider } from '@tanstack/react-query'
import { cssRule as rule, cssText as css, makeClient, renderApp, renderWith } from '../test-utils'
import { installMock } from '../mock/install'
import type { MockResponse } from '../mock/server'
import { editPipeline, isCannotEdit, keys } from '../api/hooks'
import type { ModelInfo, Spec, ValidateResponse } from '../api/types'
import { ModelPicker, type ModelValue } from '../components/ModelPicker'
import { useState } from 'react'
import { tokenize, textOf, type TokenKind } from '../lib/yamlTokens'
import { clearAgentSettings, outcomeOf, rebaseSpec, runsAgent, setOutcome, setPrompt, stepChips, stepRuns } from '../lib/pipelineEdit'
import { rangeText, stepAtLine } from '../components/TextEditor'
import { componentFor } from '../api/models'

// whole pages against the mock: slow when the machine is busy with other test files
vi.setConfig({ testTimeout: 30_000 })

// the YAML is hidden at first below 1280 px, and the test window has 1024: most tests here work on both together
beforeEach(() => localStorage.setItem('farm.yaml', 'show'))
afterEach(() => localStorage.clear())
const saveButton = () => screen.getByRole('button', { name: 'Save pipeline' })

const kinds = (line: string): [TokenKind, string][] => tokenize(line)[0]!.filter((t) => t.text.trim() !== '').map((t) => [t.kind, t.text])

describe('yaml colours', () => {
  it('colours keys, strings, numbers, true/false and comments of one line', () => {
    expect(kinds('  - {id: code, type: agent, slots: 2, blocking: false} # note')).toEqual([
      ['punct', '-'],
      ['punct', '{'],
      ['key', 'id'],
      ['punct', ':'],
      ['string', 'code'],
      ['punct', ','],
      ['key', 'type'],
      ['punct', ':'],
      ['string', 'agent'],
      ['punct', ','],
      ['key', 'slots'],
      ['punct', ':'],
      ['number', '2'],
      ['punct', ','],
      ['key', 'blocking'],
      ['punct', ':'],
      ['bool', 'false'],
      ['punct', '}'],
      ['comment', '# note'],
    ])
  })
  it('a quoted key, a quoted value with # and a url keep their colours', () => {
    expect(kinds('"my key": "a # b"')).toEqual([['key', '"my key"'], ['punct', ':'], ['string', '"a # b"']])
    expect(kinds('url: http://127.0.0.1:3000/x')).toEqual([['key', 'url'], ['punct', ':'], ['string', 'http://127.0.0.1:3000/x']])
  })
  it('the text of a block scalar is block text until the indent drops, also under "- key: |"', () => {
    const t = tokenize('steps:\n  - id: a\n    run: |\n      make test # not a comment\n\n      echo 1\n    type: check\nname: x')
    expect(t[2]!.map((x) => x.kind)).toContain('punct') // the "|"
    expect(t[3]!.map((x) => x.kind)).toEqual(['block'])
    expect(t[4]).toEqual([]) // a blank line stays in the block (it has no text to colour)
    expect(tokenize('a: |\n  x\n\n  y\nb: 1')[3]!.map((x) => x.kind)).toEqual(['block'])
    expect(t[5]!.map((x) => x.kind)).toEqual(['block'])
    expect(t[6]!.find((x) => x.kind === 'key')?.text).toBe('type')
    expect(t[7]!.find((x) => x.kind === 'key')?.text).toBe('name')
  })
  it('a comment line is one comment; the tokens of every line join back to the source', () => {
    const src = 'name: Test # why\n# whole line\nsteps:\n  - {id: a, type: check, run: "make"}\n\ttabbed: 1.5\n'
    expect(tokenize(src)[1]!.map((x) => x.kind)).toEqual(['comment'])
    expect(tokenize(src).map(textOf).join('\n')).toBe(src)
  })
  it('1000 lines are coloured quickly enough to do it on every key', () => {
    const src = Array.from({ length: 1000 }, (_, i) => `  - {id: s${i}, type: check, run: "make ${i}", slots: ${i}, blocking: true} # n`).join('\n')
    const t0 = performance.now()
    const out = tokenize(src)
    const ms = performance.now() - t0
    expect(out).toHaveLength(1000)
    expect(ms).toBeLessThan(250) // spec 8.4 hopes for 8 ms in a browser; jsdom on a busy machine gets a wide margin
  })
})

describe('step helpers of round 2', () => {
  const spec = (steps: Partial<Spec['steps'][number]>[]): Spec =>
    ({
      name: 'x',
      description: '',
      on_node_lost: '',
      steps: steps.map((s) => ({ id: 'a', type: 'agent', component: '', name: '', profile: '', prompt: '', run: '', slots: 1, needs: [], secrets: [], on_fail: null, model: '', effort: '', skills: [], subagents: [], blocking: true, ...s })),
    }) as Spec
  it('which steps run an agent and which built-in component runs them', () => {
    const [plan, code, check, test, rev, app] = spec([{ id: 'p', type: 'plan' }, { id: 'c' }, { id: 't', type: 'check', run: 'make' }, { id: 'u', type: 'check', prompt: ' look ' }, { id: 'r', type: 'reviewer' }, { id: 'x', type: 'approval' }]).steps
    expect([plan, code, check, test, rev, app].map((s) => runsAgent(s!))).toEqual([true, true, false, true, true, false])
    expect(['plan', 'agent', 'check', 'reviewer', 'approval'].map((t) => componentFor(t as never))).toEqual(['planner', 'coder', 'tester', 'reviewer', ''])
  })
  it('clearing the prompt clears component, profile, model, effort, skills, helpers and the browser need; typing one gives a profile', () => {
    const s = spec([{ id: 'c' }, { id: 't', type: 'check', prompt: 'look', component: 'tester-2', profile: 'claude', model: 'claude-opus-5-6', effort: 'high', skills: ['a'], subagents: ['researcher'], needs: ['browser', 'other'] }])
    const cleared = setPrompt(s, 't', '  ', 'claude').steps[1]!
    expect(cleared).toMatchObject({ prompt: '  ', component: '', profile: '', model: '', effort: '', skills: [], subagents: [], needs: ['other'] })
    expect(clearAgentSettings(s.steps[1]!).needs).toEqual(['other'])
    expect(setPrompt(spec([{ id: 'c' }, { id: 't', type: 'check' }]), 't', 'look', 'codex').steps[1]).toMatchObject({ prompt: 'look', profile: 'codex' })
  })
  it('what a check does with problems: back, stop or only report; "only report" cannot keep a way back', () => {
    const s = spec([{ id: 'c' }, { id: 't', type: 'check', run: 'make', on_fail: { goto: 'c', max: 3 } }])
    expect(outcomeOf(s.steps[1]!)).toBe('back')
    const stop = setOutcome(s, 't', 'stop')
    expect(stop.steps[1]).toMatchObject({ blocking: true, on_fail: null })
    expect(outcomeOf(stop.steps[1]!)).toBe('stop')
    const report = setOutcome(s, 't', 'report')
    expect(report.steps[1]).toMatchObject({ blocking: false, on_fail: null })
    expect(outcomeOf(report.steps[1]!)).toBe('report')
    expect(setOutcome(report, 't', 'back', { max: 2 }).steps[1]).toMatchObject({ blocking: true, on_fail: { goto: 'c', max: 2 } })
    expect(setOutcome(spec([{ id: 't', type: 'check' }]), 't', 'back').steps[0]!.on_fail).toBeNull() // no Code step before it
  })
  it('chips: the way back, only reports, browser', () => {
    const s = spec([{ id: 'c', name: 'Code' }, { id: 't', type: 'check', prompt: 'x', needs: ['browser'], blocking: false }, { id: 'u', type: 'check', run: 'make', on_fail: { goto: 'c', max: 2 } }, { id: 'v', type: 'check', run: 'x', on_fail: { goto: 'c', max: 1 } }])
    expect(stepChips(s.steps[1]!, s)).toEqual(['only reports', 'browser'])
    expect(stepChips(s.steps[2]!, s)).toEqual(['back to Code, 2x'])
    expect(stepChips(s.steps[3]!, s)).toEqual(['back to Code, 1x'])
  })
  it('what runs a step: the agent, the first line of the script, or both', () => {
    const s = spec([{ type: 'check', run: '\n  ./deploy.sh\nmake' }, { type: 'check', run: 'make', prompt: 'look' }, { type: 'check', prompt: 'look' }, { type: 'check' }])
    expect(s.steps.map((x) => stepRuns(x, 'Claude, Opus 5.6'))).toEqual(['  ./deploy.sh', 'Script, then Claude, Opus 5.6', 'Claude, Opus 5.6', 'Add a script or a prompt'])
  })
  it('a form change is carried over a text edit that changed other steps, and refused when the steps differ', () => {
    const base = spec([{ id: 'a' }, { id: 'b' }])
    const mine = { ...base, steps: [{ ...base.steps[0]!, model: 'claude-opus-5-6' }, base.steps[1]!] }
    const theirs = { ...base, steps: [base.steps[0]!, { ...base.steps[1]!, effort: 'low' as const }] }
    expect(rebaseSpec(base, mine, base)).toBe(mine)
    const merged = rebaseSpec(base, mine, theirs)!
    expect(merged.steps[0]!.model).toBe('claude-opus-5-6')
    expect(merged.steps[1]!.effort).toBe('low')
    expect(rebaseSpec(base, mine, spec([{ id: 'a' }, { id: 'z' }]))).toBeNull()
  })
  it('lines are told as "Line 4" or "Lines 4 to 9" and the cursor finds its step', () => {
    expect(rangeText({ start: 4, end: 4 })).toBe('Line 4')
    expect(rangeText({ start: 4, end: 9 })).toBe('Lines 4 to 9')
    const r = [{ id: 'a', index: 0, start: 4, end: 9 }, { id: 'b', index: 1, start: 10, end: 10 }]
    expect(stepAtLine(r, 7)?.id).toBe('a')
    expect(stepAtLine(r, 10)?.id).toBe('b')
    expect(stepAtLine(r, 2)).toBeNull()
  })
})

const bandTop = () => Number((screen.getByTestId('yaml-band') as HTMLElement).style.top.replace('px', ''))
const lines = () => screen.getAllByRole('status').map((e) => e.textContent).find((t) => /^Lines? \d/.test(t ?? ''))
const waitForIt = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.click(screen.getByRole('button', { name: /^Pipeline settings/ }))
  await user.selectOptions(screen.getByLabelText('If a worker disappears'), 'Wait for it')
}
const editCalls = (server: { calls: { method: string; path: string; body: unknown }[] }) => server.calls.filter((c) => c.method === 'POST' && c.path === '/api/pipelines/edit')

describe('Pipelines page: strip, settings and YAML together', () => {
  it('has the fields of the pipeline in the first row, no version, and the whole list of steps at once', async () => {
    const user = userEvent.setup()
    renderApp('/pipelines/1')
    const list = await screen.findByRole('list', { name: 'Pipeline steps' })
    expect(within(list).getAllByRole('listitem')).toHaveLength(4)
    expect(screen.getByRole('group', { name: 'Settings of Code' })).toBeInTheDocument()
    expect(screen.getByLabelText('Pipeline YAML')).toBeInTheDocument()
    expect(document.body).not.toHaveTextContent(/Version/)
    await user.click(screen.getByRole('button', { name: /^Pipeline settings/ }))
    expect(screen.getByLabelText('Name')).toHaveValue('Default')
    expect(screen.getByLabelText('What it does')).toHaveValue('Code, an independent review, your approval, then a pull request.')
    expect(screen.getByLabelText('If a worker disappears')).toBeInTheDocument()
    expect(screen.queryByRole('group', { name: 'Settings of Code' })).not.toBeInTheDocument()
    // the explanation is behind the "?"
    expect(screen.queryByText(/Tasks that already started keep their own copy/)).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Help: Changing a pipeline' }))
    expect(screen.getByText(/Tasks that already started keep their own copy\./)).toBeInTheDocument()
  })

  it('a card marks its lines in the YAML and the live region says which; the cursor selects the step back', async () => {
    const user = userEvent.setup()
    renderApp('/pipelines/1')
    const strip = await screen.findByRole('list', { name: 'Pipeline steps' })
    await waitFor(() => expect(screen.getByTestId('yaml-band')).toBeInTheDocument())
    expect(bandTop()).toBe(8 + 4 * 20) // Code starts at line 5
    await waitFor(() => expect(lines()).toBe('Lines 5 to 8'))
    await user.click(within(strip).getByRole('button', { name: /^Review/ }))
    expect(bandTop()).toBe(8 + 8 * 20)
    await waitFor(() => expect(lines()).toBe('Lines 9 to 12'))
    expect(screen.getByLabelText('Pipeline YAML')).not.toHaveFocus() // scrolling to the lines does not move the focus
    // the cursor in the second line of pr (16) selects the pull request step
    const ta = screen.getByLabelText('Pipeline YAML') as HTMLTextAreaElement
    const at = ta.value.split('\n').slice(0, 15).join('\n').length + 3
    ta.setSelectionRange(at, at)
    fireEvent.keyUp(ta)
    expect(await screen.findByRole('group', { name: 'Settings of Pull request' })).toBeInTheDocument()
    expect(bandTop()).toBe(8 + 14 * 20)
    expect(within(strip).getByRole('button', { name: /^Pull request/ })).toHaveAttribute('aria-pressed', 'true')
  })

  it('a step with a way back outlines the step it goes back to', async () => {
    const user = userEvent.setup()
    renderApp('/pipelines/1')
    const strip = await screen.findByRole('list', { name: 'Pipeline steps' })
    await user.click(within(strip).getByRole('button', { name: /^Review/ }))
    expect(strip.querySelector('[data-step="code"] .step-row')).toHaveClass('is-target')
    expect(within(strip).getByText('back to Code, 2x')).toBeInTheDocument()
  })

  it('a form change updates the card at once and the YAML 250 ms later, through /api/pipelines/edit', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/pipelines/1')
    await screen.findByRole('list', { name: 'Pipeline steps' })
    await waitFor(() => expect(screen.getByTestId('yaml-band')).toBeInTheDocument()) // the first check is done
    await waitForIt(user)
    expect(editCalls(server)).toHaveLength(0)
    await waitFor(() => expect(editCalls(server)).toHaveLength(1))
    await waitFor(() => expect((screen.getByLabelText('Pipeline YAML') as HTMLTextAreaElement).value).toContain('on_node_lost: wait'))
    expect(screen.getByRole('button', { name: 'Save pipeline' })).toBeEnabled()
  })

  it('Save waits for the pending form change, so it never saves the old text', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/pipelines/1')
    await screen.findByRole('list', { name: 'Pipeline steps' })
    await waitFor(() => expect(screen.getByTestId('yaml-band')).toBeInTheDocument())
    await waitForIt(user)
    await user.click(screen.getByRole('button', { name: 'Save pipeline' })) // well inside the 250 ms
    expect(await screen.findByText('Saved')).toBeInTheDocument()
    const put = server.calls.find((c) => c.method === 'PUT' && c.path === '/api/pipelines/1')!
    expect((put.body as { yaml: string }).yaml).toContain('on_node_lost: wait')
  })

  it('an answer that arrives after the text changed is dropped and the change is sent again on the new text', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/pipelines/1', { latencyMs: 400 })
    await screen.findByRole('list', { name: 'Pipeline steps' }, { timeout: 4000 })
    await waitFor(() => expect(screen.getByTestId('yaml-band')).toBeInTheDocument(), { timeout: 3000 })
    await waitForIt(user)
    await new Promise((r) => setTimeout(r, 450)) // the 250 ms are over and the request is on its way
    const ta = screen.getByLabelText('Pipeline YAML') as HTMLTextAreaElement
    const typed = `${ta.value}# typed meanwhile\n` // a comment does not change the steps
    fireEvent.change(ta, { target: { value: typed } })
    await waitFor(() => expect(editCalls(server)).toHaveLength(2), { timeout: 4000 })
    expect((editCalls(server)[1]!.body as { yaml: string }).yaml).toContain('# typed meanwhile')
    expect((editCalls(server)[1]!.body as { spec: Spec }).spec.on_node_lost).toBe('wait')
    await waitFor(() => expect((screen.getByLabelText('Pipeline YAML') as HTMLTextAreaElement).value).toContain('on_node_lost: wait'), { timeout: 4000 })
  }, 15000)

  it('a change that cannot be carried onto text typed meanwhile is dropped with a note, never applied to the wrong text', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/pipelines/1', { latencyMs: 300 })
    await screen.findByRole('list', { name: 'Pipeline steps' }, { timeout: 4000 })
    await waitFor(() => expect(screen.getByTestId('yaml-band')).toBeInTheDocument(), { timeout: 3000 })
    await waitForIt(user)
    await new Promise((r) => setTimeout(r, 400))
    const ta = screen.getByLabelText('Pipeline YAML') as HTMLTextAreaElement
    fireEvent.change(ta, { target: { value: ta.value.replace('id: review', 'id: look') } }) // other steps now
    expect(await screen.findByText('The YAML changed while the form change was being applied. Change it again.', undefined, { timeout: 4000 })).toBeInTheDocument()
    expect(editCalls(server)).toHaveLength(1)
  }, 15000)

  it('a YAML the form cannot edit says so, and the form goes back to what the text says', async () => {
    const user = userEvent.setup()
    renderApp('/pipelines/new')
    await screen.findByRole('list', { name: 'Pipeline steps' })
    const ta = screen.getByLabelText('Pipeline YAML') as HTMLTextAreaElement
    fireEvent.change(ta, { target: { value: 'name: Flow\nsteps: [{id: code, type: agent, profile: claude}, {id: approve, type: approval}, {id: pr, type: pull_request}]\n' } })
    await waitFor(() => expect(screen.getByLabelText('Name')).toHaveValue('Flow'), { timeout: 2000 })
    await user.click(within(screen.getByRole('list', { name: 'Pipeline steps' })).getByRole('button', { name: /^Code/ }))
    await waitForIt(user)
    expect(await screen.findByText('This YAML cannot be edited from the form. Edit the text instead.')).toBeInTheDocument()
    expect(screen.getByLabelText('If a worker disappears')).toHaveValue('') // the text does not name a policy
    expect(screen.getByLabelText('If a worker disappears')).toBeDisabled()
    // another text can be changed again
    fireEvent.change(ta, { target: { value: 'name: Block\nsteps:\n  - {id: code, type: agent, profile: claude}\n' } })
    await waitFor(() => expect(screen.getByLabelText('If a worker disappears')).toBeEnabled(), { timeout: 2000 })
  })

  it('while the YAML cannot be read the form is locked and says so; a broken rule does not lock it', async () => {
    const user = userEvent.setup()
    renderApp('/pipelines/1')
    const list = await screen.findByRole('list', { name: 'Pipeline steps' })
    const ta = screen.getByLabelText('Pipeline YAML') as HTMLTextAreaElement
    const good = ta.value
    fireEvent.change(ta, { target: { value: `${good}  - {id: shot, type: visual_test}\n` } })
    await screen.findByText(/'visual_test' is not a step type/, { selector: 'li' })
    expect(screen.queryByText('Fix the YAML to change steps here.')).not.toBeInTheDocument()
    expect(screen.getByLabelText('Step name')).toBeEnabled()
    expect(within(list).getAllByRole('listitem')).toHaveLength(5)
    fireEvent.change(ta, { target: { value: `${good}color: red\n` } })
    expect(await screen.findByText('Fix the YAML to change steps here.')).toBeInTheDocument()
    expect(screen.getByLabelText('Step name')).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Add a step' })).toBeDisabled()
    expect(saveButton()).toBeDisabled()
    // the steps can still be looked at
    await user.click(within(list).getByRole('button', { name: /^Review/ }))
    expect(screen.getByRole('group', { name: 'Settings of Review' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Remove Review' })).not.toBeInTheDocument()
    fireEvent.change(ta, { target: { value: good } })
    await waitFor(() => expect(screen.getByLabelText('Step name')).toBeEnabled(), { timeout: 2000 })
  })

  it('lists all helpers with title, description, model and effort, and a way to add one', async () => {
    const user = userEvent.setup()
    renderApp('/pipelines/1')
    await screen.findByRole('list', { name: 'Pipeline steps' })
    await user.click(screen.getByRole('button', { name: /^More/ }))
    const box = screen.getByRole('group', { name: 'Helpers' })
    expect(within(box).getByRole('checkbox', { name: /Researcher/ })).toBeChecked()
    expect(within(box).getByText('Haiku 5.5, medium')).toBeInTheDocument()
    expect(within(box).getByText('Opus 5.6, high')).toBeInTheDocument()
    expect(within(box).getAllByRole('link', { name: /Open/ })[0]).toHaveAttribute('href', '/agents/researcher')
    expect(within(box).getByRole('link', { name: /Add a helper/ })).toHaveAttribute('href', '/agents')
  })

  it('a new pipeline starts from the template, reads it, and can be created', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/pipelines/new')
    expect(await screen.findByRole('list', { name: 'Pipeline steps' })).toBeInTheDocument()
    expect((screen.getByLabelText('Pipeline YAML') as HTMLTextAreaElement).value).not.toContain('model:') // the step runs on the model of its component
    await waitFor(() => expect(screen.getByRole('button', { name: 'Create pipeline' })).toBeEnabled())
    await user.click(screen.getByRole('button', { name: 'Create pipeline' }))
    await waitFor(() => expect(server.calls.some((c) => c.method === 'POST' && c.path === '/api/pipelines')).toBe(true))
  })
})

describe('ModelPicker', () => {
  const models: ModelInfo[] = [
    { id: 'claude-opus-5-6', label: 'Opus 5.6', harness: 'claude', efforts: ['low', 'medium', 'high', 'xhigh', 'max'], default_effort: 'medium', older: false, alias_of: null },
    { id: 'claude-sonnet-5-6', label: 'Sonnet 5.6', harness: 'claude', efforts: ['low', 'medium', 'high', 'xhigh', 'max'], default_effort: 'medium', older: false, alias_of: null },
    { id: 'claude-sonnet-4-5', label: 'Sonnet 4.5', harness: 'claude', efforts: ['low', 'medium', 'high'], default_effort: 'medium', older: true, alias_of: null },
    { id: 'gpt-6-luna', label: 'GPT-6 Luna', harness: 'codex', efforts: ['low', 'medium'], default_effort: 'low', older: false, alias_of: null },
    { id: 'opus', label: 'Opus', harness: 'claude', efforts: [], default_effort: 'medium', older: false, alias_of: 'claude-opus-5-6' },
  ]
  const NONE: ModelValue = { model: '', effort: '' }
  const CODER: ModelValue = { model: 'claude-sonnet-5-6', effort: 'high' }
  function Host({ harness, start, base }: { harness: string; start: ModelValue; base: ModelValue }) {
    const [v, setV] = useState(start)
    return (
      <>
        <ModelPicker harness={harness} value={v} onChange={setV} base={base} baseTitle="Coder" />
        <output aria-label="value">{JSON.stringify(v)}</output>
      </>
    )
  }
  function mount(harness: string, start: ModelValue, base = CODER) {
    installMock()
    const client = makeClient()
    client.setQueryData(keys.models, models)
    return render(
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <Host harness={harness} start={start} base={base} />
        </MemoryRouter>
      </QueryClientProvider>,
    )
  }
  const options = (label: string) => within(screen.getByLabelText(label)).getAllByRole('option').map((o) => o.textContent)
  const value = () => JSON.parse(screen.getByLabelText('value').textContent!) as ModelValue

  it('offers only the models of the program, older ones in a group, and shows the model of the component when the step has none', () => {
    mount('claude', NONE)
    expect(options('Model')).toEqual(['Opus 5.6', 'Sonnet 5.6', 'Sonnet 4.5', 'Other model...'])
    expect(within(screen.getByLabelText('Model')).getByRole('group', { name: 'Older' })).toBeInTheDocument()
    expect(screen.getByLabelText('Model')).toHaveDisplayValue('Sonnet 5.6')
    expect(screen.getByLabelText('Effort')).toHaveDisplayValue('High')
    expect(options('Effort')).toEqual(['Low', 'Medium', 'High', 'Extra high', 'Max']) // concrete levels only
    expect(screen.getByText('claude-sonnet-5-6').parentElement).toHaveTextContent('claude-sonnet-5-6, from Coder')
  })

  it('what is chosen is set in this step; choosing the model and level of the component again sets nothing', async () => {
    const user = userEvent.setup()
    mount('claude', NONE)
    await user.selectOptions(screen.getByLabelText('Model'), 'Opus 5.6')
    expect(value()).toEqual({ model: 'claude-opus-5-6', effort: '' })
    expect(screen.getByText('claude-opus-5-6').parentElement).toHaveTextContent('claude-opus-5-6, set in this step')
    expect(screen.getByLabelText('Effort')).toHaveDisplayValue('High') // still the component's level
    await user.selectOptions(screen.getByLabelText('Effort'), 'Max')
    expect(value()).toEqual({ model: 'claude-opus-5-6', effort: 'max' })
    await user.selectOptions(screen.getByLabelText('Effort'), 'High')
    await user.selectOptions(screen.getByLabelText('Model'), 'Sonnet 5.6')
    expect(value()).toEqual(NONE)
  })

  it('a level the new model does not have is replaced, and a line says so', async () => {
    const user = userEvent.setup()
    mount('claude', { model: 'claude-opus-5-6', effort: 'xhigh' })
    await user.selectOptions(screen.getByLabelText('Model'), 'Sonnet 4.5')
    expect(options('Effort')).toEqual(['Low', 'Medium', 'High'])
    expect(screen.getByLabelText('Effort')).toHaveDisplayValue('High')
    expect(screen.getByText('Sonnet 4.5 has no such level. High is used now.')).toBeInTheDocument()
    expect(value()).toEqual({ model: 'claude-sonnet-4-5', effort: '' })
  })

  it('Codex models only; "Other model..." takes any ID', async () => {
    const user = userEvent.setup()
    mount('codex', NONE, { model: 'gpt-6-luna', effort: 'medium' })
    expect(options('Model')).toEqual(['GPT-6 Luna', 'Other model...'])
    await user.selectOptions(screen.getByLabelText('Model'), 'Other model...')
    await user.type(screen.getByLabelText('Model ID'), 'my-model')
    expect(value().model).toBe('my-model')
    expect(options('Effort')).toHaveLength(5) // unknown model: every level
  })

  it('an alias is offered only when it is the current value', () => {
    mount('claude', { model: 'opus', effort: '' })
    expect(screen.getByLabelText('Model')).toHaveDisplayValue('Opus')
    expect(screen.getByText('opus = claude-opus-5-6')).toBeInTheDocument()
  })

  it('a program without models says so', () => {
    mount('script', NONE, NONE)
    expect(screen.getByText('This program has no models.')).toBeInTheDocument()
    expect(screen.queryByLabelText('Model')).not.toBeInTheDocument()
  })

  it('a known model does not open "Other model..." when the list arrives after the first render', async () => {
    installMock({ latencyMs: 60 } as never)
    renderWith(<ModelPicker harness="claude" value={{ model: 'claude-opus-5-6', effort: '' }} base={CODER} baseTitle="Coder" onChange={() => {}} />)
    expect(screen.getByLabelText('Model')).toHaveValue('claude-opus-5-6')
    await screen.findByRole('option', { name: 'Haiku 5.5' })
    expect(screen.getByLabelText('Model')).toHaveDisplayValue('Opus 5.6')
    expect(screen.queryByLabelText('Model ID')).not.toBeInTheDocument()
  })

  it('a model that is not in the list still opens the ID field', async () => {
    installMock()
    renderWith(<ModelPicker harness="claude" value={{ model: 'my-own-model', effort: '' }} base={CODER} baseTitle="Coder" onChange={() => {}} />)
    expect(await screen.findByLabelText('Model ID')).toHaveValue('my-own-model')
    expect(screen.getByLabelText('Model')).toHaveValue('__other__')
  })
})

describe('Pipelines', () => {
  it('lists pipelines with their steps', async () => {
    renderApp('/pipelines')
    expect(await screen.findByRole('link', { name: 'Default' })).toHaveAttribute('href', '/pipelines/1')
    expect(screen.getByText('Code, Review, Approve, Pull request')).toBeInTheDocument()
    expect(screen.getByText('Plan, Code, Review, Approve, Pull request')).toBeInTheDocument()
    expect(screen.getByText('Code, your approval, then a pull request. No review.')).toBeInTheDocument() // what it does
    expect(screen.getByRole('link', { name: 'Files' })).toHaveAttribute('href', '/pipelines/files')
  })
  it('shows the steps, their settings and the YAML together, with line errors for unsupported keys', async () => {
    const user = userEvent.setup()
    renderApp('/pipelines/1')
    expect(await screen.findByRole('heading', { name: 'Default' })).toBeInTheDocument()
    expect(screen.queryByRole('img', { name: 'Diagram of Default' })).not.toBeInTheDocument()
    expect(screen.queryByText(/Version \d/)).not.toBeInTheDocument()
    expect(await screen.findByRole('list', { name: 'Pipeline steps' })).toBeInTheDocument()
    expect(screen.getByRole('group', { name: 'Settings of Code' })).toBeInTheDocument()
    const editor = screen.getByLabelText('Pipeline YAML') as HTMLTextAreaElement
    expect(editor.value).toContain('type: agent')
    expect(screen.getByRole('button', { name: 'Save pipeline' })).toBeDisabled()
    await user.type(editor, '  - {{id: shot, type: visual_test}')
    expect(await screen.findByText(/'visual_test' is not a step type/, { selector: 'li' })).toBeInTheDocument()
    expect(screen.getByText(/Line \d+:/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save pipeline' })).toBeDisabled()
  })
  it('saves a valid edit', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/pipelines/2')
    const editor = (await screen.findByLabelText('Pipeline YAML')) as HTMLTextAreaElement
    await user.type(editor, '# note')
    const save = screen.getByRole('button', { name: 'Save pipeline' })
    await waitFor(() => expect(save).toBeEnabled())
    await user.click(save)
    expect(await screen.findByText('Saved')).toBeInTheDocument()
    expect(server.pipelines[1]!.version).toBe(2)
  })
  it('handles a missing pipeline', async () => {
    renderApp('/pipelines/99')
    expect(await screen.findByText('This pipeline does not exist')).toBeInTheDocument()
  })
})

describe('Pipelines page', () => {
  it('starts from a template with no slots: 2 and a multi-line script, and the reference is one click away', async () => {
    const user = userEvent.setup()
    renderApp('/pipelines/new')
    const yaml = (await screen.findByLabelText('Pipeline YAML')) as HTMLTextAreaElement
    expect(yaml.value).not.toContain('slots: 2')
    expect(yaml.value).toContain('run: |')
    await user.click(screen.getByRole('button', { name: 'Help: YAML' }))
    expect(screen.getByRole('link', { name: /Read more/ })).toHaveAttribute('href', '/faq#pipeline-yaml')
  })
})

describe('hooks and mock handlers of the pipeline editor', () => {
  it('editing the pipeline from the form: ok, errors and cannot_edit', async () => {
    const { server } = installMock()
    const spec = structuredClone(server.pipelines[0]!.spec)
    spec.steps[0]!.model = 'claude-opus-5-6'
    const ok = await editPipeline(server.pipelines[0]!.yaml, spec)
    expect(ok.ok).toBe(true)
    expect(ok.yaml).toContain('model: claude-opus-5-6')
    expect(ok.ranges.map((r) => r.id)).toEqual(['code', 'review', 'approve', 'pr'])
    expect(ok.ranges[0]).toMatchObject({ index: 0, start: 5, end: 9 })
    // the lines of the steps that did not change stay as they are
    expect(ok.yaml.split('\n').slice(9)).toEqual(server.pipelines[0]!.yaml.split('\n').slice(8))
    const bad = await editPipeline('name: X\n\tsteps:\n', spec)
    expect(bad).toMatchObject({ ok: false, spec: null, yaml: 'name: X\n\tsteps:\n' })
    expect(bad.errors[0]).toMatchObject({ line: 2, message: 'Invalid YAML: found character that cannot start any token' })
    const flow = await editPipeline('name: X\nsteps: [{id: code, type: agent, profile: claude}]\n', spec).catch((e: unknown) => e)
    expect(isCannotEdit(flow)).toBe(true)
    expect(isCannotEdit(new Error('x'))).toBe(false)
  })

  it('validate answers with the lines of each step', async () => {
    const { server } = installMock()
    const r = server.handle('POST', '/api/pipelines/validate', { yaml: server.pipelines[1]!.yaml }).body as { ok: boolean; ranges: { id: string }[] }
    expect(r.ok).toBe(true)
    expect(r.ranges.map((x) => x.id)).toEqual(['code', 'approve', 'pr'])
    const e = server.handle('POST', '/api/pipelines/validate', { yaml: 'name: X\nsteps:\n  - {id: a, type: visual_test}\n' }).body as ValidateResponse
    expect(e.ok).toBe(false)
    expect(e.errors[0]).toMatchObject({ line: 3, step: 'a', field: 'type' })
    expect(e.errors[0]!.message).toContain("'visual_test' is not a step type")
    expect(e.ranges).toHaveLength(1)
  })
})

const refuseEdit = (body: unknown): ((m: string, p: string) => MockResponse | null) => (m, p) => (m === 'POST' && p === '/api/pipelines/edit' ? { status: 500, body } : null)
const refused = { error: 'internal', message: 'The server did not answer in this test.' }

describe('Pipelines: Save stops when the form change is not in the text', () => {
  it('an existing pipeline: no PUT with the old text, the change stays in the form, and "Try again" writes it', async () => {
    const user = userEvent.setup()
    let down = true
    const { server } = renderApp('/pipelines/1', { fail: (m, p) => (down ? refuseEdit(refused)(m, p) : null) })
    await screen.findByRole('list', { name: 'Pipeline steps' })
    await waitFor(() => expect(screen.getByTestId('yaml-band')).toBeInTheDocument())
    await waitForIt(user)
    await user.click(saveButton())
    expect(await screen.findByText('Not written to the YAML yet.')).toBeInTheDocument()
    expect(screen.getByText(/The server did not answer in this test\./)).toBeInTheDocument()
    expect(server.calls.some((c) => c.method === 'PUT')).toBe(false)
    expect(screen.getByLabelText('If a worker disappears')).toHaveValue('wait')
    down = false
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    await waitFor(() => expect((screen.getByLabelText('Pipeline YAML') as HTMLTextAreaElement).value).toContain('on_node_lost: wait'))
    expect(screen.queryByText('Not written to the YAML yet.')).not.toBeInTheDocument()
    await user.click(saveButton())
    expect(await screen.findByText('Saved')).toBeInTheDocument()
  })

  it('a new pipeline: no POST, and the page stays so the note is not lost', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/pipelines/new', { fail: refuseEdit(refused) })
    await screen.findByRole('list', { name: 'Pipeline steps' })
    await waitFor(() => expect(screen.getByRole('button', { name: 'Create pipeline' })).toBeEnabled())
    await waitForIt(user)
    await user.click(screen.getByRole('button', { name: 'Create pipeline' }))
    expect(await screen.findByText('Not written to the YAML yet.')).toBeInTheDocument()
    expect(server.calls.some((c) => c.method === 'POST' && c.path === '/api/pipelines')).toBe(false)
    expect(screen.getByLabelText('Pipeline YAML')).toBeInTheDocument()
  })

  it('"Saved" shows beside the Save button, at the top', async () => {
    const user = userEvent.setup()
    renderApp('/pipelines/1')
    await screen.findByRole('list', { name: 'Pipeline steps' })
    await waitFor(() => expect(screen.getByTestId('yaml-band')).toBeInTheDocument())
    await waitForIt(user)
    await user.click(screen.getByRole('button', { name: 'Save pipeline' }))
    const saved = await screen.findByText('Saved')
    expect(saved.closest('.page-actions')).not.toBeNull()
  })
})

describe('Pipelines: unsaved work asks before a link is followed', () => {
  afterEach(() => vi.unstubAllGlobals())
  const menu = (name: string) => within(screen.getByRole('navigation', { name: 'Main' })).getByRole('link', { name })

  it('nothing is asked while nothing is changed', async () => {
    const user = userEvent.setup()
    const confirm = vi.fn(() => false)
    vi.stubGlobal('confirm', confirm)
    renderApp('/pipelines/1')
    await screen.findByRole('list', { name: 'Pipeline steps' })
    await user.click(menu('Agents'))
    expect(confirm).not.toHaveBeenCalled()
  })

  it('a change in the form asks first, and "Cancel" keeps the page', async () => {
    const user = userEvent.setup()
    const confirm = vi.fn(() => false)
    vi.stubGlobal('confirm', confirm)
    renderApp('/pipelines/1')
    await screen.findByRole('list', { name: 'Pipeline steps' })
    await waitFor(() => expect(screen.getByTestId('yaml-band')).toBeInTheDocument())
    await waitForIt(user)
    await user.click(menu('Agents'))
    expect(confirm).toHaveBeenCalledTimes(1)
    expect(screen.getByLabelText('Pipeline YAML')).toBeInTheDocument() // still here
  })

  it('a new pipeline is not "changed" until it differs from the template', async () => {
    const user = userEvent.setup()
    const confirm = vi.fn(() => false)
    vi.stubGlobal('confirm', confirm)
    renderApp('/pipelines/new')
    await screen.findByRole('list', { name: 'Pipeline steps' })
    await user.click(menu('Agents'))
    expect(confirm).not.toHaveBeenCalled()
  })
})

const yamlCss = css('yaml')

describe('Styles of the pipeline page', () => {
  it('the YAML text is painted above the band of the selected step', () => {
    expect(rule(yamlCss, '.yaml-pre')).toMatch(/position:\s*relative/)
    expect(rule(yamlCss, '.yaml-pre')).toMatch(/z-index:\s*1/)
    expect(rule(yamlCss, '.yaml-band')).toMatch(/z-index:\s*0/)
  })

  it('the YAML is a third column from 1280 px, stays in view there, and stands below at full width when there is less room', () => {
    expect(rule(yamlCss, '.pipeline-yaml')).toMatch(/position:\s*sticky/)
    const steps = css('pipelines')
    expect(steps).toMatch(/max-width: 1279px\) \{\s*\.step-editor\.is-page\.has-side \{\s*grid-template-columns: minmax\(0, 1fr\)/)
    expect(steps).toMatch(/@media \(min-width: 1280px\) \{\s*\.step-editor\.is-page\.has-side \{\s*grid-template-columns: 260px minmax\(400px, 1fr\) minmax\(380px, 1\.2fr\)/)
  })

  it('the list of steps scrolls inside itself, so 40 steps do not push the settings away', () => {
    const list = rule(css('pipelines'), '.step-scroll')
    expect(list).toMatch(/max-height:\s*calc\(100vh - 200px\)/)
    expect(list).toMatch(/overflow-y:\s*auto/)
  })

  it('form spacing: the model picker has a gap', () => {
    expect(rule(css('pipelines'), '.model-picker')).toMatch(/gap:\s*12px/)
  })
})
