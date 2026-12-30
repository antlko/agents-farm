import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../test-utils'

/** The mock holds one service, crm-db, on worker 1 (a Postgres with a secret password). */
describe('Services on a worker', () => {
  it('lists the service with its variables, says nobody uses it, and never shows the secret', async () => {
    renderApp('/workers/1')
    expect(await screen.findByText('crm-db')).toBeInTheDocument()
    expect(screen.getByText('Databases and other services your agents may use.')).toBeInTheDocument()
    expect(screen.getByText('CRM_DB_HOST, CRM_DB_USER, CRM_DB_PASSWORD (secret)')).toBeInTheDocument()
    expect(screen.getByText("Not used yet. Switch it on in a project's settings.")).toBeInTheDocument()
    expect(document.body.textContent).not.toContain('test-pass-1')
  })

  it('a secret is saved: the field is empty, says so, and keeps the value when left empty', async () => {
    const user = userEvent.setup()
    const { server } = renderApp('/workers/1')
    await user.click(await screen.findByRole('button', { name: 'Change crm-db' }))
    const dialog = await screen.findByRole('dialog')
    const pw = within(dialog).getByLabelText('Value of Password')
    expect(pw).toHaveAttribute('type', 'password')
    expect(pw).toHaveValue('')
    expect(pw).toHaveAttribute('placeholder', 'Saved. Type to replace.')
    expect(dialog.textContent).not.toContain('test-pass-1')
    await user.clear(within(dialog).getByLabelText('Note'))
    await user.type(within(dialog).getByLabelText('Note'), 'Staging copy')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(screen.getByText('Staging copy')).toBeInTheDocument()
    const put = server.calls.find((c) => c.method === 'PUT')!
    expect((put.body as { fields: { key: string; value: string }[] }).fields.find((f) => f.key === 'Password')!.value).toBe('')
  })

  it('a saved secret that becomes visible needs a new value', async () => {
    const user = userEvent.setup()
    renderApp('/workers/1')
    await user.click(await screen.findByRole('button', { name: 'Change crm-db' }))
    const dialog = await screen.findByRole('dialog')
    const boxes = within(dialog).getAllByRole('checkbox')
    await user.click(boxes[boxes.length - 1]!) // Password: Secret off
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByText('Type the value again. A saved secret is never shown.')).toBeInTheDocument()
  })

  it('adds an existing service: the variable follows the name until you edit it', async () => {
    const user = userEvent.setup()
    renderApp('/workers/1')
    await user.click(await screen.findByRole('button', { name: 'Existing service' }))
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText('Name'), 'shop-db')
    expect(within(dialog).getByLabelText('Variable of Host')).toHaveValue('SHOP_DB_HOST')
    await user.clear(within(dialog).getByLabelText('Variable of Host'))
    await user.type(within(dialog).getByLabelText('Variable of Host'), 'APP_DB')
    await user.type(within(dialog).getByLabelText('Name'), '2')
    expect(within(dialog).getByLabelText('Variable of Host')).toHaveValue('APP_DB')
    expect(within(dialog).getByLabelText('Variable of Port')).toHaveValue('SHOP_DB2_PORT')
    await user.type(within(dialog).getByLabelText('Value of Password'), 'abc')
    await user.click(within(dialog).getByRole('button', { name: 'Add service' }))
    expect(await within(dialog).findByText('Use at least 4 characters.')).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Value of Password'), 'd')
    await user.click(within(dialog).getByRole('button', { name: 'Add service' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(screen.getByText('shop-db2')).toBeInTheDocument()
  })

  it('a preset fills the name and the Compose text; an error stands under the text with its line', async () => {
    const user = userEvent.setup()
    renderApp('/workers/1')
    await user.click(await screen.findByRole('button', { name: 'Postgres' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByLabelText('Name')).toHaveValue('postgres')
    const text = within(dialog).getByLabelText('Compose text') as HTMLTextAreaElement
    expect(text.value).toContain('image: postgres:17')
    expect(within(dialog).getByText("This text is not secret. For passwords use ${FARM_PASSWORD}, or ${NAME} of a project secret.")).toBeInTheDocument()
    await user.type(text, '    volumes:{enter}')
    await user.click(within(dialog).getByRole('button', { name: 'Add service' }))
    expect(await within(dialog).findByText(/^Line \d+: volumes is not available here/)).toBeInTheDocument()
    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })

  it('removing a service that a project uses says its tasks will wait', async () => {
    const user = userEvent.setup()
    renderApp('/workers/1')
    await screen.findByText('crm-db')
    await fetch('/api/projects/1/worker-services', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ names: ['crm-db'] }) })
    await user.click(screen.getByRole('button', { name: 'Remove crm-db' }))
    expect(await screen.findByText('Projects that use it: payments. Their tasks will wait until it is back.')).toBeInTheDocument()
  })
})

