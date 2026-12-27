import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { Check, Loader } from 'lucide-react'
import { useCreateWorkerToken, useSession, useWorkerTokenStatus } from '../api/hooks'
import { Button, CopyCommand, Dialog, ErrorState, Loading, Notice } from '../ui'
import { useNow } from '../lib/useNow'
import { LocalModelFold } from './LocalModel'
import { ConnectLlm } from './ConnectLlm'

type OsTab = 'linux' | 'macos' | 'windows'
const TABS: { key: OsTab; label: string }[] = [
  { key: 'linux', label: 'Linux' },
  { key: 'macos', label: 'macOS' },
  { key: 'windows', label: 'Windows (WSL2)' },
]

export function isLocalAddress(url: string | undefined): boolean {
  if (!url) return false
  try {
    const h = new URL(url).hostname.replace(/^\[|\]$/g, '')
    return h === 'localhost' || h.endsWith('.localhost') || h === '::1' || /^127\./.test(h) || h === '0.0.0.0'
  } catch {
    return /localhost|127\.0\.0\.1/.test(url)
  }
}

function minutesLeft(expiresAt: string, now: Date): number {
  return Math.max(0, Math.floor((new Date(expiresAt).getTime() - now.getTime()) / 60000))
}

/** The one command for Windows: install.ps1 of the farm prepares WSL2 and installs the worker inside it. */
export function windowsCommand(server: string, token: string, dockerDesktop = false): string {
  return `& ([scriptblock]::Create((irm ${server}/install.ps1))) -Token ${token}${dockerDesktop ? ' -DockerDesktop' : ''}`
}

function WindowsSteps({ server, token, command }: { server: string; token: string; command: string }) {
  return (
    <>
      <ol className="steps">
        <li>
          On the Windows machine open <strong>PowerShell</strong> as administrator.
        </li>
        <li>
          Paste this command and press Enter. It sets up WSL2, Ubuntu, Docker and the worker.
          <CopyCommand command={windowsCommand(server, token)} />
        </li>
        <li>The first time Windows may ask to restart, and Ubuntu asks for a new user name and password. Then run the same command again.</li>
      </ol>
      <details className="help">
        <summary>Other ways on Windows</summary>
        <ul>
          <li>
            <strong>With Docker Desktop</strong> instead of Docker inside Ubuntu, needed for a local model on the same machine. It is installed when missing:
            <CopyCommand command={windowsCommand(server, token, true)} />
          </li>
          <li>
            <strong>Ubuntu (WSL2) with Docker is already there</strong>: paste this in the Ubuntu window.
            <CopyCommand command={command} />
          </li>
          <li>
            <strong>Windows Server</strong> that works with nobody signed in: create an Ubuntu virtual machine in Hyper-V, install Docker in it and run the Linux command there. Windows Server 2022 or newer also takes the PowerShell command, without
            Docker Desktop.
          </li>
        </ul>
      </details>
    </>
  )
}

function OsSteps({ os, command, server, token }: { os: OsTab; command: string; server: string; token: string }) {
  if (os === 'windows') return <WindowsSteps server={server} token={token} command={command} />
  return (
    <ol className="steps">
      <li>{os === 'macos' ? 'Start Docker Desktop and wait until it says it is running.' : 'Make sure Docker is installed and running (docker ps works without sudo).'}</li>
      <li>Open {os === 'macos' ? 'Terminal' : 'a terminal'} on the worker machine, not on this computer unless it is the same one.</li>
      <li>
        Paste this command and press Enter.
        <CopyCommand command={command} />
      </li>
    </ol>
  )
}

export function ConnectWorkerDialog({ onClose }: { onClose: () => void }) {
  const session = useSession()
  const [kind, setKind] = useState<'worker' | 'llm'>('worker')
  return (
    <Dialog title={kind === 'llm' ? 'Connect model machine' : 'Connect worker'} onClose={onClose} wide>
      <div className="stack">
        <div role="tablist" aria-label="What to connect" className="tabs tabs-inline">
          <button role="tab" type="button" aria-selected={kind === 'worker'} className={`tab${kind === 'worker' ? ' tab-active' : ''}`} onClick={() => setKind('worker')}>
            Worker
          </button>
          <button role="tab" type="button" aria-selected={kind === 'llm'} className={`tab${kind === 'llm' ? ' tab-active' : ''}`} onClick={() => setKind('llm')}>
            Only a model
          </button>
        </div>
        {kind === 'llm' ? <ConnectLlm publicUrl={session.data?.public_url} onClose={onClose} /> : <WorkerBody onClose={onClose} />}
      </div>
    </Dialog>
  )
}

