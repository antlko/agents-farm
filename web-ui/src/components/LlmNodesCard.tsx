import { Link } from 'react-router'
import { BrainCircuit } from 'lucide-react'
import type { LlmNode } from '../api/types'
import { Card, CardHeader, StatusMarker } from '../ui'
import { ago } from '../lib/format'
import { commandActive, gb, llmStatus, loadedName, memPercent } from '../lib/llm'

export function llmSubline(n: LlmNode, now: Date): string {
  if (n.status === 'offline') return n.last_seen_at ? `Last seen ${ago(n.last_seen_at, now)}` : 'Never connected'
  if (commandActive(n.command)) return `Loading ${n.command!.model}`
  return loadedName(n) || (n.host === 'ok' ? (n.can.installed ? 'No model loaded' : 'No model listed') : '')
}

/** The model machines. Shown on the Control room only when there is one. */
export function LlmNodesCard({ nodes, now }: { nodes: LlmNode[]; now: Date }) {
  // a column that no machine can fill is absent
  const memory = nodes.some((n) => n.can.memory)
  return (
    <Card className="workers-card">
      <CardHeader title="Model machines" help="control.llm" />
      <div className="table-scroll">
        <table className="table workers-table llm-table">
          <thead>
            <tr>
              <th>Machine</th>
              <th>Status</th>
              <th>Use</th>
              {memory && <th>Video memory</th>}
              {memory && <th>Memory</th>}
            </tr>
          </thead>
          <tbody>
            {nodes.map((n) => {
              const st = llmStatus(n)
              const live = n.status === 'online'
              return (
                <tr key={n.id}>
                  <td className="cell-worker">
                    <span className="tile" aria-hidden="true">
                      <BrainCircuit size={18} />
                    </span>
                    <span>
                      <Link to={`/llm-nodes/${n.id}`} className="strong-link">
                        {n.name}
                      </Link>
                      <span className="sub">{llmSubline(n, now)}</span>
                    </span>
                  </td>
                  <td data-label="Status">
                    <StatusMarker label={st.label} tone={st.tone} />
                  </td>
                  <td data-label="Use">
                    {n.held_by ? (
                      <span>
                        In use by <Link to={`/tasks/${n.held_by.task_id}`}>#{n.held_by.task_id}</Link>
                        {n.waiting.length > 0 && <span className="sub">{n.waiting.length} waiting</span>}
                      </span>
                    ) : (
                      'Free'
                    )}
                  </td>
                  {memory && <td data-label="Video memory">{live && memPercent(n.vram_used_gb, n.vram_total_gb) != null ? `${gb(n.vram_used_gb!)} of ${gb(n.vram_total_gb!)}` : <span className="muted">-</span>}</td>}
                  {memory && <td data-label="Memory">{live && memPercent(n.ram_used_gb, n.ram_total_gb) != null ? `${gb(n.ram_used_gb!)} of ${gb(n.ram_total_gb!)}` : <span className="muted">-</span>}</td>}
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    </Card>
  )
}
