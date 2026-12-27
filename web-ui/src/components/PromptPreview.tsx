import { useEffect, useMemo, useRef, useState, type ClipboardEvent } from 'react'
import { Check, Copy } from 'lucide-react'
import { useModels, useProjects, usePromptPreview } from '../api/hooks'
import { EFFORT_LABEL, modelLabel } from '../api/models'
import type { AgentInput, PromptPart, PromptPreview as Prompt, PromptSource, Spec } from '../api/types'
import { copyText } from '../lib/clipboard'
import { useMedia } from '../lib/useMedia'
import { Async, Button, Dialog, HelpTip } from '../ui'

export interface PromptPreviewProps {
  /** null: without a project; the dialog then offers to choose one */
  projectId: number | null
  /** the pipeline as it is in the open editor; its problems do not matter, only the step has to run an agent */
  spec: Spec
  stepId: string
  /** the step's component as it is in an open editor, not saved; null = the saved one */
  draft: AgentInput | null
  /** "Edit" at the step's own instructions: close this and focus their field. null = there is no such field on this page */
  onEditStep: (() => void) | null
  onClose: () => void
}

const SOURCE_LABEL: Record<PromptSource, string> = {
  rules: 'Project rules',
  task: 'Filled by the task',
  memory: 'Project memory',
  skills: 'Skills',
  step: 'This step',
  role: 'Component',
  farm: 'Shared text',
}
/** Where a part comes from, for the margin beside it. */
function sourceOf(p: PromptPart): string {
  if (p.source === 'role' && p.link.startsWith('/projects/')) return "Component, the project's version"
  if (p.source === 'farm' && p.fixed) return 'Added by the farm'
  if (p.source === 'farm' && p.link.startsWith('/projects/')) return "The project's text"
  return SOURCE_LABEL[p.source] ?? p.source
}

export function sizeText(bytes: number): string {
  return bytes < 1024 ? `${bytes} bytes` : `${(bytes / 1024).toFixed(1)} KB`
}

/** The text in pieces: a whole line in round brackets stands for something that only a task has. */
export function placeholders(text: string): { text: string; empty: boolean }[] {
  return text
    .split(/^((?:- )?\([^()\n]*(?:\([^()\n]*\)[^()\n]*)*\))$/m)
    .map((t, i) => ({ text: t, empty: i % 2 === 1 }))
    .filter((t) => t.text !== '')
}

const PROJECT_KEY = 'farm.preview.project'
function remembered(): number | null {
  try {
    return Number(localStorage.getItem(PROJECT_KEY)) || null
  } catch {
    return null
  }
}
function remember(id: number | null) {
  try {
    if (id === null) localStorage.removeItem(PROJECT_KEY)
    else localStorage.setItem(PROJECT_KEY, String(id))
  } catch {
    /* private mode: it is asked again next time */
  }
}

/** The whole prompt of a step as one text, in a dialog over the editor, so unsaved work stays (spec 8.6). */
export function PromptPreview({ projectId, spec, stepId, draft, onEditStep, onClose }: PromptPreviewProps) {
  const projects = useProjects()
  const models = useModels().data ?? []
  const [chosen, setChosen] = useState(remembered)
  const mayChoose = projectId === null && (projects.data?.length ?? 0) > 0
  // a remembered project may be archived by now
  const pid = projectId ?? (projects.data?.some((p) => p.id === chosen) ? chosen : null)
  const wait = projectId === null && chosen !== null && projects.isPending
  const q = usePromptPreview(wait ? null : { project_id: pid ?? 0, pipeline: spec, step_id: stepId, draft })
  const name = spec.steps.find((s) => s.id === stepId)?.name || stepId
  const p = q.isError ? undefined : q.data
  const runsOn = p?.model ? [modelLabel(models, p.model), p.effort && EFFORT_LABEL[p.effort]].filter(Boolean).join(', ') : ''
  return (
    <Dialog
      title={`Prompt of ${name}`}
      onClose={onClose}
      full
      extra={
        <>
          <HelpTip id="prompt.preview" />
          {p && <span className="muted prompt-facts">{[runsOn, sizeText(p.bytes)].filter(Boolean).join(' · ')}</span>}
          <CopyPrompt prompt={p ?? null} />
        </>
      }
    >
      <div className="prompt-view">
        {(mayChoose || draft) && (
          <div className="prompt-top">
            {mayChoose && (
              <label className="prompt-project">
                <span className="field-label">Project</span>
                <select
                  value={pid ?? ''}
                  onChange={(e) => {
                    const id = Number(e.target.value) || null
                    setChosen(id)
                    remember(id)
                  }}
                >
                  <option value="">Without a project</option>
                  {projects.data!.map((x) => (
                    <option key={x.id} value={x.id}>
                      {x.name}
                    </option>
                  ))}
                </select>
              </label>
            )}
            {draft && <span className="muted">Shows your unsaved changes.</span>}
          </div>
        )}
        <Async query={q} loading="Loading the prompt...">
          {(prompt) => <PromptText prompt={prompt} onEditStep={onEditStep} />}
        </Async>
      </div>
    </Dialog>
  )
}

