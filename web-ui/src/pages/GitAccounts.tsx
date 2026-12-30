import { useState } from 'react'
import { ApiError, errorText } from '../api/client'
import { useCreateGitAccount, useGitAccountMutations, useGitAccounts } from '../api/hooks'
import type { GitAccount, GitProvider } from '../api/types'
import { Async, Button, Card, CardHeader, ConfirmDialog, Empty, Field, HelpTip, Notice } from '../ui'
import { ago } from '../lib/format'
import { TOKEN_HELP_URL } from '../lib/projectForm'

const PROVIDER_LABEL: Record<GitProvider, string> = { github: 'GitHub', gitlab: 'GitLab' }

/** Names the permissions the token needs; shown wherever a token is asked for. */
function TokenHelp({ provider }: { provider: GitProvider }) {
  return provider === 'github' ? (
    <>
      <a href={TOKEN_HELP_URL} target="_blank" rel="noreferrer">Fine-grained token</a> with <strong>Contents</strong> and <strong>Pull requests</strong> set to read and write, or a{' '}
      <a href="https://github.com/settings/tokens/new" target="_blank" rel="noreferrer">classic token</a> with the <code>repo</code> scope. If tasks may change files in <code>.github/workflows</code>, add <strong>Workflows</strong> (classic: <code>workflow</code>).
    </>
  ) : (
    <>
      Personal access token with the <code>api</code> scope (in GitLab: your avatar, Preferences, Access tokens).
    </>
  )
}

function ConnectForm({ first, onDone }: { first: boolean; onDone?: () => void }) {
  const create = useCreateGitAccount()
  const [provider, setProvider] = useState<GitProvider>('github')
  const [name, setName] = useState('')
  const [baseUrl, setBaseUrl] = useState('https://gitlab.com')
  const [token, setToken] = useState('')
  const err = create.error instanceof ApiError ? create.error : null
  const ready = name.trim() !== '' && token.trim() !== '' && (provider === 'github' || baseUrl.trim() !== '')
  return (
    <Card>
      <CardHeader title={first ? 'Connect GitHub or GitLab' : 'Connect another account'} />
      <form
        className="card-body stack"
        onSubmit={(e) => {
          e.preventDefault()
          if (!ready) return
          create.mutate(
            { provider, base_url: provider === 'github' ? 'https://github.com' : baseUrl.trim().replace(/\/+$/, ''), name: name.trim(), token: token.trim() },
            {
              onSuccess: () => {
                setName('')
                setToken('')
                onDone?.()
              },
            },
          )
        }}
      >
        <fieldset className="field">
          <legend className="field-label">Provider</legend>
          <div className="row-gap" role="radiogroup" aria-label="Provider">
            {(['github', 'gitlab'] as GitProvider[]).map((p) => (
              <label key={p} className="radio-row">
                <input type="radio" name="provider" checked={provider === p} onChange={() => setProvider(p)} />
                <span className="strong">{PROVIDER_LABEL[p]}</span>
              </label>
            ))}
          </div>
        </fieldset>
        <Field label="Name" htmlFor="ga-name" help="connections.name" error={err?.fields.name}>
          <input id="ga-name" placeholder={`acme-${provider}`} value={name} onChange={(e) => setName(e.target.value)} maxLength={60} />
        </Field>
        {provider === 'gitlab' && (
          <Field label="GitLab address" htmlFor="ga-url" help="connections.address" error={err?.fields.base_url}>
            <input id="ga-url" className="mono" value={baseUrl} onChange={(e) => setBaseUrl(e.target.value)} />
          </Field>
        )}
        <Field label="Access token" htmlFor="ga-token" help="connections.token" hint={<TokenHelp provider={provider} />} error={err?.fields.token}>
          <input id="ga-token" type="password" autoComplete="off" value={token} onChange={(e) => setToken(e.target.value)} />
        </Field>
        {create.isError && <Notice tone="error" role="alert">{errorText(create.error)}</Notice>}
        <div className="row-end">
          <Button variant="primary" type="submit" busy={create.isPending} disabled={!ready}>
            Check and connect
          </Button>
        </div>
      </form>
    </Card>
  )
}

