// The pipeline editor of round 3: one state in the form and in the YAML that may be wrong for a while, the list of steps,
// tags, slots, errors at their fields. Against the mock API. Older behaviour: pipelines2.test.tsx.
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { vi } from 'vitest'
import { renderApp } from '../test-utils'
import type { Spec, Worker } from '../api/types'
import { MockServer } from '../mock/server'

// these pages are large (40 steps with their settings), and the machine may be busy with other test files
vi.setConfig({ testTimeout: 30_000 })

type User = ReturnType<typeof userEvent.setup>
const list = () => screen.getByRole('list', { name: 'Pipeline steps' })
const names = () => [...list().querySelectorAll('.step-name')].map((n) => n.textContent)
const row = (id: string) => list().querySelector(`[data-step="${id}"]`) as HTMLElement
const rowButton = (id: string) => row(id).querySelector('.step-select') as HTMLButtonElement
const note = () => document.querySelector('.step-note') as HTMLElement
const yaml = () => (screen.getByLabelText('Pipeline YAML') as HTMLTextAreaElement).value
const typeYaml = (text: string) => fireEvent.change(screen.getByLabelText('Pipeline YAML'), { target: { value: text } })
const saveButton = () => screen.getByRole('button', { name: 'Save pipeline' })
const edits = (server: MockServer) => server.calls.filter((c) => c.method === 'POST' && c.path === '/api/pipelines/edit').map((c) => (c.body as { spec: Spec }).spec)
const more = async (user: User) => {
  const b = screen.getByRole('button', { name: /^More/ })
  if (b.getAttribute('aria-expanded') === 'false') await user.click(b)
}
async function open(id: number | 'new', opts: Parameters<typeof renderApp>[1] = {}) {
  localStorage.setItem('farm.yaml', 'show')
  const user = userEvent.setup()
  const r = renderApp(`/pipelines/${id}`, { seed: 'demo', ...opts })
  await screen.findByRole('list', { name: 'Pipeline steps' })
  await waitFor(() => expect(screen.getByText('Valid')).toBeInTheDocument())
  return { user, ...r }
}
/** a window of this width; jsdom has no matchMedia */
function width(px: number) {
  vi.stubGlobal('innerWidth', px)
}
beforeEach(() => localStorage.clear())
afterEach(() => {
  localStorage.clear()
  vi.unstubAllGlobals()
})

