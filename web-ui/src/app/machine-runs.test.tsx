import { screen, within } from '@testing-library/react'
import { renderApp } from '../test-utils'

describe('Details: model switches on a model machine', () => {
  it('shows each switch as a row before the step run, with the machine linked, and counts as something that ran', async () => {
    renderApp('/tasks/162?tab=details', { seed: 'demo' })
    expect(await screen.findByText('Loading qwen3-coder-30b')).toBeInTheDocument()
    expect(screen.getByText('Failed: Strata could not load the model: out of video memory.')).toBeInTheDocument()
    const rows = screen.getAllByText(/: switch model$/)
    expect(rows.length).toBeGreaterThanOrEqual(2)
    const row = screen.getByText('Loading qwen3-coder-30b').closest('tr') as HTMLElement
    expect(within(row).getByRole('link', { name: 'gaming-pc' })).toHaveAttribute('href', '/llm-nodes/50')
    expect(screen.queryByText('Nothing has run yet.')).not.toBeInTheDocument()
  })

  it('says what was unloaded and what was loaded', async () => {
    renderApp('/tasks/161?tab=details', { seed: 'demo' })
    expect(await screen.findByText('Unloaded gpt-oss-20b, loaded qwen3-coder-30b')).toBeInTheDocument()
  })
})
