// The form of an agent and its file (MD) side by side. Both can be edited and follow each other through
// POST /api/agents/convert. What a person typed is never replaced by an answer to an older question: every change starts
// a new round and answers of earlier rounds are dropped.
import { useCallback, useEffect, useRef, useState } from 'react'
import { ApiError, errorText } from '../api/client'
import { convertAgent } from '../api/hooks'
import type { Agent, AgentAsks, AgentFile, AgentFiles, AgentInput, AgentKind, ComponentType, FileError, ReceiveKey } from '../api/types'
import { RESERVED_AGENT_NAMES } from '../api/types'

export const FORM_AFTER_MS = 250
export const FILE_AFTER_MS = 400

/** The form: an AgentInput with the name and with a list for `receives`. */
export interface AgentValues extends Omit<AgentInput, 'receives'> {
  name: string
  receives: ReceiveKey[]
}
export type ValueKey = keyof AgentValues
const KEYS: ValueKey[] = ['name', 'title', 'kind', 'step_type', 'description', 'model', 'effort', 'codex_model', 'codex_effort', 'tools', 'files', 'receives', 'asks', 'instructions']

/** The usual settings of a step type (the server's agents.UsualFiles, UsualReceives and UsualAsks). */
export const USUAL: Record<ComponentType, { files: AgentFiles; receives: ReceiveKey[]; asks: AgentAsks }> = {
  plan: { files: 'read', receives: ['rules', 'memory', 'reports'], asks: 'never' },
  agent: { files: 'keep', receives: ['rules', 'memory', 'plan', 'reports'], asks: 'never' },
  reviewer: { files: 'read', receives: ['rules', 'reports', 'diff', 'checks'], asks: 'never' },
  check: { files: 'scratch', receives: ['rules', 'memory', 'diff'], asks: 'never' },
}

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)

export function valuesOf(a: AgentInput, name: string): AgentValues {
  return {
    name, title: a.title, kind: a.kind, step_type: a.step_type, description: a.description, model: a.model, effort: a.effort, codex_model: a.codex_model, codex_effort: a.codex_effort,
    tools: a.tools, files: a.files, receives: a.receives ?? [], asks: a.asks, instructions: a.instructions,
  }
}
export function inputOf({ name: _name, ...rest }: AgentValues): AgentInput {
  return rest
}

/** There is a version under this one: the built-in one, or in a project the farm's. An empty value means "as that one". */
export const hasBelow = (a: Pick<Agent, 'source' | 'replaces'>, projectId: number | null): boolean =>
  a.replaces !== '' || (projectId === null ? a.source === 'builtin' : a.source !== 'project')

/** What an empty form starts with. */
export function emptyAgent(kind: AgentKind): AgentValues {
  const usual = kind === 'component' ? USUAL.agent : { files: '' as const, receives: [], asks: '' as const }
  return {
    name: '', title: '', kind, step_type: kind === 'component' ? 'agent' : '', description: '', model: 'claude-sonnet-5-6', effort: 'medium', codex_model: 'gpt-6.2-sol', codex_effort: 'medium', tools: [], ...usual, instructions: '',
  }
}

/** A name for a title: "Coder 2.0" gives coder-2-0; '' when nothing of it can be used. */
export const nameFor = (title: string): string =>
  title.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^[^a-z]+|-+$/g, '').slice(0, 64).replace(/-+$/, '')

/** The first free name after `name`: coder, coder-2, coder-3 ... */
export function freeName(name: string, taken: string[]): { name: string; n: number } {
  for (let n = 2; ; n++) if (!taken.includes(`${name}-${n}`)) return { name: `${name}-${n}`, n }
}

// A new agent has no name, description or text at first. The server writes no file without them, so it gets a stand-in,
// which is taken out of its answer again: the file then shows the key with nothing after it.
const STAND_IN = 'not-written-yet'
const BLANKS = ['name', 'description', 'instructions'] as const
function withoutStandIns(md: string, v: AgentValues): string {
  let out = md
  if (!v.name.trim()) {
    out = out.replace(`\nname: ${STAND_IN}\n`, '\nname:\n')
    if (!v.title.trim()) out = out.replace(`\n  title: ${STAND_IN}\n`, '\n  title:\n')
  }
  if (!v.description.trim()) out = out.replace(`\ndescription: ${STAND_IN}\n`, '\ndescription:\n')
  if (!v.instructions.trim()) out = out.replace(/not-written-yet\n$/, '')
  return out
}

