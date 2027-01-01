import { screen, within } from '@testing-library/react'
import { renderWith } from '../test-utils'
import type { ModelTokens } from '../api/types'
import { TokensCard } from './TokensCard'

const row = (over: Partial<ModelTokens>): ModelTokens => ({
  model: 'claude-opus-4-7', split: true, input: 2100, cache_read: 8000, cache_write: 1500, output: 2900, reasoning: 0, cost_usd: 0, ...over,
})

describe('Details: the Tokens card', () => {
  it('shows a row per model with the kinds apart, a total of two or more, and the cost when some row has one', async () => {
    renderWith(<TokensCard models={[row({ reasoning: 400, cost_usd: 0.84 }), row({ model: 'claude-haiku-4-5', input: 300, cache_read: 0, cache_write: 100, output: 500, cost_usd: 0.03 })]} />)
    expect(screen.getByRole('heading', { name: 'Tokens' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Help: Tokens' })).toBeInTheDocument()
    for (const h of ['Model', 'Input', 'Cache read', 'Cache write', 'Output', 'Cost']) expect(screen.getByRole('columnheader', { name: h })).toBeInTheDocument()
    const rows = screen.getAllByRole('row')
    expect(rows).toHaveLength(4) // header, two models, total
    expect(within(rows[1]!).getByText('2,100')).toBeInTheDocument()
    expect(within(rows[1]!).getByText('8,000')).toBeInTheDocument()
    expect(within(rows[1]!).getByText('400 reasoning')).toBeInTheDocument() // small text under Output
    expect(within(rows[1]!).getByText('$0.84')).toBeInTheDocument()
    expect(within(rows[2]!).queryByText(/reasoning/)).not.toBeInTheDocument() // none above 0: nothing shown
    const total = within(rows[3]!)
    expect(total.getByText('Total')).toBeInTheDocument()
    expect(total.getByText('2,400')).toBeInTheDocument()
    expect(total.getByText('8,000')).toBeInTheDocument()
    expect(total.getByText('1,600')).toBeInTheDocument()
    expect(total.getByText('3,400')).toBeInTheDocument()
    expect(total.getByText('$0.87')).toBeInTheDocument()
  })

  it('has no total for one model and no Cost column when nothing has a cost', () => {
    renderWith(<TokensCard models={[row({})]} />)
    expect(screen.queryByText('Total')).not.toBeInTheDocument()
    expect(screen.queryByRole('columnheader', { name: 'Cost' })).not.toBeInTheDocument()
    expect(screen.queryByText(/API prices/)).not.toBeInTheDocument() // that is in the help tip
  })

  it('a row without a split shows its input sum, says the cached part was not recorded and blanks the cache columns', () => {
    renderWith(<TokensCard models={[row({ split: false, input: 12000, cache_read: 0, cache_write: 0, output: 3400 })]} />)
    const r = screen.getAllByRole('row')[1]!
    expect(within(r).getByText('12,000')).toBeInTheDocument()
    expect(within(r).getByText('cached part not recorded')).toBeInTheDocument()
    const cells = within(r).getAllByRole('cell')
    expect(cells[2]).toHaveTextContent('')
    expect(cells[3]).toHaveTextContent('')
  })

  it('names a model that is not known', () => {
    renderWith(<TokensCard models={[row({ model: '' })]} />)
    expect(screen.getByText('Model not reported')).toBeInTheDocument()
  })

  it('shows nothing without rows', () => {
    const { container } = renderWith(<TokensCard models={[]} />)
    expect(container).toBeEmptyDOMElement()
  })
})
