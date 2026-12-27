import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { Check, Loader } from 'lucide-react'
import { useCreateLlmToken, useLlmTokenStatus } from '../api/hooks'
import { Button, CopyCommand, ErrorState, HelpTip, Loading, Notice } from '../ui'
import { useNow } from '../lib/useNow'
import { isLocalAddress } from './ConnectWorkerDialog'

function minutesLeft(expiresAt: string, now: Date): number {
  return Math.max(0, Math.floor((new Date(expiresAt).getTime() - now.getTime()) / 60000))
}

type OsTab = 'linux' | 'macos' | 'windows'
const TABS: { key: OsTab; label: string }[] = [
  { key: 'linux', label: 'Linux' },
  { key: 'macos', label: 'macOS' },
  { key: 'windows', label: 'Windows' },
]

/** "Only a model": a machine that runs a model server and nothing else. One command, no worker, no Docker. */
export function ConnectLlm({ publicUrl, onClose }: { publicUrl: string | undefined; onClose: () => void }) {
  const create = useCreateLlmToken()
  const started = useRef(false)
  const now = useNow(15_000)
  const [port, setPort] = useState('')
  const portOk = /^\d{1,5}$/.test(port.trim()) && Number(port) >= 1 && Number(port) <= 65535
  const portErr = port.trim() !== '' && !portOk ? 'A port is a number from 1 to 65535.' : ''
  const [os, setOs] = useState<OsTab>('linux')
  const command = (c: string, win: boolean) => (portOk ? `${c} ${win ? '-ModelPort' : '--model-port'} ${Number(port)}` : c)

  useEffect(() => {
    if (started.current) return
    started.current = true
    create.mutate()
  }, [create])

  const token = create.data
  const status = useLlmTokenStatus(token?.id ?? null)
  const connected = status.data?.status === 'used' ? status.data.node : null
  const left = token ? minutesLeft(token.expires_at, now) : 0
  const expired = status.data?.status === 'expired' || (!!token && !connected && left <= 0 && new Date(token.expires_at) <= now)

  function again() {
    started.current = true
    create.reset()
    create.mutate()
  }

  return (
    <div className="stack">
      <p>
        A model machine only serves a model. It runs no agents and needs no Docker. A worker on another machine uses its model. <HelpTip id="control.llm" />
      </p>
      <p className="muted">Works with Strata, Ollama or any OpenAI-compatible server (LM Studio, llama.cpp, vLLM, Basalt).</p>
      {isLocalAddress(publicUrl) && (
        <Notice tone="warning" title="This server address only works on this computer">
          The command points at <code>{publicUrl}</code>, which another machine cannot reach. Set <code>PUBLIC_URL</code> on the server to an address that machine can open (for example its Tailscale name), restart the server and open this window again.
        </Notice>
      )}

      {create.isPending && <Loading label="Creating a one-time command..." />}
      {create.isError && <ErrorState error={create.error} onRetry={again} />}
      {token && !expired && !connected && (
        <>
          <div role="tablist" aria-label="Operating system" className="tabs tabs-inline">
            {TABS.map((t) => (
              <button key={t.key} role="tab" type="button" aria-selected={os === t.key} className={`tab${os === t.key ? ' tab-active' : ''}`} onClick={() => setOs(t.key)}>
                {t.label}
              </button>
            ))}
          </div>
          {os === 'windows' ? (
            <ol className="steps">
              <li>Start the model server on the Windows machine and leave it running.</li>
              <li>
                Open <strong>PowerShell</strong> there, paste this command and press Enter. No administrator rights are needed.
                <CopyCommand command={command(token.command, true)} />
              </li>
            </ol>
          ) : (
            <ol className="steps">
              <li>Start the model server on this {os === 'macos' ? 'Mac' : 'Linux machine'} and leave it running.</li>
              <li>
                Open a <strong>terminal</strong> there and paste this command. No sudo is needed. It connects the machine, then keeps running: leave the window open.
                <CopyCommand command={command(token.command_sh, false)} />
              </li>
              <li>
                After a restart, start it again with <code>farm-llm run</code>.
              </li>
            </ol>
          )}
          <details className="help">
            <summary>The command cannot find the model server?</summary>
            <div className="stack">
              <label htmlFor="llm-port" className="field-label">
                Port of the model server
              </label>
              <input id="llm-port" type="text" inputMode="numeric" spellCheck={false} value={port} onChange={(e) => setPort(e.target.value)} aria-invalid={portErr ? true : undefined} aria-describedby={portErr ? 'llm-port-err' : 'llm-port-hint'} />
              {portErr && (
                <p id="llm-port-err" className="field-error" role="alert">
                  {portErr}
                </p>
              )}
              <p id="llm-port-hint" className="sub">
                It is in the server's address: 5000 in http://127.0.0.1:5000. The command above changes as you type.
              </p>
            </div>
          </details>
          <p className="muted">Works once, expires in {left} min. Do not share it: it connects a machine to your farm.</p>
          <div className="waiting" role="status" aria-live="polite">
            <Loader size={16} className="spin" aria-hidden="true" />
            <span>Waiting for the machine...</span>
          </div>
        </>
      )}
      {token && expired && !connected && (
        <Notice tone="warning" title="This command has expired">
          <Button onClick={again}>Get a new command</Button>
        </Notice>
      )}
      {connected && (
        <div className="connected" role="status" aria-live="polite">
          <Check size={18} aria-hidden="true" />
          <div>
            <p className="state-title">{connected.name} is connected</p>
            <p className="muted">
              See its memory and models on the{' '}
              <Link to={`/llm-nodes/${connected.id}`} onClick={onClose}>
                {connected.name} page
              </Link>
              .
            </p>
          </div>
          <Button variant="primary" onClick={onClose}>
            Done
          </Button>
        </div>
      )}
    </div>
  )
}