/** Problems a person sees only after touching the field or pressing Save. */
export function missingValues(v: AgentValues): Record<string, string> {
  const out: Record<string, string> = {}
  if (!v.name.trim()) out.name = 'Give it a name, for example db-expert.'
  if (!v.description.trim()) out.description = v.kind === 'helper' ? 'Say in one sentence when to call this helper.' : 'Say in one sentence what this component does.'
  if (!v.instructions.trim()) out.instructions = 'Write the instructions.'
  return out
}

interface State {
  form: AgentValues
  file: string
  /** the values form and file agreed on last */
  agreed: AgentValues
  /** fields changed in the form that the file does not show yet */
  ahead: ValueKey[]
  /** the text of the file was changed and is not in the form yet */
  fileAhead: boolean
  fileErrors: FileError[]
  /** by field, of the form's values */
  formErrors: Record<string, string>
  notes: string[]
  claude: AgentFile | null
  codex: AgentFile | null
  /** the call itself failed */
  failed: string
  busy: boolean
}

export interface AgentSyncOptions {
  /** the agent of the page; null = a new one */
  agent: Agent | null
  projectId: number | null
  /** what a new agent starts with */
  start: AgentValues
  /** names in use: a new agent cannot have one of them */
  taken: string[]
}

/** done: form and file say the same. bad: there is something to fix. late: something changed meanwhile, another round follows. */
type Outcome = 'done' | 'bad' | 'late'

