import { useParams } from 'react-router'
import { useProject } from '../api/hooks'
import { Async, Empty } from '../ui'
import { SkillsSection } from '../components/ProjectFields'

/** Skills tab (spec 8.2): today's section, with "Offer to agents" and the file an import came from. */
export function ProjectSkillsPage() {
  const id = Number(useParams().id)
  const q = useProject(id)
  if (!Number.isFinite(id)) return <Empty title="This project does not exist" />
  return <Async query={q}>{(p) => <SkillsSection projectId={p.id} skills={p.skills} />}</Async>
}
