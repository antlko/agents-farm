import { useState } from 'react'
import { CopyCommand, HelpTip } from '../ui'
import { LOCAL_HARNESSES, LOCAL_SERVERS, LOGIN_COMMAND, checklist, exampleUrl, localUrl, serverOf, setupCommand, type LocalHarness, type LocalServer, type LocalWhere } from '../lib/localModel'

/** Local model: the server, the harness to use, what the machine needs for it, and the commands to copy. */
export function LocalModelSteps({ idPrefix = 'local' }: { idPrefix?: string }) {
  const [harness, setHarness] = useState<LocalHarness>('opencode')
  const [where, setWhere] = useState<LocalWhere>('here')
  const [server, setServer] = useState<LocalServer>('ollama')
  const [typed, setTyped] = useState('')
  const url = localUrl(typed, where, server)
  const sv = serverOf(server)
  return (
    <div className="stack">
      <div className="row-gap">
        <label htmlFor={`${idPrefix}-server`} className="field-label">
          Model server
        </label>
        <select
          id={`${idPrefix}-server`}
          value={server}
          onChange={(e) => {
            setServer(e.target.value as LocalServer)
            setTyped('')
          }}
        >
          {LOCAL_SERVERS.map((x) => (
            <option key={x.key} value={x.key}>
              {x.label}
            </option>
          ))}
        </select>
        <label htmlFor={`${idPrefix}-where`} className="field-label">
          Where is the model
        </label>
        <select
          id={`${idPrefix}-where`}
          value={where}
          onChange={(e) => {
            setWhere(e.target.value as LocalWhere)
            setTyped('')
          }}
        >
          <option value="here">On the worker machine</option>
          <option value="other">On another machine</option>
        </select>
        <label htmlFor={`${idPrefix}-harness`} className="field-label">
          Agent program
        </label>
        <select id={`${idPrefix}-harness`} value={harness} onChange={(e) => setHarness(e.target.value as LocalHarness)}>
          {LOCAL_HARNESSES.map((h) => (
            <option key={h.key} value={h.key}>
              {h.label}
            </option>
          ))}
        </select>
      </div>
      <label htmlFor={`${idPrefix}-url`} className="field-label">
        Address of the model, as the worker's containers see it
      </label>
      <input id={`${idPrefix}-url`} type="text" spellCheck={false} value={typed} placeholder={exampleUrl(where, server)} onChange={(e) => setTyped(e.target.value)} />
      <p className="sub">{sv.port ? `Usual port: ${sv.port}${sv.sharedPort ? ` (${sv.sharedPort} when shared to other machines)` : ''}. ` : ''}farm-node doctor is the proof.</p>
      <ul className="bullets">
        {checklist(where, harness, server).map((t) => (
          <li key={t}>{t}</li>
        ))}
      </ul>
      {url ? (
        <>
          <CopyCommand command={setupCommand(url, harness)} />
          <p className="sub">If the server asks for a key:</p>
          <CopyCommand command={LOGIN_COMMAND} />
        </>
      ) : (
        <p className="sub">Type the address of the server (http://IP-or-name:port) to get the command.</p>
      )}
    </div>
  )
}

/** Folded, closed by default: the Connect worker dialog and the worker page. */
export function LocalModelFold({ idPrefix = 'local-dialog' }: { idPrefix?: string }) {
  const [open, setOpen] = useState(false)
  return (
    <details className="help" onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary>Local model</summary>
      {open && (
        <>
          <div className="title-row">
            <span className="sub">A model you serve yourself</span>
            <HelpTip id="worker.local" />
          </div>
          <LocalModelSteps idPrefix={idPrefix} />
        </>
      )}
    </details>
  )
}