describe('form and YAML are one state, also while a rule is broken', () => {
  it('a change that breaks a rule stays in the form and in the YAML, with its error at the field; only Save is blocked', async () => {
    const { user } = await open(1)
    await user.click(screen.getByRole('button', { name: /^Pipeline settings/ }))
    await user.clear(screen.getByLabelText('Name'))
    await waitFor(() => expect(yaml()).toMatch(/^name: ""/))
    expect(screen.getByLabelText('Name')).toHaveValue('')
    const field = screen.getByLabelText('Name').closest('.field') as HTMLElement
    expect(within(field).getByRole('alert')).toHaveTextContent('The pipeline needs a name.')
    expect(saveButton()).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Fix 1 problem to save.' })).toBeInTheDocument()
    expect(within(screen.getByRole('button', { name: /^Pipeline settings/ })).getByText('1 problem')).toBeInTheDocument()
    // nothing is locked, and typing in the YAML afterwards keeps it
    typeYaml(`${yaml()}# a note\n`)
    await waitFor(() => expect(screen.getByText('1 problem', { selector: '.card-note' })).toBeInTheDocument(), { timeout: 2000 })
    expect(screen.getByLabelText('Name')).toHaveValue('')
    await user.type(screen.getByLabelText('Name'), 'Mine')
    await waitFor(() => expect(yaml()).toContain('name: Mine'))
    expect(yaml()).toContain('# a note')
    await waitFor(() => expect(saveButton()).toBeEnabled())
  })

  it('a rule broken in the YAML shows at the field of the form, and the form repairs it', async () => {
    const { user } = await open(1)
    typeYaml(yaml().replace('max: 2', 'max: 40'))
    await waitFor(() => expect(within(row('review')).getByText('1 problem')).toBeInTheDocument(), { timeout: 2000 })
    await user.click(screen.getByRole('button', { name: 'Fix 1 problem to save.' })) // goes there
    expect(screen.getByRole('group', { name: 'Settings of Review' })).toBeInTheDocument()
    const times = screen.getByLabelText('Times')
    expect(times).toHaveValue('40')
    expect(within(times.closest('.field') as HTMLElement).getByRole('alert')).toHaveTextContent("'max' must be a whole number from 1 to 10.")
    await user.clear(times)
    await user.type(times, '4')
    await waitFor(() => expect(yaml()).toContain('max: 4}'))
    await waitFor(() => expect(saveButton()).toBeEnabled())
  })

  it('an unknown component from the YAML is shown at its field', async () => {
    await open(1)
    typeYaml(yaml().replace('type: agent', 'type: agent\n    component: coder-9'))
    const select = screen.getByLabelText('Component')
    await waitFor(() => expect(select).toHaveDisplayValue('coder-9 (does not exist)'), { timeout: 2000 })
    expect(within(select.closest('.field') as HTMLElement).getByRole('alert')).toHaveTextContent('The component coder-9 does not exist.')
  })

  it('an error of a field that this step does not have stands at the top of its settings', async () => {
    const { user } = await open(1)
    typeYaml(yaml().replace('type: approval', 'type: approval\n    slots: 3'))
    await user.click(rowButton('approve'))
    expect(await within(screen.getByRole('group', { name: 'Settings of Approve' })).findByText("'slots' cannot be set on a approval step.", undefined, { timeout: 2000 })).toBeInTheDocument()
  })

  it('a form change made while the YAML cannot be read waits, and is written when it can', async () => {
    const { user } = await open(1)
    const good = yaml()
    await user.type(screen.getByLabelText('Extra instructions'), 'x')
    typeYaml(`${good}color: red\n`) // before the 250 ms are over
    await screen.findByText(/Your last change in the form is written then/, undefined, { timeout: 2000 })
    expect(screen.getByLabelText('Extra instructions')).toHaveValue('x')
    typeYaml(`${good}# better\n`)
    await waitFor(() => expect(yaml()).toContain('prompt: x'), { timeout: 3000 })
    expect(yaml()).toContain('# better')
  })

  it('text typed in the YAML while a form change waits is not overwritten', async () => {
    const { user } = await open(1, { latencyMs: 50 })
    await user.type(screen.getByLabelText('Extra instructions'), 'x')
    typeYaml(yaml().replace('max: 2', 'max: 5'))
    await waitFor(() => expect(yaml()).toContain('prompt: x'), { timeout: 3000 })
    expect(yaml()).toContain('max: 5')
  })

  it('warnings stand under the settings and never block saving', async () => {
    const { user } = await open(1)
    await user.click(rowButton('approve'))
    await user.keyboard('{Delete}')
    const box = await screen.findByRole('region', { name: 'Warnings' })
    expect(within(box).getByText('1 warning')).toBeInTheDocument()
    expect(within(box).getByText(/'Pull request' runs without your approval/)).toBeInTheDocument()
    await waitFor(() => expect(saveButton()).toBeEnabled())
  })
})

