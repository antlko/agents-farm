// LLM nodes of the mock API: a machine that only serves a local model. MockServer owns one instance (`server.llm`).
import type { Effort, LlmCommandInfo, LlmLoaded, LlmModelEntry, LlmModelState, LlmNode, LlmTokenCreated } from '../api/types'
import type { MockResponse, MockServer } from './server'

const err = (status: number, error: string, message: string, fields?: Record<string, string>): MockResponse => ({ status, body: { error, message, ...(fields ? { fields } : {}) } })

const MODEL_NAME = /^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,127}$/

const localCommand = (apiModelId: string, url = 'http://192.168.1.40:8792'): string =>
  `farm-node setup --local-url ${url} --local-harness opencode --local-model ${apiModelId} --local-name local-${apiModelId.replace(/[^a-z0-9]+/g, '-').slice(0, 26)}`

/** The levels a mock machine reports for a model: Strata three for every model, Ollama only for a model that names levels (gpt-oss), a plain server none. */
export function effortsOf(n: Pick<LlmNode, 'host_kind'>, model: string): Effort[] {
  if (n.host_kind === 'strata') return ['low', 'medium', 'high']
  if (n.host_kind === 'ollama' && model.startsWith('gpt-oss')) return ['low', 'medium', 'high']
  return []
}

/** A node as a test or the demo wants it; anything not named is a healthy machine with a model loaded. */
export function llmNode(id: number, name: string, over: Partial<LlmNode> = {}): LlmNode {
  return {
    id, name, status: 'online', status_text: 'Online', last_seen_at: new Date().toISOString(), os: 'windows', arch: 'amd64', version: '0.1.0',
    host: 'ok', host_kind: 'strata', can: { installed: true, load: true, unload: true, memory: true, context: true }, vram_used_gb: 9.4, vram_total_gb: 12, ram_used_gb: 18.2, ram_total_gb: 32,
    loaded: [{ model: 'qwen3-coder-30b', api_model_id: 'qwen3-coder-30b-a3b', label: 'Qwen3 Coder 30B', status: 'ready', context: 32768, local_command: localCommand('qwen3-coder-30b-a3b') }],
    installed: [
      { model: 'qwen3-coder-30b', name: 'Qwen3 Coder 30B', ready: true, disk_gb: 17.6 },
      { model: 'gpt-oss-20b', name: 'GPT-OSS 20B', ready: true, disk_gb: 12.1 },
      { model: 'llama-3.3-70b', name: 'Llama 3.3 70B', ready: false, disk_gb: null },
    ],
    share: { url: 'http://192.168.1.40:8792', state: 'on' },
    local_command: 'farm-node setup --local-url http://192.168.1.40:8792 --local-model auto',
    command: null,
    models: [],
    held_by: null,
    waiting: [],
    ...over,
  }
}

/** An Ollama node: it lists installed and loaded models and can load and unload them, but reports no memory. */
export function ollamaNode(id: number, name: string, over: Partial<LlmNode> = {}): LlmNode {
  return llmNode(id, name, {
    host_kind: 'ollama', can: { installed: true, load: true, unload: true, memory: false, context: true },
    vram_used_gb: null, vram_total_gb: null, ram_used_gb: null, ram_total_gb: null,
    loaded: [{ model: 'llama3.1:8b', api_model_id: 'llama3.1:8b', label: 'llama3.1:8b', status: 'ready', context: 8192, local_command: localCommand('llama3.1:8b', 'http://192.168.1.41:11434') }],
    installed: [
      { model: 'llama3.1:8b', name: 'llama3.1:8b', ready: true, disk_gb: 4.9 },
      { model: 'qwen2.5-coder:14b', name: 'qwen2.5-coder:14b', ready: true, disk_gb: 9 },
    ],
    share: { url: 'http://192.168.1.41:11434', state: 'on' },
    local_command: 'farm-node setup --local-url http://192.168.1.41:11434 --local-model auto',
    ...over,
  })
}