function WorkerBody({ onClose }: { onClose: () => void }) {
  const session = useSession()
  const create = useCreateWorkerToken()
  const started = useRef(false)
  const [os, setOs] = useState<OsTab>('linux')
  const now = useNow(15_000)

  useEffect(() => {
    if (started.current) return
    started.current = true
    create.mutate()
  }, [create])

  const token = create.data
  const status = useWorkerTokenStatus(token?.id ?? null)
  const connected = status.data?.status === 'used' ? status.data.worker : null
  const left = token ? minutesLeft(token.expires_at, now) : 0
  const expired = status.data?.status === 'expired' || (!!token && !connected && left <= 0 && new Date(token.expires_at) <= now)
  const publicUrl = session.data?.public_url

  function again() {
    started.current = true
    create.reset()
    create.mutate()
  }

  return (
    <>
        <p>
          A worker is a computer that runs the agents for you. It needs <strong>Linux</strong>, <strong>macOS</strong> or <strong>Windows with WSL2</strong>, <strong>Docker</strong> (on Windows the command installs both), and a network path to this server
          {publicUrl ? (
            <>
              {' '}(<code>{publicUrl}</code>), for example through <strong>Tailscale</strong>
            </>
          ) : (
            <>, for example through <strong>Tailscale</strong></>
          )}
          .
        </p>

 {isLocalAddress(publicUrl) && (
          <Notice tone="warning" title="This server address only works on this computer">
            The command points at <code>{publicUrl}</code>, which other machines cannot reach. To connect another computer, set <code>PUBLIC_URL</code> on the server to an address that computer can open (for example its Tailscale name), restart the server and open this window again.
          </Notice>
        )}

        <div role="tablist" aria-label="Operating system" className="tabs tabs-inline">
          {TABS.map((t) => (
            <button key={t.key} role="tab" type="button" aria-selected={os === t.key} className={`tab${os === t.key ? ' tab-active' : ''}`} onClick={() => setOs(t.key)}>
              {t.label}
            </button>
          ))}
        </div>

        {create.isPending && <Loading label="Creating a one-time command..." />}
        {create.isError && <ErrorState error={create.error} onRetry={again} />}
        {token && !expired && !connected && (
          <>
            <OsSteps os={os} command={token.command} server={publicUrl ?? window.location.origin} token={token.token} />
            <p className="muted">Works once, expires in {left} min. Do not share it: it connects a machine to your farm.</p>
          </>
        )}
        {token && expired && !connected && (
          <Notice tone="warning" title="This command has expired">
            <Button onClick={again}>Get a new command</Button>
          </Notice>
        )}

        {token && !expired && !connected && (
          <div className="waiting" role="status" aria-live="polite">
            <Loader size={16} className="spin" aria-hidden="true" />
            <span>Waiting for the worker...</span>
            <span className="muted">This page updates by itself when the command finishes registering.</span>
          </div>
        )}
        {connected && (
          <div className="connected" role="status" aria-live="polite">
            <Check size={18} aria-hidden="true" />
            <div>
              <p className="state-title">{connected.name} is connected</p>
              <p className="muted">
                The command keeps going on that machine: it checks Docker and signs in your agents. Check the result on the{' '}
                <Link to={`/workers/${connected.id}`} onClick={onClose}>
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

        <LocalModelFold />

        <details className="help">
          <summary>Nothing happens?</summary>
          <ul>
            <li>
              On the worker machine run <code>farm-node doctor</code>. It checks Docker, git, disk and the connection and says how to fix each problem.
            </li>
            <li>
              If it says the server cannot be reached, open <code>{publicUrl ?? 'this server address'}</code> in a browser on that machine.
            </li>
            <li>If the command expired, close this window and open it again for a new one.</li>
          </ul>
        </details>
    </>
  )
}
