import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useCallback, useState } from 'react'
import { MemoryRouter } from 'react-router'
import { ServiceConnect } from './ServiceConnect'

function Host({ initial, note = '', have = [] }: { initial: string; note?: string; have?: string[] | null }) {
  const [text, setText] = useState(initial)
  const [typed, setTyped] = useState<Record<string, string>>({})
  const [bad, setBad] = useState<Record<string, boolean>>({})
  const onInvalid = useCallback((s: string, b: boolean) => setBad((x) => ({ ...x, [s]: b })), [])
  return (
    <MemoryRouter>
      <ServiceConnect compose={text} note={note} onCompose={setText} secrets={{ have: have && new Set(have), typed, onType: (n, v) => setTyped((t) => ({ ...t, [n]: v })) }} onInvalid={onInvalid} />
      <textarea aria-label="Text" value={text} onChange={(e) => setText(e.target.value)} />
      <pre data-testid="typed">{JSON.stringify(typed)}</pre>
      <pre data-testid="bad">{Object.keys(bad).filter((k) => bad[k]).join()}</pre>
    </MemoryRouter>
  )
}
const TEXT = 'services:\n  api:\n    image: my/app:1\n    environment:\n      PORT: "8080"\n  db:\n    image: postgres:17\n    x-farm-env:\n      DATABASE_URL: x\n'
const text = () => (screen.getByLabelText('Text') as HTMLTextAreaElement).value

