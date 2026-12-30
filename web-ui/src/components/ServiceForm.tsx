import { useCallback, useId, useState } from 'react'
import { ApiError, errorText } from '../api/client'
import { useProject, useProjectMutations } from '../api/hooks'
import type { Service, ServiceField, ServiceInput } from '../api/types'
import { Button, Dialog, Field, HelpTip, Notice } from '../ui'
import { ServiceConnect } from './ServiceConnect'
import { MIN_SECRET, ServiceSecrets, type SecretState } from './ServiceSecrets'
import { secretRefs } from '../lib/composeSecrets'

/** The kinds of an existing service. A kind only fills the rows; the server treats them all alike. */
export const EXISTING_KINDS: { id: string; label: string; rows: { key: string; secret: boolean }[] }[] = [
  { id: 'postgres', label: 'Postgres', rows: [{ key: 'Host', secret: false }, { key: 'Port', secret: false }, { key: 'Database', secret: false }, { key: 'User', secret: false }, { key: 'Password', secret: true }] },
  { id: 'mysql', label: 'MySQL', rows: [{ key: 'Host', secret: false }, { key: 'Port', secret: false }, { key: 'Database', secret: false }, { key: 'User', secret: false }, { key: 'Password', secret: true }] },
  { id: 'redis', label: 'Redis', rows: [{ key: 'Host', secret: false }, { key: 'Port', secret: false }, { key: 'Password', secret: true }] },
  { id: 'http', label: 'Web API', rows: [{ key: 'URL', secret: false }, { key: 'Token', secret: true }] },
  { id: 'ssh', label: 'SSH', rows: [{ key: 'Host', secret: false }, { key: 'User', secret: false }, { key: 'Password', secret: true }] },
  { id: 'other', label: 'Other', rows: [{ key: '', secret: false }] },
]

/** A readable name of a kind, for the list. */
export function kindLabel(kind: string): string {
  return EXISTING_KINDS.find((k) => k.id === kind)?.label ?? (kind === 'compose' ? 'Compose' : kind.charAt(0).toUpperCase() + kind.slice(1))
}

/** CRM_DB_HOST from the name "crm-db" and the label "Host". */
export function suggestEnv(name: string, label: string): string {
  const up = (s: string) => s.toUpperCase().replace(/[^A-Z0-9]+/g, '_').replace(/^_+|_+$/g, '')
  const joined = [up(name), up(label)].filter(Boolean).join('_')
  return /^[A-Z]/.test(joined) ? joined : joined ? `APP_${joined}` : ''
}

interface Row {
  key: string
  env: string
  /** the person typed the variable: it no longer follows the name */
  envEdited: boolean
  secret: boolean
  value: string
  /** a value is saved on the server */
  saved: boolean
  /** it was a secret when it was loaded */
  wasSecret: boolean
}

const MAX_ROWS = 20

function rowsOf(s: Service | undefined, kind: string): Row[] {
  if (s) return s.fields.map((f) => ({ key: f.key, env: f.env, envEdited: true, secret: f.secret, value: f.secret ? '' : f.value, saved: f.secret && f.has_value, wasSecret: f.secret }))
  const k = EXISTING_KINDS.find((x) => x.id === kind) ?? EXISTING_KINDS[0]!
  return k.rows.map((r) => ({ key: r.key, env: '', envEdited: false, secret: r.secret, value: '', saved: false, wasSecret: false }))
}

export interface FormTarget {
  /** the service being changed; none when adding */
  service?: Service
  type: 'external' | 'started'
  /** for started: the preset id, or compose */
  preset?: { id: string; name: string; compose: string }
}

