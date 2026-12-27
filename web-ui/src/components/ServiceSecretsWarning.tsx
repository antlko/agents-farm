import { useState } from 'react'
import { Link } from 'react-router'
import { errorText } from '../api/client'
import { useProject, useProjectMutations } from '../api/hooks'
import type { ProjectRef } from '../api/types'
import { plainSecretVariables, secretNameFor, secretRefs } from '../lib/composeSecrets'
import { Button, Notice } from '../ui'

/** One missing secret: its name, a password box and a button that saves it in the project. */
function MissingRow({ projectId, name, onAdded }: { projectId: number; name: string; onAdded: (name: string) => void }) {
  const m = useProjectMutations(projectId)
  const [value, setValue] = useState('')
  const add = () => {
    if (value.length < 4 || m.putSecret.isPending) return
    m.putSecret.mutate({ name, value }, { onSuccess: () => { setValue(''); onAdded(name) } })
  }
  return (
    <li className="missing-secret">
      <div className="secret-row">
        <code className="strong">{name}</code>
        <input
          aria-label={`Value of the secret ${name}`}
          type="password"
          autoComplete="new-password"
          placeholder="Value"
          value={value}
          onChange={(e) => setValue(e.target.value)}
          onKeyDown={(e) => {
            // Enter adds this secret; it must not save the service form around it
            if (e.key === 'Enter') {
              e.preventDefault()
              add()
            }
          }}
        />
        <Button small variant="primary" aria-label={`Add secret ${name}`} busy={m.putSecret.isPending} disabled={value.length < 4} onClick={add}>
          Add secret
        </Button>
      </div>
      {m.putSecret.isError && (
        <p className="field-error" role="alert">
          {errorText(m.putSecret.error)}
        </p>
      )}
    </li>
  )
}

/** The secrets of the text that this project does not have yet. All of them are listed, each can be added here. */
function ProjectMissing({ projectId, names }: { projectId: number; names: string[] }) {
  const project = useProject(projectId)
  const [added, setAdded] = useState<string[]>([])
  const [last, setLast] = useState('')
  const have = new Set([...(project.data?.secrets ?? []).map((s) => s.name), ...added])
  const missing = names.filter((n) => !have.has(n))
  return (
    <>
      {project.data && missing.length > 0 && (
        <Notice tone="warning" role="status" title={`Add these secrets to the project: ${missing.join(', ')}`}>
          <p>The service uses them, and the project does not have them yet. You can still save now.</p>
          <ul className="missing-secrets">
            {missing.map((n) => (
              <MissingRow
                key={n}
                projectId={projectId}
                name={n}
                onAdded={(x) => {
                  setAdded((a) => [...a, x])
                  setLast(x)
                }}
              />
            ))}
          </ul>
        </Notice>
      )}
      <p className="visually-hidden" role="status">
        {last ? `The secret ${last} was added.` : ''}
      </p>
    </>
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
 * Warnings under the Compose text. They never block saving.
 * In a project: the secrets it lacks, with a box to add each one here.
 * On a worker (no project): which secrets each project that uses the service needs.
 * In both: values written in the text under a name that says secret.
 */
export function ServiceSecretsWarning({ compose, projectId, usedBy }: { compose: string; projectId?: number; usedBy: ProjectRef[] }) {
  const names = secretRefs(compose)
  const plain = plainSecretVariables(compose)
  return (
    <div className="stack service-warnings">
      {plain.length > 0 && (
        <Notice tone="warning" role="status" title="A value is written in the text">
          <p>Add each one as a secret and write its name in the text.</p>
          <ul>
            {plain.map((v) => (
              <li key={v}>
                <code>{v}</code>: write <code>{'${' + secretNameFor(v) + '}'}</code>
              </li>
            ))}
          </ul>
        </Notice>
      )}
      {names.length > 0 && projectId !== undefined && <ProjectMissing projectId={projectId} names={names} />}
      {names.length > 0 && projectId === undefined && (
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
