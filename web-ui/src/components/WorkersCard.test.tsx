import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import type { ProfileInfo, Worker } from '../api/types'
import { WorkersCard } from './WorkersCard'

const now = new Date('2027-01-15T08:00:00Z')
const profile = (over: Partial<ProfileInfo>): ProfileInfo => ({ name: 'claude', harness: 'claude', model: '', local: false, machine: '', version: '', auth: 'api_key', status: 'ready', available_at: null, limits: null, ...over })
const worker = (profiles: ProfileInfo[]): Worker =>
  ({ id: 1, name: 'win-pc', status: 'idle', status_text: '', running: [], slots_used: 0, slots_total: 1, profiles, update_required: false, last_seen_at: null, can_install: true, instructions: [] }) as unknown as Worker

const show = (w: Worker) =>
  render(
    <MemoryRouter>
      <WorkersCard workers={[w]} now={now} />
    </MemoryRouter>,
  )

describe('Workers table and local models', () => {
  it('has no Local column until a worker has a local profile', () => {
    show(worker([profile({})]))
    expect(screen.queryByRole('columnheader', { name: 'Local' })).not.toBeInTheDocument()
  })

  it('shows a model that does not answer as Offline, not as a problem', () => {
    show(worker([profile({ name: 'local', local: true, model: 'qwen3-coder', status: 'unreachable' })]))
    expect(screen.getByText('Offline', { selector: 'span' })).toBeInTheDocument()
    expect(screen.queryByText('Not answering')).not.toBeInTheDocument()
  })

  it('shows one short status in the Local column, not in the Claude one, and no model names', () => {
    show(worker([profile({ name: 'local', local: true, model: 'qwen3-coder' })]))
    expect(screen.getByRole('columnheader', { name: 'Local' })).toBeInTheDocument()
    const cells = screen.getAllByRole('cell')
    expect(cells.find((c) => c.getAttribute('data-label') === 'Local')).toHaveTextContent(/^Online$/)
    expect(screen.queryByText('qwen3-coder')).not.toBeInTheDocument()
    expect(cells.find((c) => c.getAttribute('data-label') === 'Claude')).toHaveTextContent('Not used')
  })
})