describe('texts that cannot be a value', () => {
  it('letters in slots stay in the field with the reason, survive another step, and count for Save', async () => {
    const { user, server } = await open(1)
    await more(user)
    const slots = () => screen.getByLabelText('Slots')
    await user.clear(slots())
    await user.type(slots(), 'two')
    expect(slots()).toHaveValue('two')
    expect(screen.getByText('Use a whole number from 1 to 64.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Fix 1 problem to save.' })).toBeInTheDocument()
    await user.click(rowButton('review'))
    expect(slots()).toHaveValue('1')
    expect(within(row('code')).getByText('1 problem')).toBeInTheDocument()
    typeYaml(`${yaml()}# elsewhere\n`)
    await user.click(rowButton('code'))
    expect(slots()).toHaveValue('two')
    expect(edits(server)).toHaveLength(0)
    await user.clear(slots())
    await user.type(slots(), '3')
    await waitFor(() => expect(yaml()).toContain('slots: 3'), { timeout: 3000 })
    await waitFor(() => expect(saveButton()).toBeEnabled())
  })

  it('a 0 typed over a valid number stays in the field and is not sent', async () => {
    const { user, server } = await open(1)
    await more(user)
    const slots = screen.getByLabelText('Slots')
    await user.clear(slots)
    await user.type(slots, '0')
    expect(slots).toHaveValue('0')
    expect(screen.getByText('Use a whole number from 1 to 64.')).toBeInTheDocument()
    await new Promise((r) => setTimeout(r, 400))
    expect(edits(server)).toHaveLength(0)
    expect(yaml()).not.toContain('slots')
    expect(saveButton()).toBeDisabled()
  })

  it('a number below 1 in the YAML is sent back unchanged when another field changes, and 1 repairs it', async () => {
    const { user, server } = await open(1)
    typeYaml(yaml().replace('type: agent', 'type: agent\n    slots: -3 # why'))
    await waitFor(() => expect(within(row('code')).getByText('1 problem')).toBeInTheDocument(), { timeout: 2000 })
    const slots = await screen.findByLabelText('Slots') // "More" opened by itself
    expect(slots).toHaveValue('0')
    expect(within(slots.closest('.field') as HTMLElement).getByRole('alert')).toHaveTextContent('slots must be 1 or more')
    await user.type(screen.getByLabelText('Extra instructions'), 'x')
    await waitFor(() => expect(edits(server).at(-1)?.steps[0]).toMatchObject({ prompt: 'x', slots: 0 }))
    await user.clear(slots)
    await user.type(slots, '1')
    await waitFor(() => expect(edits(server).at(-1)?.steps[0]!.slots).toBe(1))
    await waitFor(() => expect(saveButton()).toBeEnabled())
  })

  it('a number above the limit is a number: the YAML gets it and the rule answers', async () => {
    const { user } = await open(1)
    await more(user)
    await user.type(screen.getByLabelText('Slots'), '00')
    await waitFor(() => expect(yaml()).toContain('slots: 100'))
    expect(within(screen.getByLabelText('Slots').closest('.field') as HTMLElement).getByRole('alert')).toHaveTextContent('slots must be a whole number from 1 to 64')
  })
})

describe('slots', () => {
  it('takes any number or the whole worker, names the largest worker and warns when none is large enough', async () => {
    const { user, server } = await open(1)
    server.workers.forEach((w) => (w.status === 'offline' ? null : (w.slots_total = Math.min(w.slots_total, 4))))
    await more(user)
    expect(screen.getByText(/^Largest worker: \d+ slots? \(.+\)$/)).toBeInTheDocument()
    const slots = screen.getByLabelText('Slots')
    await user.clear(slots)
    await user.type(slots, '60')
    expect(screen.getByText('No connected worker has 60 slots. The task would wait.')).toBeInTheDocument()
    await waitFor(() => expect(saveButton()).toBeEnabled()) // only a warning
    await user.click(screen.getByRole('checkbox', { name: 'Whole worker' }))
    await waitFor(() => expect(yaml()).toContain('slots: all'))
    expect(slots).toHaveValue('')
    await user.type(slots, '2')
    expect(screen.getByRole('checkbox', { name: 'Whole worker' })).not.toBeChecked()
    await user.keyboard('{ArrowUp}')
    expect(slots).toHaveValue('3')
  })
  it('says when no worker is connected', async () => {
    const { user } = await open(1, { seed: 'full', fail: (m, p) => (m === 'GET' && p === '/api/workers' ? { status: 200, body: [] } : null) })
    await more(user)
    expect(await screen.findByText('No worker is connected.')).toBeInTheDocument()
  })
})