export function useAgentSync({ agent, projectId, start, taken }: AgentSyncOptions) {
  const fresh = (a: Agent | null): State => {
    const form = a ? valuesOf(a, a.name) : start
    return { form, file: a?.md ?? '', agreed: form, ahead: [], fileAhead: false, fileErrors: [], formErrors: {}, notes: [], claude: null, codex: null, failed: '', busy: false }
  }
  const [state, setState] = useState<State>(() => fresh(agent))
  const now = useRef(state)
  const round = useRef(0)
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const options = useRef({ agent, projectId, taken })
  options.current = { agent, projectId, taken }
  /** the file as it is saved ('' until a new agent has its first one) */
  const [saved, setSaved] = useState(agent?.md ?? '')

  const update = useCallback((patch: Partial<State>) => {
    now.current = { ...now.current, ...patch }
    setState(now.current)
  }, [])

  /** Brings form and file together now. */
  const settle = useCallback(async (): Promise<Outcome> => {
    clearTimeout(timer.current)
    const mine = ++round.current
    const late = () => mine !== round.current
    const { agent: have, projectId: pid, taken: names } = options.current
    const project_id = pid ?? 0
    update({ busy: true, failed: '' })
    try {
      if (now.current.fileAhead) {
        const r = await convertAgent({ name: have?.name ?? '', project_id, md: now.current.file })
        if (late()) return 'late'
        const errors = [...r.errors]
        const name = have?.name ?? /^name: *(\S+)/m.exec(r.md)?.[1] ?? ''
        if (r.ok && !have && names.includes(name)) errors.push({ file: '', line: lineOfName(now.current.file), field: 'name', message: takenMessage(name) })
        if (!r.ok || !r.input || errors.length > 0) {
          update({ fileErrors: errors, notes: r.notes, busy: false })
          return 'bad'
        }
        const next = valuesOf(r.input, name)
        const { agreed, form, ahead } = now.current
        // a value the form is ahead with stays, unless the file was given another one after it
        const keep = ahead.filter((k) => same(next[k], agreed[k]))
        const merged = { ...next }
        for (const k of keep) Object.assign(merged, { [k]: form[k] })
        update({ form: merged, agreed: next, ahead: keep, fileAhead: false, fileErrors: [], formErrors: {}, notes: r.notes, claude: r.claude, codex: r.codex })
        if (keep.length === 0) {
          update({ busy: false })
          return 'done'
        }
      }
      const { form } = now.current
      const own: Record<string, string> = {}
      const name = form.name.trim()
      if (!have && names.includes(name)) own.name = takenMessage(name)
      if (!have && (RESERVED_AGENT_NAMES as readonly string[]).includes(name)) own.name = `The name '${name}' is reserved. Choose another one.`
      // an emptied field of an agent that has a version below means "as that version"
      const blank = have && hasBelow(have, pid) ? [] : BLANKS.filter((k) => !form[k].trim())
      const sent = { ...form, name }
      if (own.name) sent.name = STAND_IN
      for (const k of blank) sent[k] = STAND_IN
      const r = await convertAgent({ name: sent.name, project_id, input: inputOf(sent) })
      if (late()) return 'late'
      const errors: Record<string, string> = {}
      for (const e of r.errors) errors[e.field] ??= e.message
      Object.assign(errors, own)
      if (!r.ok || own.name) {
        update({ formErrors: errors, busy: false })
        return 'bad'
      }
      const file = withoutStandIns(r.md, form)
      const agreed = r.input ? valuesOf(r.input, name) : { ...form, name }
      for (const k of blank) agreed[k] = ''
      update({ file, agreed, ahead: [], fileErrors: [], formErrors: {}, notes: [], claude: blank.length ? null : r.claude, codex: blank.length ? null : r.codex, busy: false })
      return blank.length ? 'bad' : 'done'
    } catch (e) {
      if (late()) return 'late'
      update({ failed: errorText(e), busy: false })
      return 'bad'
    }
  }, [update])

  const later = useCallback(
    (ms: number) => {
      round.current++ // whatever is on its way answers an older question
      clearTimeout(timer.current)
      timer.current = setTimeout(() => void settle(), ms)
    },
    [settle],
  )

  const setForm = useCallback(
    (patch: Partial<AgentValues>) => {
      const form = { ...now.current.form, ...patch }
      const ahead = KEYS.filter((k) => now.current.ahead.includes(k) || k in patch)
      const formErrors = { ...now.current.formErrors }
      for (const k of Object.keys(patch)) delete formErrors[k]
      update({ form, ahead, formErrors })
      later(FORM_AFTER_MS)
    },
    [update, later],
  )
  const setFile = useCallback(
    (file: string) => {
      update({ file, fileAhead: true })
      later(FILE_AFTER_MS)
    },
    [update, later],
  )

  /** Shows a stored version and forgets what was typed. */
  const load = useCallback(
    (a: Agent) => {
      round.current++
      clearTimeout(timer.current)
      const next = fresh(a)
      update(next)
      setSaved(a.md)
      if (a.kind === 'helper') later(0)
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [update, later],
  )
  /** `a` was stored from what the form held in round `from`. Anything typed since then stays. */
  const stored = useCallback(
    (a: Agent, from: number) => {
      if (round.current === from) load(a)
      else setSaved(a.md)
    },
    [load],
  )

  // a new agent gets its first file, a helper what the programs receive
  useEffect(() => {
    if (!options.current.agent || options.current.agent.kind === 'helper') void settle()
    return () => {
      round.current++
      clearTimeout(timer.current)
    }
  }, [settle])
  const first = useRef(agent === null)
  useEffect(() => {
    if (first.current && state.file && !state.busy) {
      first.current = false
      setSaved(state.file)
    }
  }, [state.file, state.busy])

  return {
    ...state,
    /** there is something that is not saved */
    dirty:
      state.fileAhead || state.ahead.some((k) => !same(state.form[k], state.agreed[k])) || (saved !== '' && state.file !== saved) || (agent === null && KEYS.some((k) => !same(state.form[k], start[k]))),
    setForm,
    setFile,
    load,
    stored,
    /** Waits for form and file to agree; then their values, or null when something has to be fixed first. */
    ready: useCallback(async (): Promise<{ values: AgentValues; round: number } | null> => {
      let r: Outcome
      do r = await settle()
      while (r === 'late')
      return r === 'done' ? { values: now.current.form, round: round.current } : null
    }, [settle]),
    setFormErrors: useCallback((formErrors: Record<string, string>) => update({ formErrors }), [update]),
    /** the current state, for a handler that waited */
    current: useCallback(() => now.current, []),
  }
}

/** The answer of a refused save, by field; null when it names none. */
export const fieldsOf = (e: unknown): Record<string, string> | null => (e instanceof ApiError && Object.keys(e.fields).length > 0 ? e.fields : null)

const takenMessage = (name: string) => `There is already an agent named ${name}. Choose another name.`
const lineOfName = (file: string) => Math.max(0, file.split('\n').findIndex((l) => /^name\s*:/.test(l)) + 1)