/** Add or change a service. For an existing one: name, kind, rows of label and value. For a started one: the Compose text. */
export function ServiceForm({
  target,
  owner,
  ownerId,
  busy,
  error,
  onSave,
  onClose,
}: {
  target: FormTarget
  /** whose service it is: a project (secrets can be added here) or a worker */
  owner: 'projects' | 'workers'
  ownerId: number
  busy: boolean
  error: unknown
  onSave: (input: ServiceInput) => void
  onClose: () => void
}) {
  const id = useId()
  const s = target.service
  const started = target.type === 'started'
  const [name, setName] = useState(s?.name ?? target.preset?.name ?? '')
  const [note, setNote] = useState(s?.note ?? '')
  const [kind, setKind] = useState(s?.kind || 'postgres')
  const [compose, setCompose] = useState(s?.compose ?? target.preset?.compose ?? '')
  const [rows, setRows] = useState<Row[]>(() => (started ? [] : rowsOf(s, s?.kind || 'postgres')))
  const [local, setLocal] = useState<Record<string, string>>({})
  // the values of project secrets typed in this form; they are saved just before the service
  const inProject = owner === 'projects'
  const project = useProject(inProject ? ownerId : 0)
  const { putSecret } = useProjectMutations(ownerId)
  const [typed, setTyped] = useState<Record<string, string>>({})
  const secrets: SecretState = {
    have: !inProject ? null : project.data && new Set(project.data.secrets.map((x) => x.name)),
    typed,
    onType: (n, v) => setTyped((t) => ({ ...t, [n]: v })),
  }
  const [unfinished, setUnfinished] = useState<string[]>([])
  const onInvalid = useCallback((service: string, bad: boolean) => setUnfinished((l) => (l.includes(service) === bad ? l : bad ? [...l, service] : l.filter((x) => x !== service))), [])

  const envOf = (r: Row) => (r.envEdited ? r.env : suggestEnv(name, r.key))
  const setRow = (i: number, patch: Partial<Row>) => setRows((all) => all.map((r, j) => (j === i ? { ...r, ...patch } : r)))
  const api = error instanceof ApiError ? error.fields : {}
  const fieldError = (k: string) => local[k] ?? api[k]
  const known = new Set(['name', 'note', 'compose', ...rows.flatMap((_, i) => [`fields.${i}.env`, `fields.${i}.key`, `fields.${i}.value`])])
  const other = Object.entries(api).filter(([k]) => !known.has(k)).map(([, v]) => v)
  const kindOf = s?.kind ?? kind

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    if (busy || putSecret.isPending) return
    const bad: Record<string, string> = {}
    rows.forEach((r, i) => {
      // a saved secret that becomes visible is never shown again, so its value must be typed
      if (r.wasSecret && !r.secret && r.value === '') bad[`fields.${i}.value`] = 'Type the value again. A saved secret is never shown.'
      if (r.secret && !r.saved && r.value === '') bad[`fields.${i}.value`] = 'Type a value.'
      if (r.secret && r.value !== '' && r.value.length < 4) bad[`fields.${i}.value`] = 'Use at least 4 characters.'
    })
    const values = started ? secretRefs(compose).filter((n) => secrets.have && !secrets.have.has(n) && (typed[n] ?? '') !== '') : []
    if (started && unfinished.length > 0) bad.variables = `Finish or remove the marked variables of ${unfinished.join(', ')}.`
    else if (values.some((n) => typed[n]!.length < MIN_SECRET)) bad.variables = `A secret has at least ${MIN_SECRET} characters.`
    setLocal(bad)
    if (Object.keys(bad).length > 0) return
    try {
      for (const n of values) await putSecret.mutateAsync({ name: n, value: typed[n]! })
    } catch {
      return // the error is shown above the buttons; what was typed stays
    }
    const fields: ServiceField[] = started ? [] : rows.map((r) => ({ key: r.key, env: envOf(r), secret: r.secret, value: r.value, has_value: false }))
    onSave({ name, type: target.type, kind: started ? (s?.kind ?? target.preset?.id ?? 'compose') : kindOf, note, fields, compose: started ? compose : '' })
  }

  const title = s ? `Change ${s.name}` : started ? (target.preset && target.preset.id !== 'compose' ? `Add ${kindLabel(target.preset.id)}` : 'Add your own Compose') : 'Add an existing service'

  return (
    <Dialog title={title} onClose={onClose} wide>
      <form className="stack" onSubmit={(e) => void submit(e)} noValidate>
        <Field label="Name" htmlFor={`${id}-name`} error={fieldError('name')} hint={started ? 'The step reaches the service by this name.' : 'Letters, digits and dashes.'}>
          <input id={`${id}-name`} className="mono" value={name} onChange={(e) => setName(e.target.value)} autoComplete="off" spellCheck={false} placeholder={started ? 'postgres' : 'crm-db'} />
        </Field>
        {!started && !s && (
          <Field label="Kind" htmlFor={`${id}-kind`} hint="Only fills the rows below.">
            <select
              id={`${id}-kind`}
              value={kind}
              onChange={(e) => {
                setKind(e.target.value)
                // a new kind replaces rows nobody has touched
                setRows((all) => (all.every((r) => r.value === '' && !r.envEdited) ? rowsOf(undefined, e.target.value) : all))
              }}
            >
              {EXISTING_KINDS.map((k) => (
                <option key={k.id} value={k.id}>
                  {k.label}
                </option>
              ))}
            </select>
          </Field>
        )}
        {started ? (
          <>
          <Field
            label="Compose text"
            htmlFor={`${id}-compose`}
            help="service.compose"
            error={fieldError('compose')}
            hint="Starts empty for every step and is removed after it."
            warning="This text is not secret. For passwords use ${FARM_PASSWORD}, or ${NAME} of a project secret."
          >
            <textarea id={`${id}-compose`} className="mono compose-text" rows={14} value={compose} onChange={(e) => setCompose(e.target.value)} spellCheck={false} placeholder={'services:\n  db:\n    image: postgres:17'} />
          </Field>
          <ServiceConnect compose={compose} note={note} onCompose={setCompose} secrets={secrets} onInvalid={onInvalid} />
          <ServiceSecrets compose={compose} state={secrets} usedBy={s?.used_by ?? []} />
          </>
        ) : (
          <div className="stack">
            <Notice tone="warning">Use a test account, not production: the agent can read the password.</Notice>
            <div className="title-row">
              <h3 className="subhead">Values</h3>
              <HelpTip id="service.variable" />
            </div>
            <div className="service-rows">
              {rows.map((r, i) => (
                <div key={i} className="service-row">
                  <div className="service-row-main">
                    <input aria-label={`Label of row ${i + 1}`} placeholder="Label" value={r.key} onChange={(e) => setRow(i, { key: e.target.value })} autoComplete="off" />
                    {r.secret ? (
                      <input
                        aria-label={`Value of ${r.key || `row ${i + 1}`}`}
                        type="password"
                        autoComplete="new-password"
                        placeholder={r.saved ? 'Saved. Type to replace.' : 'Value'}
                        value={r.value}
                        onChange={(e) => setRow(i, { value: e.target.value })}
                      />
                    ) : (
                      <input aria-label={`Value of ${r.key || `row ${i + 1}`}`} placeholder="Value" value={r.value} onChange={(e) => setRow(i, { value: e.target.value })} autoComplete="off" />
                    )}
                    <input
                      aria-label={`Variable of ${r.key || `row ${i + 1}`}`}
                      className="mono"
                      placeholder="VARIABLE"
                      value={envOf(r)}
                      onChange={(e) => setRow(i, { env: e.target.value.toUpperCase(), envEdited: true })}
                      autoComplete="off"
                      spellCheck={false}
                    />
                  </div>
                  <div className="service-row-side">
                    <label className="check-row">
                      <input type="checkbox" checked={r.secret} onChange={(e) => setRow(i, { secret: e.target.checked, value: '' })} />
                      <span>Secret</span>
                    </label>
                    <Button small variant="danger-text" aria-label={`Remove row ${i + 1}`} onClick={() => setRows((all) => all.filter((_, j) => j !== i))}>
                      Remove
                    </Button>
                  </div>
                  {(fieldError(`fields.${i}.env`) || fieldError(`fields.${i}.value`) || fieldError(`fields.${i}.key`)) && (
                    <div className="field-error" role="alert">
                      {[fieldError(`fields.${i}.key`), fieldError(`fields.${i}.env`), fieldError(`fields.${i}.value`)].filter(Boolean).join(' ')}
                    </div>
                  )}
                </div>
              ))}
            </div>
            {rows.length < MAX_ROWS && (
              <div>
                <Button small onClick={() => setRows((all) => [...all, { key: '', env: '', envEdited: false, secret: false, value: '', saved: false, wasSecret: false }])}>
                  Add a row
                </Button>
              </div>
            )}
          </div>
        )}
        <Field label="Note" htmlFor={`${id}-note`} error={fieldError('note')} hint="The agent reads it. Say what the service is for.">
          <input id={`${id}-note`} value={note} onChange={(e) => setNote(e.target.value)} maxLength={500} />
        </Field>
        {other.length > 0 && (
          <Notice tone="error" role="alert">
            {other.join(' ')}
          </Notice>
        )}
        {error != null && !(error instanceof ApiError && Object.keys(error.fields).length > 0) && (
          <Notice tone="error" role="alert">
            {errorText(error)}
          </Notice>
        )}
        {(local.variables || putSecret.isError) && (
          <Notice tone="error" role="alert">
            {local.variables || errorText(putSecret.error)}
          </Notice>
        )}
        <div className="row-end">
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" variant="primary" busy={busy || putSecret.isPending}>
            {s ? 'Save' : 'Add service'}
          </Button>
        </div>
      </form>
    </Dialog>
  )
}
