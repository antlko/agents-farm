import type { NodeLostPolicy, Worker } from '../api/types'
import { hours, plainMarkdown, plural } from './format'
import { POLICY_LABEL } from './labels'

export interface ProjectValues {
  name: string
  color: string
  instructions: string
  setup_script: string
  setup_secrets: string[]
  all_workers: boolean
  worker_ids: number[]
  default_pipeline_id: number | null
  max_tasks: number
  time_limit_s: number
  on_node_lost: NodeLostPolicy
}

export const COLORS = ['#4C66F0', '#D0528F', '#1C8F61', '#C98A0C', '#CF3F2A', '#5F6B7E']
const COLOR_NAMES: Record<string, string> = {
  '#4C66F0': 'Blue',
  '#D0528F': 'Pink',
  '#1C8F61': 'Green',
  '#C98A0C': 'Amber',
  '#CF3F2A': 'Red',
  '#5F6B7E': 'Grey',
}
export const colorName = (hex: string): string => COLOR_NAMES[hex.toUpperCase()] ?? hex
export const MAX_TASKS = [1, 2, 3, 5, 10]
export const SECRET_NAME = /^[A-Z][A-Z0-9_]{0,63}$/

export const DEFAULT_VALUES: ProjectValues = {
  name: '',
  color: COLORS[0]!,
  instructions: '',
  setup_script: '',
  setup_secrets: [],
  all_workers: true,
  worker_ids: [],
  default_pipeline_id: null,
  max_tasks: 3,
  time_limit_s: 28800,
  on_node_lost: 'ask',
}

export function workersSummary(v: Pick<ProjectValues, 'all_workers' | 'worker_ids'>, workers: Worker[]): string {
  if (v.all_workers) return workers.length === 0 ? 'All workers, including ones you connect later' : 'All workers, including ones you connect later'
  if (v.worker_ids.length === 0) return 'None selected, tasks will wait'
  return `${plural(v.worker_ids.length, 'selected worker')}`
}

export function setupSummary(v: Pick<ProjectValues, 'setup_script' | 'setup_secrets'>): string {
  if (!v.setup_script.trim()) return 'No setup script'
  const first = v.setup_script.split('\n').find((l) => l.trim()) ?? ''
  const n = v.setup_secrets.length
  return `${first.length > 60 ? `${first.slice(0, 57)}...` : first}${n ? `, ${plural(n, 'secret')}` : ''}`
}

export function instructionsSummary(v: Pick<ProjectValues, 'instructions'>): string {
  const first = v.instructions.split('\n').map((l) => plainMarkdown(l)).find((l) => l)
  if (!first) return 'Optional. Tells every agent how this project works.'
  return first.length > 70 ? `${first.slice(0, 67)}...` : first
}

export function pipelineSummary(v: Pick<ProjectValues, 'default_pipeline_id'>, pipelines: { id: number; name: string }[]): string {
  return pipelines.find((p) => p.id === v.default_pipeline_id)?.name ?? 'None'
}

export function limitsSummary(v: Pick<ProjectValues, 'max_tasks' | 'time_limit_s' | 'on_node_lost'>): string {
  return `${v.max_tasks} tasks at once, ${hours(v.time_limit_s)} each, ${POLICY_LABEL[v.on_node_lost].toLowerCase()} if a worker disappears`
}

/** Fine-grained token instructions, shown wherever a token is asked for. */
export const TOKEN_HELP_URL = 'https://github.com/settings/personal-access-tokens/new'
