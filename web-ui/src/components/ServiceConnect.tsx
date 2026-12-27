import { useId, useState } from 'react'
import { farmEnvSnippet, readServices, setFarmEnv, type ServiceInfo } from '../lib/composeFarmEnv'
import { buildVars, CONN_TYPES, formProblem, prefill, secretDefault, type ConnForm, type ConnType, type PasswordMode } from '../lib/serviceConnect'
import { Button, Notice } from '../ui'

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
      <p>It gets only the name of the service as the host. Set the variables below, or write in the Note how to connect.</p>
    </Notice>
  )
}

/** One service: what the agent gets now, and fields to write the variables into the text. */
function ServiceConnectRow({ info, others, compose, onCompose }: { info: ServiceInfo; others: ServiceInfo[]; compose: string; onCompose: (t: string) => void }) {
  const id = useId()
  const [form, setForm] = useState<ConnForm>(() => prefill(info))
  const [message, setMessage] = useState('')
  const [snippet, setSnippet] = useState('')
  const set = (patch: Partial<ConnForm>) => {
    setMessage('')
    setForm((f) => ({ ...f, ...patch }))
  }
  const problem = formProblem(form)

  function write() {
    setSnippet('')
    const vars = buildVars(info.name, form)
    for (const v of vars) {
      const clash = others.find((o) => o.farmEnv.some((e) => e.name === v.name))
      if (clash) {
        setMessage(`${v.name} is already set by the service ${clash.name}. Rename the service or the variable.`)
        return
      }
    }
    const r = setFarmEnv(compose, info.name, vars)
    if (r.ok) {
      onCompose(r.text)
      setMessage('Written into the text.')
    } else {
      setSnippet(farmEnvSnippet(vars))
      setMessage(`${r.reason} Paste these lines under ${info.name} yourself.`)
    }
  }

  return (
    <details className="connect-row" open={!info.hasFarmEnv}>
      <summary>
        <code className="strong">{info.name}</code>
        <span className="muted">{info.hasFarmEnv ? ` ${info.farmEnv.length > 0 ? info.farmEnv.length : ''} variables` : ' no variables yet'}</span>
      </summary>
      <div className="stack">
        <p className="muted">
          Host: <code>{info.name}</code>
          {info.farmEnv.length > 0 ? '. Variables now:' : ''}
        </p>
        {info.farmEnv.length > 0 && (
          <ul className="connect-vars">
            {info.farmEnv.map((v) => (
              <li key={v.name}>
                <code>{v.name}</code> = <code>{v.value}</code>
              </li>
            ))}
          </ul>
        )}
        <div className="connect-grid">
          <label htmlFor={`${id}-type`}>
            Type
            <select
              id={`${id}-type`}
              value={form.type}
              onChange={(e) => {
                const next = prefill(info, e.target.value as ConnType)
                set({ type: next.type, port: next.port, user: next.user, database: next.database, password: next.password, passwordSecret: next.passwordSecret })
              }}
            >
              {CONN_TYPES.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.label}
                </option>
              ))}
            </select>
          </label>
          <label htmlFor={`${id}-port`}>
            Port
            <input id={`${id}-port`} inputMode="numeric" value={form.port} onChange={(e) => set({ port: e.target.value })} autoComplete="off" />
          </label>
          <label htmlFor={`${id}-user`}>
            User
            <input id={`${id}-user`} value={form.user} onChange={(e) => set({ user: e.target.value })} autoComplete="off" spellCheck={false} />
          </label>
          <label htmlFor={`${id}-db`}>
            Database
            <input id={`${id}-db`} value={form.database} onChange={(e) => set({ database: e.target.value })} autoComplete="off" spellCheck={false} />
          </label>
          <label htmlFor={`${id}-pw`}>
            Password
            <select
              id={`${id}-pw`}
              value={form.password}
              onChange={(e) => {
                const password = e.target.value as PasswordMode
                set({ password, passwordSecret: password === 'secret' && form.passwordSecret === '' ? secretDefault(info.name, 'PASSWORD') : form.passwordSecret })
              }}
            >
              <option value="none">None</option>
              <option value="step">Password of the step</option>
              <option value="secret">Secret of the project</option>
            </select>
          </label>
          {form.password === 'secret' && (
            <label htmlFor={`${id}-pws`}>
              Secret name
              <input id={`${id}-pws`} className="mono" value={form.passwordSecret} onChange={(e) => set({ passwordSecret: e.target.value.toUpperCase() })} autoComplete="off" spellCheck={false} />
            </label>
          )}
          <label htmlFor={`${id}-token`}>
            Token or key, secret name
            <input
              id={`${id}-token`}
              className="mono"
              placeholder={secretDefault(info.name, 'TOKEN')}
              value={form.tokenSecret}
              onChange={(e) => set({ tokenSecret: e.target.value.toUpperCase() })}
              autoComplete="off"
              spellCheck={false}
            />
          </label>
        </div>
        {form.extra.map((e, i) => (
          <div key={i} className="connect-extra">
            <input
              aria-label={`Extra variable ${i + 1}`}
              className="mono"
              placeholder="NAME"
              value={e.name}
              onChange={(ev) => set({ extra: form.extra.map((x, j) => (j === i ? { ...x, name: ev.target.value.toUpperCase() } : x)) })}
              autoComplete="off"
              spellCheck={false}
            />
            <input
              aria-label={`Value of extra variable ${i + 1}`}
              placeholder="value"
              value={e.value}
              onChange={(ev) => set({ extra: form.extra.map((x, j) => (j === i ? { ...x, value: ev.target.value } : x)) })}
              autoComplete="off"
            />
            <Button small variant="danger-text" aria-label={`Remove extra variable ${i + 1}`} onClick={() => set({ extra: form.extra.filter((_, j) => j !== i) })}>
              Remove
            </Button>
          </div>
        ))}
        <div className="row-end connect-actions">
          <Button small onClick={() => set({ extra: [...form.extra, { name: '', value: '' }] })}>
            Add a variable
          </Button>
          <Button small variant="primary" disabled={problem !== ''} aria-label={`Write the variables of ${info.name} into the text`} onClick={write}>
            Write into the text
          </Button>
        </div>
        {problem !== '' && <p className="field-error">{problem}</p>}
        {message !== '' && <p role="status">{message}</p>}
        {snippet !== '' && <pre className="mono connect-snippet">{snippet}</pre>}
      </div>
    </details>
  )
}

/**
 * "What the agent gets": for each service of the text its host and variables, and fields that write them into
 * the text. The text stays the only source of truth.
 */
export function ServiceConnect({ compose, note, onCompose }: { compose: string; note: string; onCompose: (t: string) => void }) {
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
          <h3 className="subhead">What the agent gets</h3>
          <p className="muted">
            <code>environment</code> is for the service itself. The agent gets only the host (the name of the service) and the variables of <code>x-farm-env</code>.
          </p>
          {services.map((s) => (
            <ServiceConnectRow key={s.name} info={s} others={services.filter((o) => o.name !== s.name)} compose={compose} onCompose={onCompose} />
          ))}
        </section>
      )}
    </div>
  )
}
