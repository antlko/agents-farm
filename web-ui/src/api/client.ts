// Same-origin JSON client. Cookie auth, relative URLs, errors in the server's {error,message,fields} shape.
import type { ErrorBody, LogTimes } from './types'

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly fields: Record<string, string>
  constructor(status: number, body: Partial<ErrorBody>) {
    super(body.message || 'Something went wrong. Try again.')
    this.status = status
    this.code = body.error ?? 'error'
    this.fields = body.fields ?? {}
  }
}

type Listener = () => void
const unauthorizedListeners = new Set<Listener>()
/** Called when any call returns 401, so the shell can go back to the login screen. */
export function onUnauthorized(fn: Listener): () => void {
  unauthorizedListeners.add(fn)
  return () => unauthorizedListeners.delete(fn)
}

async function toError(res: Response): Promise<ApiError> {
  let body: Partial<ErrorBody> = {}
  try {
    body = (await res.json()) as Partial<ErrorBody>
  } catch {
    body = { error: 'http_' + res.status, message: `The server answered ${res.status} ${res.statusText}. Try again.` }
  }
  return new ApiError(res.status, body)
}

async function doFetch(path: string, init: RequestInit): Promise<Response> {
  let res: Response
  try {
    res = await fetch(path, { credentials: 'same-origin', ...init })
  } catch {
    throw new ApiError(0, {
      error: 'network',
      message: 'Cannot reach the server. Check that it is running and your network is up, then reload.',
    })
  }
  if (res.status === 401) unauthorizedListeners.forEach((f) => f())
  return res
}

export async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  let payload: string | undefined
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json'
    payload = JSON.stringify(body)
  }
  const res = await doFetch(path, { method, headers, body: payload })
  if (!res.ok) throw await toError(res)
  if (res.status === 204) return undefined as T
  const text = await res.text()
  return (text ? JSON.parse(text) : undefined) as T
}

/** GET that also returns the response headers (for example X-Farm-Truncated). */
export async function getWithHeaders<T>(path: string): Promise<{ body: T; headers: Headers }> {
  const res = await doFetch(path, { method: 'GET', headers: { Accept: 'application/json' } })
  if (!res.ok) throw await toError(res)
  const text = await res.text()
  return { body: (text ? JSON.parse(text) : undefined) as T, headers: res.headers }
}

/** POST a file as it is (not JSON); the answer is JSON. */
export async function upload<T>(path: string, file: Blob, contentType: string): Promise<T> {
  const res = await doFetch(path, { method: 'POST', headers: { Accept: 'application/json', 'Content-Type': contentType }, body: file })
  if (!res.ok) throw await toError(res)
  return (await res.json()) as T
}

/**
 * GET a file and hand it to the browser as a download, under the name the server gives it. Not a plain link, so an
 * error (signed out, nothing to download) can be shown on the page.
 */
export async function download(path: string, fallbackName: string): Promise<string> {
  const res = await doFetch(path, { method: 'GET' })
  if (!res.ok) throw await toError(res)
  const name = /filename="([^"/\\]+)"/.exec(res.headers.get('Content-Disposition') ?? '')?.[1] ?? fallbackName
  const url = URL.createObjectURL(await res.blob())
  const a = document.createElement('a')
  a.href = url
  a.download = name
  document.body.append(a)
  a.click()
  a.remove()
  // the browser has taken the data by the next turn; older ones need a moment
  setTimeout(() => URL.revokeObjectURL(url), 10_000)
  return name
}

/**
 * A problem of one step for the step editor: `step` is the step's id ('' = the whole pipeline) and `field` the YAML key
 * ('' = the step as a whole).
 */
export interface StepIssue {
  step: string
  field: string
  message: string
}
/**
 * The problems of a pipeline sent as JSON (new task, its preview): a 400 names every field as `steps.<id>.<field>`, and
 * `pipeline` holds the first message, which counts by itself only when it is about the whole pipeline.
 */
export function stepIssues(e: unknown): StepIssue[] {
  if (!(e instanceof ApiError) || e.status !== 400) return []
  const out: StepIssue[] = []
  for (const [key, message] of Object.entries(e.fields)) {
    const m = /^steps\.([^.]+)(?:\.([a-z_]+))?$/.exec(key)
    if (m) out.push({ step: m[1]!, field: m[2] ?? '', message })
  }
  const first = e.fields.pipeline
  if (first && !out.some((i) => i.message === first)) out.unshift({ step: '', field: '', message: first })
  return out
}

export const api = {
  get: <T>(path: string) => request<T>('GET', path),
  post: <T>(path: string, body?: unknown) => request<T>('POST', path, body ?? {}),
  put: <T>(path: string, body?: unknown) => request<T>('PUT', path, body ?? {}),
  patch: <T>(path: string, body?: unknown) => request<T>('PATCH', path, body ?? {}),
  del: <T = void>(path: string) => request<T>('DELETE', path),
}

export interface LogChunk {
  /** bytes of the body actually received: the next offset is `offset + received` */
  received: number
  bytes: Uint8Array
  /** total log size in bytes (X-Log-Size), which can be far more than one reply carries */
  size: number
  complete: boolean
}

/** Fetch the log from `offset`. The server returns text/plain with X-Log-Size and X-Log-Complete. */
export async function fetchLog(taskId: number, stepId: number, attempt: number, offset: number): Promise<LogChunk> {
  const res = await doFetch(`/api/tasks/${taskId}/steps/${stepId}/log?attempt=${attempt}&offset=${offset}`, {
    headers: { Accept: 'text/plain' },
  })
  if (!res.ok) throw await toError(res)
  const bytes = new Uint8Array(await res.arrayBuffer())
  const size = Number(res.headers.get('X-Log-Size'))
  return {
    bytes,
    received: bytes.length,
    size: Number.isFinite(size) && res.headers.get('X-Log-Size') !== null ? size : offset + bytes.length,
    complete: res.headers.get('X-Log-Complete') === 'true',
  }
}

/**
 * When the bytes of a log were written: pairs [byte offset, unix seconds]. The first pair is the last one at or before
 * `offset`, then all after it. [] for a log without times.
 */
export async function fetchLogTimes(taskId: number, stepId: number, attempt: number, offset: number): Promise<[number, number][]> {
  const res = await doFetch(`/api/tasks/${taskId}/steps/${stepId}/log-times?attempt=${attempt}&offset=${offset}`, { headers: { Accept: 'application/json' } })
  if (!res.ok) throw await toError(res)
  const body = (await res.json()) as Partial<LogTimes>
  return Array.isArray(body.times) ? body.times : []
}

export function errorText(e: unknown): string {
  if (e instanceof ApiError) return e.message
  if (e instanceof Error) return e.message
  return 'Something went wrong. Try again.'
}
