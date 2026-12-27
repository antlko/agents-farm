import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../test-utils'

describe('first-admin setup and login', () => {
  it('sends a new server to /setup and explains where the setup code is', async () => {
    const user = userEvent.setup()
    renderApp('/', { seed: 'empty', session: 'setup' })
    expect(await screen.findByRole('heading', { name: 'Set up your farm' })).toBeInTheDocument()
    expect(screen.getByText('docker compose logs server')).toBeInTheDocument()
    await user.type(screen.getByLabelText('Setup code'), 'wrong')
    await user.type(screen.getByLabelText('Your name'), 'Alex')
    await user.type(screen.getByLabelText('Email'), 'a@example.com')
    await user.type(screen.getByLabelText('Password'), 'short')
    expect(screen.getByText('Use at least 10 characters.')).toBeInTheDocument()
    await user.type(screen.getByLabelText('Password'), '-long-enough')
    await user.click(screen.getByRole('button', { name: 'Create account' }))
    expect(await screen.findByText('Wrong setup code')).toBeInTheDocument()
  })

  it('creates the admin with the right code and lands on the Control room', async () => {
    const user = userEvent.setup()
    renderApp('/', { seed: 'empty', session: 'setup' })
    await user.type(await screen.findByLabelText('Setup code'), 'letmein')
    await user.type(screen.getByLabelText('Your name'), 'Alex')
    await user.type(screen.getByLabelText('Email'), 'a@example.com')
    await user.type(screen.getByLabelText('Password'), 'a-long-password')
    await user.click(screen.getByRole('button', { name: 'Create account' }))
    expect(await screen.findByRole('heading', { name: 'Control room' })).toBeInTheDocument()
  })

  it('sends a signed-out visitor to /login and shows what a wrong password means', async () => {
    const user = userEvent.setup()
    renderApp('/projects', { seed: 'empty', session: 'signed_out' })
    expect(await screen.findByRole('heading', { name: 'Sign in' })).toBeInTheDocument()
    await user.type(screen.getByLabelText('Email'), 'a@example.com')
    await user.type(screen.getByLabelText('Password'), 'nope-nope-nope')
    await user.click(screen.getByRole('button', { name: 'Sign in' }))
    expect(await screen.findByText('Wrong email or password.')).toBeInTheDocument()
    await user.click(screen.getByText('Forgot your password?'))
    expect(screen.getByText(/reset-password/)).toBeInTheDocument()
    await user.clear(screen.getByLabelText('Password'))
    await user.type(screen.getByLabelText('Password'), 'correct-horse-battery')
    await user.click(screen.getByRole('button', { name: 'Sign in' }))
    expect(await screen.findByRole('heading', { name: 'Control room' })).toBeInTheDocument()
  })
})