describe('skills and secrets as tags', () => {
  it('a skill is chosen from the list; a text that fits nothing stays with the reason', async () => {
    const { user } = await open(1)
    await more(user)
    const skills = screen.getByLabelText('Skills')
    await user.click(skills)
    expect(within(screen.getByRole('listbox')).getByRole('option')).toHaveTextContent('go-stylepayments')
    await user.type(skills, 'rust')
    expect(screen.getByText("There is no skill 'rust'. Choose one from the list.")).toBeInTheDocument()
    await user.keyboard('{Enter}')
    await user.tab()
    expect(skills).toHaveValue('rust')
    expect(screen.queryByRole('button', { name: 'Remove rust' })).not.toBeInTheDocument()
    expect(saveButton()).toBeDisabled()
    await user.clear(skills)
    await user.type(skills, 'go')
    expect(screen.queryByText(/There is no skill/)).not.toBeInTheDocument()
    await user.keyboard('{Enter}')
    expect(screen.getByRole('button', { name: 'Remove go-style' })).toBeInTheDocument()
    expect(skills).toHaveValue('')
    await waitFor(() => expect(yaml()).toContain('skills: [go-style]'))
    expect(screen.getByRole('button', { name: /^More/ })).toHaveTextContent('1 skill, 2 helpers, 1 slot, no secrets')
  })

  it('a secret with a Cyrillic first letter says what is wrong and never becomes a tag', async () => {
    const { user, server } = await open(1)
    await more(user)
    const secrets = screen.getByLabelText('Secrets')
    await user.type(secrets, '\u0410123')
    expect(screen.getByText(/starting with a letter, for example STRIPE_KEY\. The first character is not a Latin letter\./)).toBeInTheDocument()
    await user.keyboard('{Enter}')
    await user.click(rowButton('review'))
    await user.click(rowButton('code'))
    expect(screen.getByLabelText('Secrets')).toHaveValue('\u0410123')
    expect(edits(server)).toHaveLength(0)
    expect(saveButton()).toBeDisabled()
  })

  it('a new secret name is written in capitals, added with Enter, and marked as not saved', async () => {
    const { user } = await open(1)
    await more(user)
    const secrets = screen.getByLabelText('Secrets')
    await user.type(secrets, 'my_key')
    expect(secrets).toHaveValue('MY_KEY')
    expect(within(screen.getByRole('listbox')).getByRole('option')).toHaveTextContent('Use a new name: MY_KEY')
    await user.tab()
    expect(screen.getByText('Press Enter to add MY_KEY, or clear the field.')).toBeInTheDocument()
    await user.click(secrets)
    await user.keyboard('{Enter}')
    expect(screen.getByText('MY_KEY is not saved yet. Add it in Project, Settings, Secrets.')).toBeInTheDocument()
    expect(screen.getByText('The agent in this step can read its secrets. Use test keys only.')).toBeInTheDocument()
    await waitFor(() => expect(yaml()).toContain('secrets: [MY_KEY]'))
    await waitFor(() => expect(saveButton()).toBeEnabled()) // amber, not an error
    // the note about test keys stays when "More" is closed
    await user.click(screen.getByRole('button', { name: /^More/ }))
    expect(screen.getByText('The agent in this step can read its secrets. Use test keys only.')).toBeInTheDocument()
  })

  it('known secrets show their projects; Backspace goes to the last tag and removes it', async () => {
    const { user } = await open(1)
    await more(user)
    const secrets = screen.getByLabelText('Secrets')
    await user.type(secrets, 'dep')
    await user.click(screen.getByRole('option', { name: /DEPLOY_TOKEN/ }))
    expect(screen.queryByText(/is not saved yet/)).not.toBeInTheDocument()
    expect(secrets).toHaveFocus()
    await user.keyboard('{Backspace}')
    expect(screen.getByRole('button', { name: 'Remove DEPLOY_TOKEN' })).toHaveFocus()
    await user.keyboard('{Backspace}')
    expect(screen.queryByRole('button', { name: 'Remove DEPLOY_TOKEN' })).not.toBeInTheDocument()
    expect(secrets).toHaveFocus()
  })

  it('names from the YAML that exist nowhere: "More" opens, the skill is red', async () => {
    const { user } = await open(1)
    expect(screen.getByRole('button', { name: /^More/ })).toHaveAttribute('aria-expanded', 'false')
    typeYaml(yaml().replace('type: agent', 'type: agent\n    skills: [nowhere]'))
    expect(await screen.findByText('No project has the skill nowhere.', undefined, { timeout: 2000 })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^More/ })).toHaveAttribute('aria-expanded', 'true')
    await user.click(screen.getByRole('button', { name: 'Remove nowhere' }))
    await waitFor(() => expect(yaml()).not.toContain('nowhere'))
  })
})

