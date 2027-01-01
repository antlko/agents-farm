import type { ModelTokens } from '../api/types'
import { useModels } from '../api/hooks'
import { modelLabel } from '../api/models'
import { Card, CardHeader } from '../ui'

const n = (v: number) => v.toLocaleString()
const cost = (v: number) => (v > 0 ? `$${v.toFixed(2)}` : '')

/** Details of a task: the tokens each model used, apart by kind. A row without a split has only its input sum. */
export function TokensCard({ models: rows }: { models: ModelTokens[] }) {
  const catalogue = useModels().data ?? []
  if (rows.length === 0) return null
  const showCost = rows.some((m) => m.cost_usd > 0)
  const sum = (f: (m: ModelTokens) => number) => rows.reduce((t, m) => t + f(m), 0)
  return (
    <Card>
      <CardHeader title="Tokens" help="task.tokens" />
      <div className="table-scroll">
        <table className="table stack-table tokens-table">
          <thead>
            <tr>
              <th>Model</th>
              <th className="num">Input</th>
              <th className="num">Cache read</th>
              <th className="num">Cache write</th>
              <th className="num">Output</th>
              {showCost && <th className="num">Cost</th>}
            </tr>
          </thead>
          <tbody>
            {rows.map((m) => (
              <tr key={`${m.model}-${m.split}`}>
                <td>
                  {m.model ? (
                    <>
                      <span className="strong">{modelLabel(catalogue, m.model)}</span>
                      {modelLabel(catalogue, m.model) !== m.model && <div className="sub mono">{m.model}</div>}
                    </>
                  ) : (
                    <span className="muted">Model not reported</span>
                  )}
                </td>
                <td data-label="Input" className="num">
                  {n(m.input)}
                  {!m.split && <div className="sub">cached part not recorded</div>}
                </td>
                <td data-label="Cache read" className="num">
                  {m.split ? n(m.cache_read) : ''}
                </td>
                <td data-label="Cache write" className="num">
                  {m.split ? n(m.cache_write) : ''}
                </td>
                <td data-label="Output" className="num">
                  {n(m.output)}
                  {m.reasoning > 0 && <div className="sub">{n(m.reasoning)} reasoning</div>}
                </td>
                {showCost && (
                  <td data-label="Cost" className="num">
                    {cost(m.cost_usd)}
                  </td>
                )}
              </tr>
            ))}
            {rows.length >= 2 && (
              <tr className="total-row">
                <td className="strong">Total</td>
                <td data-label="Input" className="num strong">
                  {n(sum((m) => m.input))}
                </td>
                <td data-label="Cache read" className="num strong">
                  {n(sum((m) => m.cache_read))}
                </td>
                <td data-label="Cache write" className="num strong">
                  {n(sum((m) => m.cache_write))}
                </td>
                <td data-label="Output" className="num strong">
                  {n(sum((m) => m.output))}
                </td>
                {showCost && (
                  <td data-label="Cost" className="num strong">
                    {cost(sum((m) => m.cost_usd))}
                  </td>
                )}
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </Card>
  )
}