/** A plain OpenAI-compatible server (LM Studio, llama.cpp, vLLM, Basalt): it only lists models. Nothing can be loaded. */
export function openaiNode(id: number, name: string, over: Partial<LlmNode> = {}): LlmNode {
  return llmNode(id, name, {
    host_kind: 'openai', can: { installed: false, load: false, unload: false, memory: false, context: false },
    vram_used_gb: null, vram_total_gb: null, ram_used_gb: null, ram_total_gb: null,
    loaded: [{ model: 'qwen2.5-coder-7b-instruct', api_model_id: 'qwen2.5-coder-7b-instruct', label: 'qwen2.5-coder-7b-instruct', status: 'ready', context: null, local_command: localCommand('qwen2.5-coder-7b-instruct', 'http://192.168.1.42:1234') }],
    installed: [],
    share: { url: 'http://192.168.1.42:1234', state: 'on' },
    local_command: 'farm-node setup --local-url http://192.168.1.42:1234 --local-model auto',
    ...over,
  })
}

export class MockLlm {
  nodes: LlmNode[] = []
  tokens = new Map<number, { token: string; polls: number; nodeName: string | null }>()
  private nextId = { node: 60, token: 1, command: 1 }
  /** the context saved for a model, by "<node id>:<model>" (any model of the machine, added by hand or not) */
  private contexts = new Map<string, number | null>()
  /** polls of a node since its command was made, to walk it through pending, running and done */
  private polls = new Map<number, number>()

  constructor(private s: MockServer) {}

  /** The state of a listed model on a machine, as the server works it out. */
  private stateOf(n: LlmNode, model: string): LlmModelState {
    if (n.loaded.some((l) => l.status.toLowerCase() === 'ready' && (l.model === model || l.api_model_id === model))) return 'loaded'
    if (n.host_kind === 'openai') return 'unchecked'
    return n.installed.some((i) => i.model === model && i.ready) ? 'installed' : 'missing'
  }

  /** Where a worker reaches a model, as the server works it out: the id on the share, or why not. */
  shareTarget(n: LlmNode, model: string): { id: string; why: string } {
    if (n.share.state !== 'on' || !n.share.url) return { id: '', why: 'Turn on sharing on the machine first.' }
    const l = n.loaded.find((x) => (x.model === model || x.api_model_id === model) && x.api_model_id)
    if (l) return { id: l.api_model_id, why: '' }
    if (n.host_kind === 'ollama' || n.host_kind === 'openai') return { id: model, why: '' }
    return { id: '', why: 'Load it once so the farm learns its id.' }
  }

  /** The one list of models: loaded, installed and ready, then the names added by hand; n.models keeps the added ones. */
  view(n: LlmNode): LlmNode {
    const saved = n.models
    const names = [...new Set([...n.loaded.map((l) => l.model), ...n.installed.filter((i) => i.ready).map((i) => i.model), ...saved.map((e) => e.model)])]
    const models: LlmModelEntry[] = names.map((model) => {
      const t = this.shareTarget(n, model)
      return {
        model, state: this.stateOf(n, model), context: this.contexts.get(`${n.id}:${model}`) ?? saved.find((e) => e.model === model)?.context ?? null,
        efforts: saved.find((e) => e.model === model)?.efforts ?? effortsOf(n, model), saved: saved.some((e) => e.model === model),
        disk_gb: n.installed.find((i) => i.model === model)?.disk_gb ?? null, install: t.why === '', install_note: t.why,
      }
    })
    return { ...n, models }
  }