describe('the list of steps', () => {
  it('removes Approve and Pull request, and Undo brings the text back with its comments', async () => {
    const { user } = await open(1)
    typeYaml(yaml().replace('type: approval', 'type: approval # you decide'))
    await waitFor(() => expect(screen.getByText('Valid')).toBeInTheDocument(), { timeout: 2000 })
    await new Promise((r) => setTimeout(r, 500))
    const text = yaml()
    await user.click(screen.getByRole('button', { name: 'Remove Approve' }))
    expect(names()).toEqual(['Code', 'Review', 'Pull request'])
    expect(note()).toHaveTextContent('Approve removed.')
    await waitFor(() => expect(yaml()).not.toContain('approval #'))
    await user.click(screen.getByRole('button', { name: 'Undo' }))
    expect(names()).toEqual(['Code', 'Review', 'Approve', 'Pull request'])
    await waitFor(() => expect(yaml()).toBe(text))
    await user.click(screen.getByRole('button', { name: 'Remove Pull request' }))
    expect(names()).toEqual(['Code', 'Review', 'Approve'])
    await waitFor(() => expect(saveButton()).toBeEnabled())
  })

  it('Undo is offered until the next change', async () => {
    const { user } = await open(1)
    await user.click(screen.getByRole('button', { name: 'Remove Review' }))
    expect(screen.getByRole('button', { name: 'Undo' })).toBeInTheDocument()
    await user.type(screen.getByLabelText('Extra instructions'), 'x')
    expect(screen.queryByRole('button', { name: 'Undo' })).not.toBeInTheDocument()
  })

  it('one step: it cannot be removed, but everything can be added', async () => {
    const { user } = await open(5)
    expect(names()).toEqual(['Research'])
    await user.click(screen.getByRole('button', { name: 'Remove Research' }))
    expect(note()).toHaveTextContent('A pipeline needs at least one step that does work.')
    expect(names()).toEqual(['Research'])
    await user.click(screen.getByRole('button', { name: 'Add a step' }))
    await user.click(screen.getByRole('menuitem', { name: /^Approval/ }))
    expect(names()).toEqual(['Research', 'Approve'])
    expect(rowButton('approve')).toHaveFocus()
    expect(screen.getByRole('group', { name: 'Settings of Approve' })).toBeInTheDocument()
  })

  it('the menu has the components that are switched on and the steps without an agent; a second pull request says why not', async () => {
    const { user } = await open(1)
    await user.click(screen.getByRole('button', { name: 'Add a step' }))
    const items = screen.getAllByRole('menuitem')
    expect(items.map((i) => i.querySelector('.strong')!.textContent)).toEqual(['Planner', 'Coder', 'Reviewer', 'Tester', 'Analyst', 'Coder 2.0', 'Script check', 'Approval', 'Pull request'])
    expect(items[0]).toHaveFocus()
    expect(items.at(-1)).toHaveTextContent('This pipeline already has one.')
    await user.click(items.at(-1)!)
    expect(names()).toHaveLength(4)
    await user.keyboard('{ArrowUp}')
    expect(items.at(-2)).toHaveFocus()
    await user.keyboard('{Escape}')
    expect(screen.getByRole('button', { name: 'Add a step' })).toHaveFocus()
    // an own component is named in the YAML, a built-in one is not
    await user.click(screen.getByRole('button', { name: 'Add a step' }))
    await user.click(screen.getByRole('menuitem', { name: /^Coder 2\.0/ }))
    expect(names()).toEqual(['Code', 'Coder 2.0', 'Review', 'Approve', 'Pull request'])
    await waitFor(() => expect(yaml()).toContain('component: coder-2'))
    expect(yaml()).toContain('subagents: [researcher, adviser]')
  })

  it('after "Pipeline settings" a step is added at the start', async () => {
    const { user } = await open(1)
    await user.click(screen.getByRole('button', { name: /^Pipeline settings/ }))
    await user.click(screen.getByRole('button', { name: 'Add a step' }))
    await user.click(screen.getByRole('menuitem', { name: /^Planner/ }))
    expect(names()[0]).toBe('Planner')
  })

  it('more than 8 components: the menu gets a filter', async () => {
    const many = new MockServer({ seed: 'full' })
    for (let i = 1; i <= 5; i++) many.agents.set(null, `mine-${i}`, { kind: 'component', step_type: 'agent', title: `Mine ${i}`, description: 'x', instructions: 'x' })
    const { user } = await open(1, { fail: (m, p) => (m === 'GET' && p === '/api/agents' ? many.handle(m, p, undefined) : null) })
    await user.click(screen.getByRole('button', { name: 'Add a step' }))
    const find = await screen.findByRole('searchbox', { name: 'Find a step to add' }, { timeout: 3000 })
    await user.type(find, 'mine 4{Enter}')
    expect(names()).toContain('Mine 4')
  })

  it('only the keyboard: one tab stop, arrows choose, Alt moves, Delete removes, Enter goes to the settings', async () => {
    const { user } = await open(7)
    expect(names()).toHaveLength(10)
    expect(document.querySelectorAll('.step-list .step-select[tabindex="0"]')).toHaveLength(1)
    rowButton('plan').focus()
    await user.keyboard('{ArrowDown}{ArrowDown}')
    expect(rowButton('code')).toHaveFocus()
    expect(screen.getByRole('group', { name: 'Settings of Code' })).toBeInTheDocument()
    await user.keyboard('{End}')
    expect(rowButton('pr')).toHaveFocus()
    await user.keyboard('{Home}')
    expect(screen.getByRole('button', { name: /^Pipeline settings/ })).toHaveFocus()
    await user.keyboard('{ArrowDown}{Alt>}{ArrowDown}{/Alt}')
    expect(names().slice(0, 2)).toEqual(['Agree on the plan', 'Plan'])
    expect(note()).toHaveTextContent('Plan moved to position 2 of 10.')
    expect(rowButton('plan')).toHaveFocus()
    await user.keyboard('{Delete}')
    expect(names()).toHaveLength(9)
    expect(rowButton('code')).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(screen.getByLabelText('Step name')).toHaveFocus()
    await user.keyboard('{Delete}{Backspace}') // in a text field these keys edit the text
    expect(names()).toHaveLength(9)
  })

  it('a way back that a move breaks is repaired and announced', async () => {
    const { user } = await open(1)
    rowButton('review').focus()
    await user.click(rowButton('review'))
    await user.keyboard('{Alt>}{ArrowUp}{/Alt}')
    expect(names().slice(0, 2)).toEqual(['Review', 'Code'])
    expect(within(note()).getByRole('status')).toHaveTextContent('Review moved to position 1 of 4. Review no longer goes back.')
    expect(screen.getByLabelText('If it asks for changes')).toHaveDisplayValue('Stop the task')
    await user.click(screen.getByRole('button', { name: 'Undo' }))
    expect(within(row('review')).getByText('back to Code, 2x')).toBeInTheDocument()
  })

  it('works with 40 steps: add, move, remove', async () => {
    const { user, server } = await open(8)
    expect(names()).toHaveLength(40)
    await user.click(rowButton('pr'))
    await user.keyboard('{Alt>}{ArrowUp}{/Alt}')
    expect(note()).toHaveTextContent('Pull request moved to position 39 of 40.')
    await user.click(rowButton('code-6'))
    await user.keyboard('{Backspace}')
    expect(names()).toHaveLength(39)
    expect(note()).toHaveTextContent('Export removed. Test Export now goes back to Import. Review Export now goes back to Import.')
    await user.click(screen.getByRole('button', { name: 'Add a step' }))
    await user.click(screen.getByRole('menuitem', { name: /^Script check/ }))
    expect(names()).toHaveLength(40)
    await waitFor(() => expect(edits(server).at(-1)?.steps).toHaveLength(40))
  })
})

