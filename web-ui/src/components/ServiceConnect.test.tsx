import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { ServiceConnect } from './ServiceConnect'

function Host({ initial, note = '' }: { initial: string; note?: string }) {
  const [text, setText] = useState(initial)
  return (
    <>
      <ServiceConnect compose={text} note={note} onCompose={setText} />
      <pre data-testid="text">{text}</pre>
    </>
  )
}
const TEXT = 'services:\n  api:\n    image: my/app:1\n    environment:\n      PORT: "8080"\n  db:\n    image: postgres:17\n    x-farm-env:\n      DATABASE_URL: x\n'

describe('ServiceConnect', () => {
  it('warns for a service without x-farm-env, names it, and is silent when the note is filled', () => {
    const { unmount } = render(<Host initial={TEXT} />)
    expect(screen.getByText('The agent does not know how to connect to: api')).toBeInTheDocument()
    unmount()
    render(<Host initial={TEXT} note="Port 8080" />)
    expect(screen.queryByText(/does not know how to connect/)).not.toBeInTheDocument()
  })
  it('prefills the port from the environment and writes the variables, then the warning goes', async () => {
    const user = userEvent.setup()
    render(<Host initial={TEXT} />)
    expect(screen.getAllByLabelText('Port')[0]).toHaveValue('8080')
    await user.selectOptions(screen.getAllByLabelText('Type')[0]!, 'HTTP')
    await user.click(screen.getByRole('button', { name: 'Write the variables of api into the text' }))
    expect(screen.getByTestId('text').textContent).toContain('    x-farm-env:\n      API_HOST: api\n      API_PORT: 8080\n      API_URL: http://api:8080\n  db:')
    expect(screen.queryByText(/does not know how to connect/)).not.toBeInTheDocument()
  })
  it('writes a password as a reference, never a literal', async () => {
    const user = userEvent.setup()
    render(<Host initial={TEXT} />)
    await user.selectOptions(screen.getAllByLabelText('Type')[0]!, 'Postgres')
    await user.selectOptions(screen.getAllByLabelText('Password')[0]!, 'Password of the step')
    await user.click(screen.getByRole('button', { name: 'Write the variables of api into the text' }))
    expect(screen.getByTestId('text').textContent).toContain('API_PASSWORD: ${FARM_PASSWORD}')
  })
  it('shows a snippet instead of editing a text it cannot edit', async () => {
    const user = userEvent.setup()
    render(<Host initial={'services:\n  api: {image: x}\n'} />)
    await user.click(screen.getByRole('button', { name: 'Write the variables of api into the text' }))
    expect(screen.getByTestId('text').textContent).toBe('services:\n  api: {image: x}\n')
    expect(document.querySelector('.connect-snippet')!.textContent).toContain('x-farm-env:\n  API_HOST: api')
  })
  it('refuses a bad port and a variable another service already sets', async () => {
    const user = userEvent.setup()
    render(<Host initial={TEXT.replace('DATABASE_URL: x', 'API_HOST: z')} />)
    fireEvent.change(screen.getAllByLabelText('Port')[0]!, { target: { value: 'abc' } })
    expect(screen.getByText('The port is a number.')).toBeInTheDocument()
    fireEvent.change(screen.getAllByLabelText('Port')[0]!, { target: { value: '80' } })
    await user.click(screen.getByRole('button', { name: 'Write the variables of api into the text' }))
    expect(screen.getByText(/API_HOST is already set by the service db/)).toBeInTheDocument()
  })
})
