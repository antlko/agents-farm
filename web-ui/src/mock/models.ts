// The model catalogue of backend/internal/catalog, for the mock API.
import type { Effort, ModelInfo } from '../api/types'

export const EFFORTS: Effort[] = ['low', 'medium', 'high', 'xhigh', 'max']
const claude = (id: string, label: string, def: Effort, older = false): ModelInfo => ({ id, label, harness: 'claude', efforts: EFFORTS, default_effort: def, older, alias_of: null })
const codex = (id: string, label: string, def: Effort): ModelInfo => ({ id, label, harness: 'codex', efforts: EFFORTS, default_effort: def, older: false, alias_of: null })

/** The catalogue of backend/internal/catalog, with the four aliases last. */
export const MODELS: ModelInfo[] = [
  claude('claude-opus-5-6', 'Opus 5.6', 'medium'),
  claude('claude-sonnet-5-6', 'Sonnet 5.6', 'medium'),
  claude('claude-haiku-5-5', 'Haiku 5.5', 'medium'),
  claude('claude-fable-5-2', 'Fable 5.2', 'medium'),
  claude('claude-opus-5-5', 'Opus 5.5', 'medium', true),
  claude('claude-opus-5', 'Opus 5', 'high', true),
  claude('claude-opus-4-8', 'Opus 4.8', 'high', true),
  claude('claude-opus-4-7', 'Opus 4.7', 'xhigh', true),
  claude('claude-sonnet-5-5', 'Sonnet 5.5', 'medium', true),
  claude('claude-sonnet-5', 'Sonnet 5', 'high', true),
  claude('claude-fable-5-1', 'Fable 5.1', 'high', true),
  codex('gpt-6.3-astra', 'GPT-6.3 Astra', 'low'),
  codex('gpt-6.2-sol', 'GPT-6.2 Sol', 'low'),
  codex('gpt-6.2-astra', 'GPT-6.2 Astra', 'low'),
  codex('gpt-6.1-sol', 'GPT-6.1 Sol', 'low'),
  codex('gpt-6.1-terra', 'GPT-6.1 Terra', 'low'),
  codex('gpt-6-luna', 'GPT-6 Luna', 'medium'),
  ...[
    ['opus', 'Opus', 'claude-opus-5-6', 'Opus 5.6'],
    ['sonnet', 'Sonnet', 'claude-sonnet-5-6', 'Sonnet 5.6'],
    ['haiku', 'Haiku', 'claude-haiku-5-5', 'Haiku 5.5'],
    ['fable', 'Fable', 'claude-fable-5-2', 'Fable 5.2'],
  ].map(([id, family, target, today]): ModelInfo => ({ ...claude(id!, `${family}, newest (${today} today)`, 'medium'), alias_of: target! })),
]
