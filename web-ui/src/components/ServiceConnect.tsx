import { useEffect, useId, useRef, useState } from 'react'
import { farmEnvSnippet, readServices, writeFarmEnv, type ServiceInfo } from '../lib/composeFarmEnv'
import { buildVars, CONN_TYPES, prefill, rowProblem, rowsFrom, rowValue, type ConnType, type VarRow } from '../lib/serviceConnect'
import { Button, HelpTip, Notice } from '../ui'
import { SecretValue, type SecretState } from './ServiceSecrets'

/** Services of the text that tell the agent nothing about how to connect: no x-farm-env, and the note is empty. */
export function unknownServices(compose: string, note: string): string[] {
  if (note.trim() !== '') return []
  return readServices(compose).filter((s) => !s.hasFarmEnv).map((s) => s.name)
}

/** The amber warning. It never blocks saving. */
export function ConnectWarning({ compose, note }: { compose: string; note: string }) {
  const names = unknownServices(compose, note)
  if (names.length === 0) return null
  return (
    <Notice tone="warning" role="status" title={`The agent does not know how to connect to: ${names.join(', ')}`}>
      <p>It gets only the name of the service as the host. Add variables below, or write in the Note how to connect.</p>
    </Notice>
  )
}

const blank = (r: VarRow) => r.name === '' && r.value === '' && !r.secret

