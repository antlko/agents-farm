import type { LlmCommandInfo, LlmHostKind, LlmLoaded, LlmNode, Worker } from '../api/types'
import type { Tone } from './status'

/** The context lengths (tokens) the page offers; the server's choice is no number. */
export const CONTEXT_CHOICES = [8192, 16384, 32768, 65536, 131072, 262144] as const

/** "32,768" for the label of a context option. */
export const contextLabel = (n: number): string => n.toLocaleString('en-US')

/** A load that has not ended. */
export const commandActive = (c: LlmCommandInfo | null): boolean => !!c && (c.state === 'pending' || c.state === 'running')

/** The server by its kind, for a sentence: "Strata", "Ollama", else "The model server". */
export function hostName(kind: LlmHostKind): string {
  return kind === 'strata' ? 'Strata' : kind === 'ollama' ? 'Ollama' : 'The model server'
}

export function llmStatus(n: Pick<LlmNode, 'status' | 'host' | 'host_kind'>): { label: string; tone: Tone } {
  if (n.status === 'offline') return { label: 'Offline', tone: 'neutral' }
  const h = hostName(n.host_kind)
  if (n.host === 'not_running') return { label: 'Model server is not running', tone: 'warning' }
  if (n.host === 'unexpected') return { label: `${h} not understood`, tone: 'warning' }
  if (n.host === 'needs_key') return { label: `${h} needs a key`, tone: 'warning' }
  return { label: 'Online', tone: 'success' }
}

/** Used share of a memory, 0 to 100; null when either number is not known. */
export function memPercent(used: number | null, total: number | null): number | null {
  if (used == null || total == null || total <= 0) return null
  return Math.max(0, Math.min(100, Math.round((used / total) * 100)))
}

export function gb(n: number): string {
  return `${n >= 100 ? Math.round(n) : Number(n.toFixed(1))} GB`
}

/**
 * The models that are loaded, in words (label, else id), joined for a sentence. '' when none. A model that is not ready
 * carries the host's status in brackets, so it is not passed off as loaded.
 */
export function loadedName(n: Pick<LlmNode, 'loaded'>): string {
  return loadedGroups(n.loaded)
    .map((g) => (g.label || g.model) + (g.ready ? '' : ` (${g.statuses.join(', ') || 'not ready'})`))
    .join(', ')
}

/**
 * Running steps on workers that have a local model. The farm does not know which model a step uses, so this is the most
 * that a load can interrupt.
 */
export function stepsOnLocalWorkers(workers: Worker[]): number {
  return workers.filter((w) => w.profiles.some((p) => p.local)).reduce((sum, w) => sum + w.running.length, 0)
}

/** The word for a command in the page: what the machine is doing or did. */
export function commandVerb(c: Pick<LlmCommandInfo, 'kind'>): { doing: string; done: string; failed: string } {
  return c.kind === 'unload'
    ? { doing: 'Unloading', done: 'is unloaded', failed: 'Could not unload' }
    : { doing: 'Loading', done: 'is loaded', failed: 'Could not load' }
}

/** The host's word for an instance that can answer. Only such an instance is a loaded model. */
export const isReady = (l: Pick<LlmLoaded, 'status'>): boolean => l.status.toLowerCase() === 'ready'

/** Everything loaded under one model id: Unload acts on the model, so two instances of it are one row. */
export interface LoadedGroup {
  model: string
  label: string
  api_model_id: string
  context: number | null
  /** The distinct statuses the host gave, in order ('' when it gave none). */
  statuses: string[]
  count: number
  ready: boolean
  local_command: string
}

export function loadedGroups(loaded: LlmLoaded[]): LoadedGroup[] {
  const out: LoadedGroup[] = []
  for (const l of loaded) {
    let g = out.find((x) => x.model === l.model)
    if (!g) {
      g = { model: l.model, label: l.label, api_model_id: l.api_model_id, context: l.context, statuses: [], count: 0, ready: false, local_command: '' }
      out.push(g)
    }
    g.count++
    if (l.status && !g.statuses.includes(l.status)) g.statuses.push(l.status)
    if (isReady(l)) {
      g.ready = true
      if (!g.local_command) g.local_command = l.local_command
    }
  }
  return out
}