function AccountRow({ account, now }: { account: GitAccount; now: Date }) {
  const m = useGitAccountMutations(account.id)
  const [mode, setMode] = useState<'rename' | 'token' | null>(null)
  const [name, setName] = useState(account.name)
  const [token, setToken] = useState('')
  const [confirm, setConfirm] = useState(false)
  const err = m.patch.error instanceof ApiError ? m.patch.error : null
  return (
    <li className="repo-item">
      <div className="repo-item-head">
        <div>
          <span className="strong">{account.name}</span>
          <span className="sub">
            {PROVIDER_LABEL[account.provider]}, {account.username}, <span className="mono">{account.base_url}</span>
          </span>
          <span className="sub">
            {account.repositories === 0 ? 'No project uses it yet.' : `Used by ${account.repositories} ${account.repositories === 1 ? 'repository' : 'repositories'}.`}{' '}
            {account.checked_at ? `Token checked ${ago(account.checked_at, now)}.` : 'Token not checked yet.'}
          </span>
        </div>
        <span className="row-gap">
          <Button small onClick={() => { setMode(mode === 'rename' ? null : 'rename'); setName(account.name) }} aria-expanded={mode === 'rename'} aria-label={`Rename ${account.name}`}>Rename</Button>
          <Button small onClick={() => { setMode(mode === 'token' ? null : 'token'); setToken('') }} aria-expanded={mode === 'token'} aria-label={`Replace token of ${account.name}`}>Replace token</Button>
          <Button small variant="danger-text" onClick={() => setConfirm(true)} aria-label={`Remove ${account.name}`}>Remove</Button>
        </span>
      </div>
      {account.check_error && (
        <Notice tone="error" title="The token does not work">
          {account.check_error} Use Replace token to give the farm a new one.
        </Notice>
      )}
      {mode === 'rename' && (
        <form
          className="secret-row"
          onSubmit={(e) => {
            e.preventDefault()
            if (name.trim()) m.patch.mutate({ name: name.trim() }, { onSuccess: () => setMode(null) })
          }}
        >
          <input aria-label={`New name for ${account.name}`} value={name} onChange={(e) => setName(e.target.value)} maxLength={60} />
          <Button variant="primary" type="submit" busy={m.patch.isPending} disabled={!name.trim() || name.trim() === account.name}>Save name</Button>
        </form>
      )}
      {mode === 'token' && (
        <form
          className="stack"
          onSubmit={(e) => {
            e.preventDefault()
            if (token.trim()) m.patch.mutate({ token: token.trim() }, { onSuccess: () => setMode(null) })
          }}
        >
          <Field label="New access token" htmlFor={`ga-new-token-${account.id}`} help="connections.token" hint={<TokenHelp provider={account.provider} />} error={err?.fields.token}>
            <input id={`ga-new-token-${account.id}`} type="password" autoComplete="off" value={token} onChange={(e) => setToken(e.target.value)} />
          </Field>
          <div className="row-end">
            <Button variant="primary" type="submit" busy={m.patch.isPending} disabled={!token.trim()}>Check and replace</Button>
          </div>
        </form>
      )}
      {m.patch.isError && <Notice tone="error" role="alert">{errorText(m.patch.error)}</Notice>}
      {confirm && (
        <ConfirmDialog
          title={`Remove ${account.name}?`}
          body="The saved token is deleted from the farm. Projects that use this account must be unlinked first. Nothing changes in your git provider."
          confirmLabel="Remove account"
          busy={m.remove.isPending}
          error={m.remove.error}
          onClose={() => setConfirm(false)}
          onConfirm={() => m.remove.mutate(undefined, { onSuccess: () => setConfirm(false) })}
        />
      )}
    </li>
  )
}

/** The first section of the Connections page (spec 8.1): the git accounts. Its title and the page's belong to Connections. */
export function GitAccountsSection() {
  const q = useGitAccounts()
  const [adding, setAdding] = useState(false)
  const now = new Date()
  return (
    <section className="page-section" aria-labelledby="git-accounts-title">
      <div className="section-head">
        <div className="title-row">
          <h2 id="git-accounts-title">Git accounts</h2>
          <HelpTip id="connections.accounts" />
        </div>
        {q.data && q.data.length > 0 && !adding && (
          <Button variant="primary" onClick={() => setAdding(true)}>
            Connect account
          </Button>
        )}
      </div>
      <Async query={q}>
        {(list) => (
          <div className="stack-cards">
            {list.length === 0 ? (
              <>
                <Card>
                  <Empty title="No git account is connected">
                    With an account the farm lists your repositories, so a project needs no typed address, and one token serves all of them.
                  </Empty>
                </Card>
                <ConnectForm first />
              </>
            ) : (
              <>
                <Card>
                  <CardHeader title="Connected accounts" />
                  <div className="card-body">
                    <ul className="repo-list">
                      {list.map((a) => (
                        <AccountRow key={a.id} account={a} now={now} />
                      ))}
                    </ul>
                  </div>
                </Card>
                {adding && <ConnectForm first={false} onDone={() => setAdding(false)} />}
              </>
            )}
          </div>
        )}
      </Async>
    </section>
  )
}