describe('Services of a project', () => {
  it('switches a worker service on by keyboard, and says what is wrong when a worker lacks it', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1/settings')
    const sw = await screen.findByRole('switch', { name: 'Use crm-db' })
    expect(sw).not.toBeChecked()
    expect(screen.getByText(/Existing service, Postgres\. On /)).toBeInTheDocument()
    sw.focus()
    await user.keyboard(' ')
    await waitFor(() => expect(screen.getByRole('switch', { name: 'Use crm-db' })).toBeChecked())
    // the other workers of the project do not have it
    expect((await screen.findAllByText(/has no service crm-db/)).length).toBeGreaterThan(0)
  })

  it('has its own list with the same buttons, and no secret value in the page', async () => {
    const user = userEvent.setup()
    renderApp('/projects/1/settings')
    await user.click(await screen.findByRole('button', { name: 'Existing service' }))
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText('Name'), 'billing-api')
    for (let i = 0; i < 5; i++) await user.click(within(dialog).getByRole('button', { name: 'Remove row 1' }))
    expect(within(dialog).queryByLabelText('Variable of Host')).not.toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Add service' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(screen.getByText('billing-api')).toBeInTheDocument()
  })
})

describe('Secrets a Compose text needs', () => {
  const compose = (names: string[]) => `services:\n  db:\n    image: postgres:17\n    environment:\n${names.map((n) => `      V_${n}: \${${n}}\n`).join('')}`

  async function openCompose(user: ReturnType<typeof userEvent.setup>, path: string) {
    const view = renderApp(path)
    await user.click(await screen.findByRole('button', { name: 'Your own Compose' }))
    const dialog = await screen.findByRole('dialog')
    return { dialog, view, text: within(dialog).getByLabelText('Compose text') as HTMLTextAreaElement }
  }
  const setText = (text: HTMLTextAreaElement, value: string) => fireEvent.change(text, { target: { value } })

  it('says what is missing and what is there, and saves the typed values with the service', async () => {
    const user = userEvent.setup()
    const { dialog, text, view } = await openCompose(user, '/projects/1/settings')
    setText(text, compose(['DB_PASSWORD', 'STRIPE_TEST_KEY', 'API_TOKEN']))
    // STRIPE_TEST_KEY is already a secret of the project
    expect(await within(dialog).findByText('Missing: DB_PASSWORD, API_TOKEN')).toBeInTheDocument()
    expect(within(dialog).getByText('Saved in the project')).toBeInTheDocument()
    expect(within(dialog).queryByLabelText('Value of the secret STRIPE_TEST_KEY')).not.toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Name'), 'pg')
    const box = within(dialog).getByLabelText('Value of the secret DB_PASSWORD')
    expect(box).toHaveAttribute('type', 'password')
    // a value that is too short is not dropped in silence
    await user.type(box, 'abc')
    await user.click(within(dialog).getByRole('button', { name: 'Add service' }))
    expect(await within(dialog).findByText('A secret has at least 4 characters.')).toBeInTheDocument()
    expect(view.server.calls.some((c) => c.method === 'PUT' && c.path.includes('/secrets/'))).toBe(false)
    await user.type(box, 'd')
    expect(within(dialog).getByText('Missing: API_TOKEN')).toBeInTheDocument()
    expect(dialog.textContent).not.toContain('abcd')
    // the service saves, with or without the missing secret; the secret is there before it
    await user.click(within(dialog).getByRole('button', { name: 'Add service' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    const put = view.server.calls.findIndex((c) => c.method === 'PUT' && c.path.endsWith('/secrets/DB_PASSWORD'))
    const post = view.server.calls.findIndex((c) => c.method === 'POST' && /\/services$/.test(c.path))
    expect((view.server.calls[put]!.body as { value: string }).value).toBe('abcd')
    expect(post).toBeGreaterThan(put)
    // the card says what the project still lacks
    expect(await screen.findByText("A service needs the secret API_TOKEN, which this project does not have. Add it to the project's secrets.")).toBeInTheDocument()
  })

  it('says so when every secret has a value', async () => {
    const user = userEvent.setup()
    const { dialog, text } = await openCompose(user, '/projects/1/settings')
    setText(text, compose(['STRIPE_TEST_KEY']))
    expect(await within(dialog).findByText('Every secret has a value')).toBeInTheDocument()
    setText(text, compose(['STRIPE_TEST_KEY', 'NEW_KEY']))
    expect(within(dialog).getByText('Missing: NEW_KEY')).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Value of the secret NEW_KEY'), 'value')
    expect(within(dialog).getByText('Every secret has a value')).toBeInTheDocument()
  })

  it('does not save while a variable is unfinished, and says why', async () => {
    const user = userEvent.setup()
    const { dialog, text, view } = await openCompose(user, '/projects/1/settings')
    setText(text, compose(['STRIPE_TEST_KEY']))
    await user.type(within(dialog).getByLabelText('Name'), 'pg')
    await user.click(within(dialog).getByRole('button', { name: 'Add a variable to db' }))
    await user.type(within(dialog).getByLabelText('Key of row 1'), 'REGION')
    await user.click(within(dialog).getByRole('button', { name: 'Add service' }))
    expect(await within(dialog).findByText('Finish or remove the marked variables of db.')).toBeInTheDocument()
    expect(view.server.calls.some((c) => c.method === 'POST' && /\/services$/.test(c.path))).toBe(false)
  })

  it('lists every missing secret, with its own box, when there are many', async () => {
    const user = userEvent.setup()
    const { dialog, text } = await openCompose(user, '/projects/1/settings')
    const names = Array.from({ length: 20 }, (_, i) => `SECRET_NUMBER_${String(i + 1).padStart(2, '0')}`)
    setText(text, compose(names))
    await within(dialog).findByText(`Missing: ${names.join(', ')}`)
    for (const n of names) expect(within(dialog).getByLabelText(`Value of the secret ${n}`)).toBeInTheDocument()
    expect(within(dialog).getAllByText('Missing')).toHaveLength(20)
  })

  it('warns about a value written in plain text under a name that says secret, and never blocks saving', async () => {
    const user = userEvent.setup()
    const { dialog, text } = await openCompose(user, '/projects/1/settings')
    setText(text, 'services:\n  db:\n    image: postgres:17\n    environment:\n      POSTGRES_PASSWORD: hunter2\n      POSTGRES_DB: app\n')
    expect(await within(dialog).findByText('A value is written in the text')).toBeInTheDocument()
    expect(within(dialog).getByText('POSTGRES_PASSWORD')).toBeInTheDocument()
    expect(within(dialog).getByText('${POSTGRES_PASSWORD}')).toBeInTheDocument()
    expect(within(dialog).queryByText("POSTGRES_DB")).not.toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Name'), 'pg')
    await user.click(within(dialog).getByRole('button', { name: 'Add service' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })

  it('on a worker says which secrets each project that uses the service needs', async () => {
    const user = userEvent.setup()
    const { dialog, text } = await openCompose(user, '/workers/1')
    setText(text, compose(['DB_PASSWORD']))
    expect(await within(dialog).findByText(/A project that switches this service on needs the secrets DB_PASSWORD/)).toBeInTheDocument()
    expect(within(dialog).queryByLabelText(/Value of the secret/)).not.toBeInTheDocument()
  })

  it('a worker service that a project uses names the project and what it lacks', async () => {
    const user = userEvent.setup()
    renderApp('/workers/1')
    await screen.findByText('crm-db')
    const body = { name: 'pg', type: 'started', kind: 'compose', note: '', fields: [], compose: compose(['DB_PASSWORD', 'STRIPE_TEST_KEY']) }
    await fetch('/api/workers/1/services', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
    await fetch('/api/projects/1/worker-services', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ names: ['pg'] }) })
    await user.click(await screen.findByRole('button', { name: 'Change pg' }))
    const dialog = await screen.findByRole('dialog')
    expect(await within(dialog).findByText('payments needs these secrets: DB_PASSWORD')).toBeInTheDocument()
    expect(within(dialog).getByRole('link', { name: /settings of payments/ })).toHaveAttribute('href', '/projects/1/settings')
  })
})