describe('the settings of a step', () => {
  it('chooses the component; the built-in one is not written', async () => {
    const { user } = await open(1)
    const select = screen.getByLabelText('Component')
    expect(within(select).getAllByRole('option').map((o) => o.textContent)).toEqual(['Coder', 'Analyst', 'Coder 2.0'])
    await user.selectOptions(select, 'Coder 2.0')
    await waitFor(() => expect(yaml()).toContain('component: coder-2'))
    expect(within(row('code')).getByText(/^Coder 2\.0, /)).toBeInTheDocument()
    await user.selectOptions(select, 'Coder')
    await waitFor(() => expect(yaml()).not.toContain('component'))
  })

  it('an emptied step name shows the usual one when the field is left, not while typing', async () => {
    const { user } = await open(1)
    const name = screen.getByLabelText('Step name')
    await user.clear(name)
    await new Promise((r) => setTimeout(r, 400))
    expect(name).toHaveValue('')
    await user.type(name, 'Write')
    await waitFor(() => expect(yaml()).toContain('name: Write'))
    await user.clear(name)
    await user.tab()
    expect(name).toHaveValue('Code')
  })

  it('every earlier agent step can be chosen for the way back, with a number', async () => {
    const { user } = await open(8)
    await user.click(rowButton('review-3'))
    const back = screen.getByLabelText('If it asks for changes')
    expect(within(back).getAllByRole('option').map((o) => o.textContent)).toEqual(['Back to Schema', 'Back to Store', 'Back to API', 'Stop the task'])
    await user.selectOptions(back, 'Back to Schema')
    await waitFor(() => expect(yaml()).toMatch(/id: review-3[^\n]*goto: code-1, max: 2/))
  })

  it('"Runs with" is a question only when there is more than one program, or an unknown one', async () => {
    const all = new MockServer({ seed: 'full' }).handle('GET', '/api/workers', undefined).body as Worker[]
    const one = all.map((w) => ({ ...w, profiles: w.profiles.filter((x) => x.name === 'claude') }))
    await open(1, { fail: (m, p) => (m === 'GET' && p === '/api/workers' ? { status: 200, body: one } : null) })
    await waitFor(() => expect(screen.getByLabelText('Model')).toHaveDisplayValue('Sonnet 5.6'))
    expect(screen.queryByLabelText('Runs with')).not.toBeInTheDocument()
    typeYaml(yaml().replace('profile: claude', 'profile: gemini'))
    expect(await screen.findByLabelText('Runs with', undefined, { timeout: 2000 })).toHaveDisplayValue('gemini')
    expect(screen.getByText('No worker has "gemini". The task would wait.')).toBeInTheDocument()
  })

  it('no choice of a model or an effort is called "default"', async () => {
    const { user } = await open(7)
    for (const id of ['plan', 'code', 'look', 'review', 'docs']) {
      await user.click(rowButton(id))
      for (const label of ['Model', 'Effort']) for (const o of within(screen.getByLabelText(label)).getAllByRole('option')) expect(o).not.toHaveTextContent(/default/i)
    }
    expect(document.body).not.toHaveTextContent(/worker's default/i)
  })
})

describe('the YAML pane', () => {
  it('is hidden at first below 1280 px, and the choice is remembered', async () => {
    width(1279)
    const user = userEvent.setup()
    renderApp('/pipelines/1')
    await screen.findByRole('list', { name: 'Pipeline steps' })
    expect(screen.queryByLabelText('Pipeline YAML')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Show YAML' }))
    expect(screen.getByLabelText('Pipeline YAML')).toBeInTheDocument()
    expect(localStorage.getItem('farm.yaml')).toBe('show')
  })
  it('is shown at first from 1280 px; a remembered choice wins', async () => {
    width(1280)
    renderApp('/pipelines/1')
    expect(await screen.findByLabelText('Pipeline YAML')).toBeInTheDocument()
  })
  it('stays hidden from 1280 px when it was hidden before', async () => {
    width(1440)
    localStorage.setItem('farm.yaml', 'hide')
    renderApp('/pipelines/1')
    expect(await screen.findByRole('button', { name: 'Show YAML' })).toBeInTheDocument()
    expect(screen.queryByLabelText('Pipeline YAML')).not.toBeInTheDocument()
  })
})

describe('on a phone', () => {
  it('the settings open under the row, one at a time', async () => {
    width(390)
    const user = userEvent.setup()
    renderApp('/pipelines/1')
    await screen.findByRole('list', { name: 'Pipeline steps' })
    expect(rowButton('code')).toHaveAttribute('aria-expanded', 'true')
    expect(within(row('code')).getByRole('group', { name: 'Settings of Code' })).toBeInTheDocument()
    await user.click(rowButton('review'))
    expect(rowButton('code')).toHaveAttribute('aria-expanded', 'false')
    expect(within(row('review')).getByRole('group', { name: 'Settings of Review' })).toBeInTheDocument()
    await user.click(rowButton('review'))
    expect(rowButton('review')).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByRole('group', { name: /^Settings of/ })).not.toBeInTheDocument()
  })
})