function CopyPrompt({ prompt }: { prompt: Prompt | null }) {
  const [state, setState] = useState<'idle' | 'copied' | 'failed'>('idle')
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  useEffect(() => () => clearTimeout(timer.current), [])
  return (
    <Button
      small
      disabled={!prompt}
      onClick={(e) => {
        const button = e.currentTarget
        void copyText(prompt!.parts.map((x) => x.text).join('')).then((ok) => {
          button.focus() // the fallback without https moves the focus
          setState(ok ? 'copied' : 'failed')
          clearTimeout(timer.current)
          timer.current = setTimeout(() => setState('idle'), 2000)
        })
      }}
    >
      {state === 'copied' ? <Check size={14} aria-hidden="true" /> : <Copy size={14} aria-hidden="true" />}
      <span role="status">{state === 'copied' ? 'Copied' : state === 'failed' ? 'Select and copy' : 'Copy'}</span>
    </Button>
  )
}

/** The selected text of the prompt alone: browsers add line breaks between the parts, which are not in it. */
function selectedText(root: HTMLElement): string | null {
  const sel = window.getSelection()
  if (!sel || sel.isCollapsed || sel.rangeCount === 0) return null
  const range = sel.getRangeAt(0)
  let out = ''
  const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
  for (let n = walk.nextNode(); n; n = walk.nextNode()) {
    if (!n.parentElement?.closest('.prompt-part-text') || !range.intersectsNode(n)) continue
    const from = n === range.startContainer ? range.startOffset : 0
    const to = n === range.endContainer ? range.endOffset : undefined
    out += (n.nodeValue ?? '').slice(from, to)
  }
  return out
}

function PromptText({ prompt, onEditStep }: { prompt: Prompt; onEditStep: (() => void) | null }) {
  const wide = useMedia('(min-width: 760px)')
  const pane = useRef<HTMLDivElement>(null)
  const parts = useRef<(HTMLElement | null)[]>([])
  const [at, setAt] = useState(0)
  /** a jump scrolls by itself: that scrolling does not choose another part */
  const jumped = useRef(false)
  const pieces = useMemo(() => prompt.parts.map((p) => placeholders(p.text)), [prompt])
  const current = Math.min(at, prompt.parts.length - 1)

  function jump(i: number) {
    const el = parts.current[i]
    const box = pane.current
    if (!el || !box) return
    const to = Math.max(0, Math.min(el.offsetTop - box.offsetTop, box.scrollHeight - box.clientHeight))
    jumped.current = Math.abs(to - box.scrollTop) >= 1
    box.scrollTop = to
    setAt(i)
  }
  function onScroll() {
    if (jumped.current) {
      jumped.current = false
      return
    }
    const box = pane.current
    if (!box) return
    const top = box.scrollTop + 24
    const end = box.scrollTop + box.clientHeight >= box.scrollHeight - 1
    let i = 0
    parts.current.forEach((el, k) => {
      if (el && k < prompt.parts.length && (end || el.offsetTop - box.offsetTop <= top)) i = k
    })
    setAt(i)
  }
  function onCopy(e: ClipboardEvent) {
    const text = pane.current && selectedText(pane.current)
    if (!text) return
    e.preventDefault()
    e.clipboardData.setData('text/plain', text)
  }

  return (
    <div className="prompt-body">
      {wide ? (
        <nav className="prompt-outline" aria-label="Parts of the prompt">
          <ol>
            {prompt.parts.map((p, i) => (
              <li key={i}>
                <button type="button" aria-current={i === current ? 'true' : undefined} onClick={() => jump(i)}>
                  {p.title}
                </button>
              </li>
            ))}
          </ol>
        </nav>
      ) : (
        <select className="prompt-jump" aria-label="Go to a part" value={current} onChange={(e) => jump(Number(e.target.value))}>
          {prompt.parts.map((p, i) => (
            <option key={i} value={i}>
              {p.title}
            </option>
          ))}
        </select>
      )}
      <div className="prompt-pane" ref={pane} onScroll={onScroll} onCopy={onCopy} role="region" aria-label="The prompt" tabIndex={0}>
        {prompt.parts.map((p, i) => (
          <section
            key={i}
            className="prompt-part"
            aria-label={p.title}
            ref={(el) => {
              parts.current[i] = el
            }}
          >
            <pre className="prompt-part-text">
              {pieces[i]!.map((t, k) =>
                t.empty ? (
                  <span key={k} className="prompt-empty">
                    {t.text}
                  </span>
                ) : (
                  t.text
                ),
              )}
            </pre>
            <p className="prompt-margin">
              <span className="sub">{sourceOf(p)}</span>
              {p.source === 'step'
                ? onEditStep && (
                    <button type="button" className="btn btn-secondary btn-small" aria-label={`Edit ${p.title}`} onClick={onEditStep}>
                      Edit
                    </button>
                  )
                : p.link && (
                    <a className="btn btn-secondary btn-small" href={p.link} target="_blank" rel="noreferrer" aria-label={`Edit ${p.title} (opens in a new tab)`}>
                      Edit
                    </a>
                  )}
            </p>
          </section>
        ))}
      </div>
    </div>
  )
}
