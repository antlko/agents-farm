import { useMemo } from 'react'
import { useParams, useSearchParams } from 'react-router'
import { AgentEditor, NewAgentEditor } from '../components/AgentEditor'
import { useAgents } from '../api/hooks'
import type { Agent, AgentKind } from '../api/types'
import { LIMITS } from '../api/types'
import { emptyAgent, freeName, USUAL, valuesOf, type AgentValues } from '../lib/agentSync'
import { Empty, ErrorState, LinkButton, Loading } from '../ui'

/** `/agents/:name`: an agent of the farm. */
export function AgentPage() {
  const { name = '' } = useParams()
  return <AgentEditor name={name} projectId={null} />
}

/** A copy with a free name. To the other kind it takes title, description, models and text. */
export function copyOf(a: Agent, kind: AgentKind, taken: string[]): AgentValues {
  const base = a.name.replace(/-\d+$/, '').slice(0, 60)
  const { name, n } = freeName(base, taken)
  const title = `${a.title.replace(/ \d+$/, '').slice(0, LIMITS.agentTitle - 4)} ${n}`
  const v: AgentValues = { ...valuesOf(a, name), title, kind }
  if (kind === a.kind) return v
  return kind === 'component' ? { ...v, step_type: 'agent', ...USUAL.agent, tools: [] } : { ...v, step_type: '', files: '', receives: [], asks: '', tools: [] }
}

/**
 * `/agents/new?kind=component|helper&from=<name>&project=<id>`: a new agent, empty or a copy. With a project the copy is
 * of that project's version, and a helper is added to that project; a component always belongs to the farm.
 */
export function NewAgentPage() {
  const [params] = useSearchParams()
  const kind: AgentKind = params.get('kind') === 'helper' ? 'helper' : 'component'
  const from = params.get('from') ?? ''
  const project = Number(params.get('project')) || null
  const target = kind === 'helper' ? project : null
  const source = useAgents(project)
  const names = useAgents(target)
  const start = useMemo(() => {
    if (!from) return emptyAgent(kind)
    const a = source.data?.find((x) => x.name === from)
    return a && names.data ? copyOf(a, kind, names.data.map((x) => x.name)) : null
    // the lists are asked for again while the form is open; what it started with stays
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [from, kind, project, source.data !== undefined, names.data !== undefined])
  if (source.isPending || names.isPending) return <Loading label="Loading the agents..." />
  const failed = source.isError ? source : names.isError ? names : null
  if (failed && !failed.data) return <ErrorState error={failed.error} onRetry={() => void failed.refetch()} />
  if (!start) {
    return (
      <Empty title={`There is no agent named ${from}`} action={<LinkButton to="/agents">All agents</LinkButton>}>
        It may have been deleted.
      </Empty>
    )
  }
  return <NewAgentEditor key={params.toString()} start={start} projectId={target} />
}
