import { Link } from 'react-router'
import { useProject } from '../api/hooks'
import type { ProjectRef } from '../api/types'
import { plainSecretVariables, secretNameFor, secretRefs } from '../lib/composeSecrets'
import { readServices } from '../lib/composeFarmEnv'
import { exactRef } from '../lib/serviceConnect'
import { Notice, StatusMarker } from '../ui'

export const MIN_SECRET = 4

/** What the form knows about the secrets of the text. */
export interface SecretState {
  /** the names the project has; null on a worker (no project), undefined while they load */
  have: ReadonlySet<string> | null | undefined
  /** the values typed here, by name: they are saved together with the service */
  typed: Record<string, string>
  onType: (name: string, value: string) => void
}

/** The secrets of the text that have no value: the project lacks them and none was typed. */
export function missingSecrets(compose: string, s: SecretState): string[] {
  return s.have ? secretRefs(compose).filter((n) => !s.have!.has(n) && (s.typed[n] ?? '').length < MIN_SECRET) : []
}

/** The value of one secret: "Saved", or a box for the value and the word Missing. */
export function SecretValue({ name, state }: { name: string; state: SecretState }) {
  if (state.have === null) return <span className="muted">A secret of the project</span>
  if (state.have === undefined) return <span className="muted">Loading...</span>
  if (state.have.has(name)) return <StatusMarker label="Saved in the project" tone="success" />
  const v = state.typed[name] ?? ''
  return (
    <span className="secret-value">
      <input aria-label={`Value of the secret ${name}`} type="password" autoComplete="new-password" placeholder="Value" value={v} onChange={(e) => state.onType(name, e.target.value)} />
      {v === '' ? <StatusMarker label="Missing" tone="warning" /> : v.length < MIN_SECRET ? <StatusMarker label={`At least ${MIN_SECRET} characters`} tone="warning" /> : <StatusMarker label="Filled in" tone="success" />}
    </span>
  )
}

/** For a project that switches the worker's service on: what it still lacks. */
function ProjectNeeds({ project, names }: { project: ProjectRef; names: string[] }) {
  const q = useProject(project.id)
  if (!q.data) return null
  const have = new Set(q.data.secrets.map((s) => s.name))
  const missing = names.filter((n) => !have.has(n))
  if (missing.length === 0) return null
  return (
    <Notice tone="warning" role="status" title={`${project.name} needs these secrets: ${missing.join(', ')}`}>
      Add them in <Link to={`/projects/${project.id}/settings`}>the settings of {project.name}</Link>. Its tasks wait until then.
    </Notice>
  )
}

/**
 * The secrets the Compose text uses. In a project: one line that says whether all of them have a value, and a row for
 * each one that is not a variable of the agent (those have their value in the list above).
 * On a worker (no project): which secrets each project that uses the service needs.
 * In both: values written in the text under a name that says secret. Nothing here blocks saving.
 */
export function ServiceSecrets({ compose, state, usedBy }: { compose: string; state: SecretState; usedBy: ProjectRef[] }) {
  const names = secretRefs(compose)
  const plain = plainSecretVariables(compose)
  const above = new Set(readServices(compose).flatMap((s) => s.farmEnv.map((v) => exactRef(v.value))))
  const rest = names.filter((n) => !above.has(n))
  const missing = missingSecrets(compose, state)
  return (
    <div className="stack service-warnings">
      {names.length > 0 && state.have && (
        <section className="stack" aria-label="Secrets">
          <h3 className="subhead">Secrets</h3>
          <div role="status">
            {missing.length > 0 ? (
              <Notice tone="warning" title={`Missing: ${missing.join(', ')}`}>
                You can save now. Tasks that use the service wait until every secret has a value.
              </Notice>
            ) : (
              <StatusMarker label="Every secret has a value" tone="success" />
            )}
          </div>
          {rest.length > 0 && (
            <ul className="secret-list">
              {rest.map((n) => (
                <li key={n}>
                  <code className="strong">{n}</code>
                  <SecretValue name={n} state={state} />
                </li>
              ))}
            </ul>
          )}
        </section>
      )}
      {plain.length > 0 && (
        <Notice tone="warning" role="status" title="A value is written in the text">
          <p>Everyone who opens this page can read it. Write the name of a secret instead:</p>
          <ul>
            {plain.map((v) => (
              <li key={v}>
                <code>{v}</code>: write <code>{'${' + secretNameFor(v) + '}'}</code>
              </li>
            ))}
          </ul>
        </Notice>
      )}
      {names.length > 0 && state.have === null && (
        <>
          <Notice tone="neutral" role="status">
            {usedBy.length === 0
              ? `A project that switches this service on needs the secrets ${names.join(', ')}.`
              : `Each project that uses this service needs the secrets ${names.join(', ')}.`}
          </Notice>
          {usedBy.map((p) => (
            <ProjectNeeds key={p.id} project={p} names={names} />
          ))}
        </>
      )}
    </div>
  )
}