describe('ServiceConnect', () => {
  it('warns for a service without x-farm-env, names it, and is silent when the note is filled', () => {
    const { unmount } = render(<Host initial={TEXT} />)
    expect(screen.getByText('The agent does not know how to connect to: api')).toBeInTheDocument()
    unmount()
    render(<Host initial={TEXT} note="Port 8080" />)
    expect(screen.queryByText(/does not know how to connect/)).not.toBeInTheDocument()
  })

  it('fills in the usual variables of a type, then the warning goes', async () => {
    const user = userEvent.setup()
    render(<Host initial={TEXT} />)
    await user.selectOptions(screen.getByLabelText('Type of api'), 'HTTP')
    await user.click(screen.getByRole('button', { name: 'Fill in the variables of api' }))
    expect(text()).toContain('    x-farm-env:\n      API_HOST: api\n      API_PORT: 8080\n      API_URL: http://api:8080\n  db:')
    expect(screen.queryByText(/does not know how to connect/)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Fill in the variables of api' })).not.toBeInTheDocument()
  })

  it('writes a key and a value into the text, changes, renames and removes them there', async () => {
    const user = userEvent.setup()
    render(<Host initial={TEXT} />)
    await user.click(screen.getByRole('button', { name: 'Add a variable to db' }))
    await user.type(screen.getByLabelText('Key of row 2'), 'region')
    expect(screen.getByText('Type a value.')).toBeInTheDocument()
    expect(screen.getByTestId('bad')).toHaveTextContent('db')
    expect(text()).toBe(TEXT) // an unfinished row changes nothing
    await user.type(screen.getByLabelText('Value of REGION'), 'eu')
    expect(text()).toContain('      DATABASE_URL: x\n      REGION: eu\n')
    expect(screen.getByTestId('bad')).toBeEmptyDOMElement()
    fireEvent.change(screen.getByLabelText('Key of row 1'), { target: { value: 'DB_URL' } })
    expect(text()).toContain('    x-farm-env:\n      DB_URL: x\n      REGION: eu\n')
    await user.click(screen.getByRole('button', { name: 'Remove DB_URL' }))
    await user.click(screen.getByRole('button', { name: 'Remove REGION' }))
    expect(text()).toBe(TEXT.replace('    x-farm-env:\n      DATABASE_URL: x\n', ''))
  })

  it('keeps a secret out of the text: only its name is written, the value goes to the project', async () => {
    const user = userEvent.setup()
    render(<Host initial={TEXT} />)
    await user.click(screen.getByRole('button', { name: 'Add a variable to db' }))
    await user.type(screen.getByLabelText('Key of row 2'), 'API_TOKEN')
    await user.click(screen.getByRole('checkbox', { name: 'API_TOKEN is a secret' }))
    expect(text()).toContain('      API_TOKEN: ${API_TOKEN}\n')
    expect(screen.getByText('Missing')).toBeInTheDocument()
    const box = screen.getByLabelText('Value of the secret API_TOKEN')
    expect(box).toHaveAttribute('type', 'password')
    await user.type(box, 'abc')
    expect(screen.getByText('At least 4 characters')).toBeInTheDocument()
    await user.type(box, 'd')
    expect(screen.getByText('Filled in')).toBeInTheDocument()
    expect(text()).not.toContain('abcd')
    // another key takes the typed value along
    fireEvent.change(screen.getByLabelText('Key of row 2'), { target: { value: 'DB_TOKEN' } })
    expect(text()).toContain('      DB_TOKEN: ${DB_TOKEN}\n')
    expect(screen.getByLabelText('Value of the secret DB_TOKEN')).toHaveValue('abcd')
  })

  it('says which secrets the project has, and names a secret that is called otherwise', () => {
    render(<Host initial={TEXT.replace('DATABASE_URL: x', 'A_KEY: ${A_KEY}\n      B_KEY: ${OTHER}\n      PW: ${FARM_PASSWORD}')} have={['A_KEY']} />)
    expect(screen.getByText('Saved in the project')).toBeInTheDocument()
    expect(screen.getByText('Missing')).toBeInTheDocument()
    expect(screen.getByText('The value is the secret OTHER.')).toBeInTheDocument()
    expect(screen.getByLabelText('Value of PW')).toHaveValue('${FARM_PASSWORD}')
    expect(screen.getByText('The farm makes this password for every step.')).toBeInTheDocument()
  })

  it('tells a name the farm keeps from a badly written one, and a key that is taken', () => {
    render(<Host initial={TEXT.replace('DATABASE_URL: x', 'A: x')} />)
    const key = screen.getByLabelText('Key of row 1')
    fireEvent.change(key, { target: { value: 'FARM_PASSWORD' } })
    expect(screen.getByText('The farm uses the name FARM_PASSWORD itself. Choose another key.')).toBeInTheDocument()
    fireEvent.change(key, { target: { value: '1-B' } })
    expect(screen.getByText('A key has capital letters, digits and _, and starts with a letter.')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Fill in the variables of api' }))
    fireEvent.change(key, { target: { value: 'API_HOST' } })
    expect(screen.getByText('API_HOST is already set by the service api.')).toBeInTheDocument()
  })

  it('does not lose a plain value when Secret is ticked', async () => {
    const user = userEvent.setup()
    const plain = TEXT.replace('DATABASE_URL: x', 'A_KEY: hello')
    const { unmount } = render(<Host initial={plain} />)
    await user.click(screen.getByRole('checkbox', { name: 'A_KEY is a secret' }))
    expect(screen.getByLabelText('Value of the secret A_KEY')).toHaveValue('hello')
    expect(text()).not.toContain('hello')
    await user.click(screen.getByRole('checkbox', { name: 'A_KEY is a secret' }))
    expect(screen.getByLabelText('Value of A_KEY')).toHaveValue('hello')
    unmount()
    const saved = render(<Host initial={plain} have={['A_KEY']} />)
    await user.click(screen.getByRole('checkbox', { name: 'A_KEY is a secret' }))
    expect(screen.getByText('The value saved in the project is used, not the one you typed.')).toBeInTheDocument()
    saved.unmount()
    const worker = render(<Host initial={plain} have={null} />)
    await user.click(screen.getByRole('checkbox', { name: 'A_KEY is a secret' }))
    expect(screen.getByText(/The value you typed is not kept/)).toBeInTheDocument()
    worker.unmount()
    // the key comes last
    render(<Host initial={TEXT} />)
    await user.click(screen.getByRole('button', { name: 'Add a variable to db' }))
    await user.type(screen.getByLabelText('Value of row 2'), 'hello')
    await user.click(screen.getByRole('checkbox', { name: 'row 2 is a secret' }))
    await user.type(screen.getByLabelText('Key of row 2'), 'B_KEY')
    expect(text()).toContain('B_KEY: ${B_KEY}\n')
    expect(screen.getByLabelText('Value of the secret B_KEY')).toHaveValue('hello')
  })

  it('a new key for a saved secret keeps the secret', () => {
    render(<Host initial={TEXT.replace('DATABASE_URL: x', 'DB_PASSWORD: ${DB_PASSWORD}')} have={['DB_PASSWORD']} />)
    fireEvent.change(screen.getByLabelText('Key of row 1'), { target: { value: 'DB_PASS' } })
    expect(text()).toContain('DB_PASS: ${DB_PASSWORD}\n')
    expect(screen.getByText('Saved in the project')).toBeInTheDocument()
  })

  it('keeps an unfinished row while the text is edited by hand', async () => {
    const user = userEvent.setup()
    render(<Host initial={TEXT} />)
    await user.click(screen.getByRole('button', { name: 'Add a variable to db' }))
    await user.type(screen.getByLabelText('Key of row 2'), 'REGION')
    fireEvent.change(screen.getByLabelText('Text'), { target: { value: TEXT.replace('DATABASE_URL: x', 'MY_URL: y') } })
    expect(screen.getByLabelText('Key of row 1')).toHaveValue('MY_URL')
    expect(screen.getByLabelText('Key of row 2')).toHaveValue('REGION')
  })

  it('follows the text when it is edited by hand', () => {
    render(<Host initial={TEXT} />)
    fireEvent.change(screen.getByLabelText('Text'), { target: { value: TEXT.replace('DATABASE_URL: x', 'MY_URL: y') } })
    expect(screen.getByLabelText('Key of row 1')).toHaveValue('MY_URL')
    expect(screen.getByLabelText('Value of MY_URL')).toHaveValue('y')
  })

  it('shows the lines to paste when it cannot edit the text', async () => {
    const user = userEvent.setup()
    render(<Host initial={'services:\n  api: {image: x}\n'} />)
    await user.click(screen.getByRole('button', { name: 'Fill in the variables of api' }))
    expect(text()).toBe('services:\n  api: {image: x}\n')
    expect(document.querySelector('.connect-snippet')!.textContent).toContain('x-farm-env:\n  API_HOST: api')
  })
})