  /** The node as the API gives it: a command moves on each time it is read. */
  private out(n: LlmNode): LlmNode {
    const c = n.command
    if (c && (c.state === 'pending' || c.state === 'running')) {
      const k = (this.polls.get(n.id) ?? 0) + 1
      this.polls.set(n.id, k)
      if (k === 2) c.state = 'running'
      if (k >= 4) {
        c.state = 'done'
        c.finished_at = this.s.now().toISOString()
        if (c.kind === 'unload') {
          n.loaded = n.loaded.filter((l) => l.model !== c.model)
        } else {
          const m = n.installed.find((i) => i.model === c.model)
          const l: LlmLoaded = { model: c.model, api_model_id: c.model, label: m?.name ?? c.model, status: 'ready', context: null, local_command: localCommand(c.model, n.share.url) }
          n.loaded = [...(c.keep ? n.loaded : []), l]
        }
        n.local_command = n.loaded.length === 1 ? `farm-node setup --local-url ${n.share.url} --local-model auto` : ''
      }
    }
    return this.view(n)
  }

  handle(method: string, path: string, b: Record<string, unknown>): MockResponse | null {
    let m: RegExpMatchArray | null
    if (path === '/api/llm-nodes' && method === 'GET') return { status: 200, body: this.nodes.map((n) => this.out(n)) }
    if (path === '/api/llm-tokens' && method === 'POST') {
      const id = this.nextId.token++
      const token = `lreg_mock${String(id).padStart(4, '0')}abcdef`
      this.tokens.set(id, { token, polls: 0, nodeName: null })
      const res: LlmTokenCreated = {
        id, token, expires_at: new Date(this.s.now().getTime() + 59 * 60 * 1000).toISOString(),
        command: `& ([scriptblock]::Create((irm http://localhost:5173/install-llm.ps1))) -Token ${token}`,
        command_sh: `curl -fsSL http://localhost:5173/install-llm.sh | sh -s -- --token ${token}`,
      }
      return { status: 201, body: res }
    }
    if ((m = path.match(/^\/api\/llm-tokens\/(\d+)$/))) {
      const tk = this.tokens.get(Number(m[1]))
      if (!tk) return err(404, 'not_found', 'Unknown token.')
      tk.polls++
      if (tk.polls > 3) {
        if (!tk.nodeName) {
          tk.nodeName = 'new-pc'
          const id = this.nextId.node++
          this.nodes.push(llmNode(id, 'new-pc', { loaded: [], installed: [], share: { url: '', state: 'off' }, local_command: '', vram_used_gb: null, vram_total_gb: null }))
          this.s.emit('llm_node', { id })
        }
        const n = this.nodes.find((x) => x.name === tk.nodeName)!
        return { status: 200, body: { status: 'used', node: { id: n.id, name: n.name } } }
      }
      return { status: 200, body: { status: 'waiting', node: null } }
    }
    if ((m = path.match(/^\/api\/llm-nodes\/(\d+)\/model-context$/)) && method === 'PUT') {
      const n = this.nodes.find((x) => x.id === Number(m![1]))
      if (!n) return err(404, 'not_found', 'There is no model machine with this number.')
      if (!this.view(n).models.some((x) => x.model === b.model)) return err(400, 'invalid', 'That model is not one of this machine\'s models.', { model: 'That model is not one of this machine\'s models.' })
      const c = b.context == null ? null : Number(b.context)
      if (c != null && !(Number.isInteger(c) && c >= 1024 && c <= 1048576)) return err(400, 'invalid', 'Use a context of 1024 to 1048576 tokens, or the server\'s choice.', { context: 'Use a context of 1024 to 1048576 tokens, or the server\'s choice.' })
      this.contexts.set(`${n.id}:${String(b.model)}`, c)
      this.s.emit('llm_node', { id: n.id })
      return { status: 200, body: this.out(n) }
    }
    if ((m = path.match(/^\/api\/llm-nodes\/(\d+)\/(models|release)$/))) {
      const n = this.nodes.find((x) => x.id === Number(m![1]))
      if (!n) return err(404, 'not_found', 'There is no model machine with this number.')
      if (m[2] === 'release') {
        if (method !== 'POST') return null
        n.held_by = null
        n.waiting = []
        this.s.emit('llm_node', { id: n.id })
        return { status: 200, body: this.out(n) }
      }
      if (method !== 'PUT') return null
      const raw = Array.isArray(b.models) ? b.models : null
      if (!raw) return err(400, 'invalid', 'Send the list of models.', { models: 'Send the list of models.' })
      const names = raw.map((x) => String(x).trim())
      const bad = names.find((x) => !MODEL_NAME.test(x))
      if (bad !== undefined) return err(400, 'invalid', `'${bad}' is not a valid model name.`, { models: `'${bad}' is not a valid model name. Use letters, digits and . _ : / @ + - (at most 128 characters).` })
      if (new Set(names).size !== names.length) return err(400, 'invalid', 'A model is listed twice.', { models: 'A model is listed twice.' })
      if (names.length > 50) return err(400, 'invalid', 'At most 50 models.', { models: 'At most 50 models.' })
      n.models = names.map((model) => ({
        model, state: this.stateOf(n, model), context: n.models.find((e) => e.model === model)?.context ?? null, efforts: effortsOf(n, model),
        saved: true, disk_gb: null, install: true, install_note: '',
      }))
      this.s.emit('llm_node', { id: n.id })
      return { status: 200, body: this.out(n) }
    }
    if ((m = path.match(/^\/api\/llm-nodes\/(\d+)(\/load|\/unload)?$/))) {
      const n = this.nodes.find((x) => x.id === Number(m![1]))
      if (!n) return err(404, 'not_found', 'There is no model machine with this number.')
      if (m[2]) {
        if (method !== 'POST') return null
        const model = String(b.model ?? '')
        if (!(m[2] === '/unload' ? n.can.unload : n.can.load)) return err(400, 'invalid', 'This model server cannot do that.')
        if (!model) return err(400, 'invalid', 'Choose a model.', { model: 'Choose a model.' })
        if (n.status === 'offline') return err(409, 'llm_offline', 'The machine is not reporting, so it cannot load a model.')
        if (n.command && (n.command.state === 'pending' || n.command.state === 'running')) return err(409, 'llm_busy', 'Another load is still going on.')
        if (m[2] === '/unload') {
          if (!n.loaded.some((l) => l.model === model)) return err(400, 'model_not_loaded', 'This model is not loaded on the machine.')
        } else if (!n.installed.some((i) => i.model === model && i.ready)) return err(400, 'model_not_installed', 'This model is not installed and ready on the machine.')
        if (Number(b.context) !== 0 && b.context != null && m[2] === '/load') {
          const c = Number(b.context)
          if (!n.can.context) return err(400, 'invalid', 'That machine cannot apply a context length. Update farm-llm on it.', { context: 'That machine cannot apply a context length. Update farm-llm on it.' })
          if (!(Number.isInteger(c) && c >= 1024 && c <= 1048576)) return err(400, 'invalid', 'Use a context of 1024 to 1048576 tokens, or the server\'s choice.', { context: 'Use a context of 1024 to 1048576 tokens, or the server\'s choice.' })
        }
        const cmd: LlmCommandInfo = { id: this.nextId.command++, kind: m[2] === '/unload' ? 'unload' : 'load', model, keep: m[2] !== '/unload' && b.keep === true, state: 'pending', message: '', created_at: this.s.now().toISOString(), finished_at: null }
        n.command = cmd
        this.polls.set(n.id, 0)
        this.s.emit('llm_node', { id: n.id })
        return { status: 202, body: this.view(n) }
      }
      if (method === 'PATCH') {
        const name = String(b.name ?? '').trim()
        if (!name) return err(400, 'invalid', 'The name cannot be empty.', { name: 'The name cannot be empty.' })
        if (this.nodes.some((x) => x.id !== n.id && x.name === name)) return err(400, 'invalid', 'This name is taken.', { name: 'This name is taken.' })
        n.name = name
        this.s.emit('llm_node', { id: n.id })
      }
      if (method === 'DELETE') {
        this.nodes = this.nodes.filter((x) => x.id !== n.id)
        this.s.emit('llm_node', { id: n.id })
        return { status: 204 }
      }
      return { status: 200, body: this.out(n) }
    }
    return null
  }
}
