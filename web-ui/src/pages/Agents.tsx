import { NavLink, Link } from 'react-router'
import { useAgents } from '../api/hooks'
import type { Agent } from '../api/types'
import { agentMark } from '../lib/labels'
import { Async, Card, CardHeader, Empty, LinkButton, PageTitle } from '../ui'
import { agentPath } from '../components/AgentEditor'
import { useStepInfo } from '../lib/stepInfo'

function Row({ a, model }: { a: Agent; model: string }) {
  return (
    <li>
      <Link className="agent-row" to={agentPath(null, a.name)}>
        <span className="agent-main">
          <span className="agent-title">
            <span className="strong">{a.title}</span>
            <span className={`tag${a.source === 'builtin' ? '' : ' tag-changed'}`}>{agentMark(a)}</span>
          </span>
          <span className="sub">{a.description}</span>
        </span>
        <span className="agent-side">
          <span className="agent-model">{model}</span>
          <span className="sub">{a.used_by.length > 0 ? `Used in: ${a.used_by.join(', ')}` : 'Not used in a saved pipeline'}</span>
        </span>
      </Link>
    </li>
  )
}

/** The two halves of the Agents tab: the agents, and the texts the farm adds to their prompts. */
export function AgentTabs() {
  const tab = ({ isActive }: { isActive: boolean }) => `tab${isActive ? ' tab-active' : ''}`
  return (
    <nav className="tabs agents-tabs" aria-label="Agents">
      <NavLink to="/agents" end className={tab}>
        Agents
      </NavLink>
      <NavLink to="/agents/texts" className={tab}>
        Shared texts
      </NavLink>
    </nav>
  )
}

/** The Agents page (spec 8.5): the components, one of which runs each step, and the helpers they can call. */
export function AgentsPage() {
  const q = useAgents()
  const info = useStepInfo(null)
  return (
    <div className="agents-page">
      <PageTitle title="Agents" help="agents.page">
        <LinkButton to="/pipelines/files">Files</LinkButton>
      </PageTitle>
      <AgentTabs />
      <Async query={q}>
        {(list) => {
          const helpers = list.filter((a) => a.kind === 'helper')
          return (
            <div className="stack-cards">
              <Card>
                <CardHeader title="Components" help="agents.components">
                  <LinkButton className="card-action" to="/agents/new?kind=component">
                    New component
                  </LinkButton>
                </CardHeader>
                <ul className="agent-list" aria-label="Components">
                  {list
                    .filter((a) => a.kind === 'component')
                    .map((a) => (
                      <Row key={a.name} a={a} model={info.agent(a)} />
                    ))}
                </ul>
              </Card>
              <Card>
                <CardHeader title="Helpers" help="agents.helpers">
                  <LinkButton className="card-action" to="/agents/new?kind=helper">
                    New helper
                  </LinkButton>
                </CardHeader>
                {helpers.length === 0 ? (
                  <Empty title="No helpers yet" />
                ) : (
                  <ul className="agent-list" aria-label="Helpers">
                    {helpers.map((a) => (
                      <Row key={a.name} a={a} model={info.agent(a)} />
                    ))}
                  </ul>
                )}
              </Card>
            </div>
          )
        }}
      </Async>
    </div>
  )
}