/** One service: the variables the agent gets, as rows of key and value. A change goes into the text at once. */
function ServiceVars({ info, others, compose, onCompose, secrets, onInvalid }: { info: ServiceInfo; others: ServiceInfo[]; compose: string; onCompose: (t: string) => void; secrets: SecretState; onInvalid: (service: string, bad: boolean) => void }) {
  const id = useId()
  const now = JSON.stringify(info.farmEnv)
  const [rows, setRows] = useState<VarRow[]>(() => rowsFrom(info.farmEnv))
  const [type, setType] = useState<ConnType>(() => prefill(info).type)
  /** why the text could not be changed, with the lines to paste */
  const [failed, setFailed] = useState<{ reason: string; snippet: string } | null>(null)
  // what these rows say is in the text; when the text says something else, a person has edited it there
  const written = useRef(now)
  useEffect(() => {
    if (now === written.current) return
    written.current = now
    const read = rowsFrom(JSON.parse(now))
    // a row that is not finished is not in the text: it stays
    setRows((old) => [...read, ...old.filter((r) => r.was === undefined && !blank(r) && !read.some((x) => x.name === r.name))])
    setFailed(null)
  }, [now])

  const problemOf = (list: VarRow[], i: number): string => {
    const r = list[i]!
    if (blank(r)) return ''
    if (r.name !== '' && list.some((x, j) => j < i && x.name === r.name)) return `${r.name} is here twice.`
    const clash = others.find((o) => o.farmEnv.some((e) => e.name === r.name))
    return clash ? `${r.name} is already set by the service ${clash.name}.` : rowProblem(r)
  }
  const bad = rows.some((_, i) => problemOf(rows, i) !== '')
  useEffect(() => {
    onInvalid(info.name, bad)
    return () => onInvalid(info.name, false)
  }, [bad, info.name, onInvalid])

  function change(next: VarRow[]) {
    setRows(next)
    // an unfinished row changes nothing in the text; the form cannot be saved until it is finished or removed
    if (next.some((_, i) => problemOf(next, i) !== '')) return
    const vars = next.filter((r) => !blank(r)).map((r) => ({ name: r.name, value: rowValue(r), was: r.was }))
    const out = writeFarmEnv(compose, info.name, vars)
    if (!out.ok) {
      setFailed({ reason: out.reason, snippet: farmEnvSnippet(vars) })
      return
    }
    setFailed(null)
    written.current = JSON.stringify(readServices(out.text).find((s) => s.name === info.name)?.farmEnv ?? [])
    setRows(next.map((r) => (blank(r) ? r : { ...r, was: r.name })))
    onCompose(out.text)
  }
  const patch = (i: number, p: Partial<VarRow>) => change(rows.map((r, j) => (j === i ? { ...r, ...p } : r)))

  function rename(i: number, name: string) {
    const r = rows[i]!
    // The secret is called like the key, unless the text names another one or the project has its value already. A value
    // typed for it moves along.
    const follows = r.secret && (r.secretName === '' || (r.secretName === r.name && !(r.loaded && secrets.have?.has(r.secretName))))
    const value = follows ? secrets.typed[r.secretName] || (r.secretName === '' ? r.value : '') : ''
    if (value !== '') {
      secrets.onType(r.secretName, '')
      secrets.onType(name, value)
    }
    patch(i, { name, secretName: follows ? name : r.secretName })
  }
  function toggleSecret(i: number, on: boolean) {
    const r = rows[i]!
    if (on && r.value !== '' && !r.value.includes('${') && r.name !== '' && secrets.have && !secrets.have.has(r.name)) secrets.onType(r.name, r.value)
    // the plain value stays in the row: it comes back when Secret is not ticked any more
    patch(i, on ? { secret: true, secretName: r.name, loaded: false } : { secret: false, secretName: '' })
  }

  return (
    <div className="connect-row stack" role="group" aria-label={`Variables of ${info.name}`}>
      <code className="strong">{info.name}</code>
      {rows.length > 0 && (
        <div className="kv-rows">
          {rows.map((r, i) => {
            const what = r.name || `row ${i + 1}`
            const problem = problemOf(rows, i)
            return (
              <div key={i} className="kv-row">
                <input aria-label={`Key of row ${i + 1}`} className="mono" placeholder="KEY" value={r.name} aria-invalid={problem ? true : undefined} onChange={(e) => rename(i, e.target.value.toUpperCase())} autoComplete="off" spellCheck={false} />
                {r.secret ? (
                  r.secretName === '' ? <span className="muted">Type the key first</span> : <SecretValue name={r.secretName} state={secrets} />
                ) : (
                  <input aria-label={`Value of ${what}`} placeholder="Value" value={r.value} onChange={(e) => patch(i, { value: e.target.value })} autoComplete="off" spellCheck={false} />
                )}
                <span className="service-row-side">
                  <label className="check-row">
                    <input type="checkbox" aria-label={`${what} is a secret`} checked={r.secret} onChange={(e) => toggleSecret(i, e.target.checked)} />
                    <span>Secret</span>
                  </label>
                  <Button small variant="danger-text" aria-label={`Remove ${what}`} onClick={() => change(rows.filter((_, j) => j !== i))}>
                    Remove
                  </Button>
                </span>
                {r.secret && r.secretName !== r.name && <span className="sub">The value is the secret {r.secretName}.</span>}
                {r.secret && r.value !== '' && secrets.have?.has(r.secretName) && <span className="sub">The value saved in the project is used, not the one you typed.</span>}
                {r.secret && r.value !== '' && secrets.have === null && <span className="sub">The value you typed is not kept. Each project adds its own in its settings.</span>}
                {!r.secret && r.value === '${FARM_PASSWORD}' && <span className="sub">The farm makes this password for every step.</span>}
                {problem && (
                  <span className="field-error" role="alert">
                    {problem}
                  </span>
                )}
              </div>
            )
          })}
        </div>
      )}
      <div className="row-gap">
        <Button small aria-label={`Add a variable to ${info.name}`} onClick={() => setRows([...rows, { name: '', value: '', secret: false, secretName: '' }])}>
          Add a variable
        </Button>
        {rows.length === 0 && !info.hasFarmEnv && (
          <>
            <label className="visually-hidden" htmlFor={`${id}-type`}>
              Type of {info.name}
            </label>
            <select id={`${id}-type`} className="connect-type" value={type} onChange={(e) => setType(e.target.value as ConnType)}>
              {CONN_TYPES.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.label}
                </option>
              ))}
            </select>
            <Button small aria-label={`Fill in the variables of ${info.name}`} onClick={() => change(rowsFrom(buildVars(info.name, prefill(info, type))).map((r) => ({ ...r, was: undefined })))}>
              Fill in
            </Button>
          </>
        )}
      </div>
      {failed && (
        <div role="status">
          <p>
            {failed.reason} Paste these lines under {info.name} yourself.
          </p>
          <pre className="mono connect-snippet">{failed.snippet}</pre>
        </div>
      )}
    </div>
  )
}

/**
 * "What the agent gets": for each service of the text its variables as key and value. They are written into the text,
 * which stays the only source of truth.
 */
export function ServiceConnect({ compose, note, onCompose, secrets, onInvalid }: { compose: string; note: string; onCompose: (t: string) => void; secrets: SecretState; onInvalid: (service: string, bad: boolean) => void }) {
  const services = readServices(compose)
  return (
    <div className="stack connect">
      <ConnectWarning compose={compose} note={note} />
      <p className="muted">
        <a href="/faq#services-own" target="_blank" rel="noreferrer">
          Run your own server or image
        </a>
      </p>
      {services.length > 0 && (
        <section className="stack" aria-label="What the agent gets">
          <div className="title-row">
            <h3 className="subhead">What the agent gets</h3>
            <HelpTip id="service.agent_gets" />
          </div>
          {services.map((s) => (
            <ServiceVars key={s.name} info={s} others={services.filter((o) => o.name !== s.name)} compose={compose} onCompose={onCompose} secrets={secrets} onInvalid={onInvalid} />
          ))}
        </section>
      )}
    </div>
  )
}
