import type { KeyboardEvent, ReactNode } from 'react'
import { MAX_SLOTS, numberProblem, wholeNumber } from '../lib/pipelineEdit'
import { Field } from '../ui'

/**
 * A text that cannot be the value of its field. It stays in the field with its reason and never enters the pipeline.
 * The step editor keeps such texts by step and field, so choosing another step does not lose them.
 */
export interface Draft {
  text: string
  /** why it is not the value; '' = the person is still typing */
  message: string
  /** a number field: the value it was typed over. When the pipeline has another one now, the text is out of date */
  over?: number
}

export interface NumberTextProps {
  id: string
  value: number
  /** shown instead of the number, for a value that is not one */
  shown?: string
  min: number
  max: number
  onChange: (n: number) => void
  draft: Draft | undefined
  onDraft: (d: Draft | null) => void
  invalid?: boolean
  label?: string
  describedBy?: string
  placeholder?: string
}

/** A whole number as text, so that anything typed stays visible. Up and Down change it by one. */
export function NumberText({ id, value, shown, min, max, onChange, draft, onDraft, invalid, label, describedBy, placeholder }: NumberTextProps) {
  const kept = draft && draft.over === value ? draft : undefined
  const text = kept ? kept.text : (shown ?? String(value))
  function type(next: string) {
    const n = wholeNumber(next, min)
    if (n === null && next.trim() !== String(value)) return onDraft({ text: next, message: numberProblem(min, max), over: value })
    onDraft(null)
    if (n !== null && n !== value) onChange(n)
  }
  function key(e: KeyboardEvent) {
    const by = e.key === 'ArrowUp' ? 1 : e.key === 'ArrowDown' ? -1 : 0
    if (!by || e.altKey || e.ctrlKey || e.metaKey) return
    e.preventDefault()
    type(String(Math.min(max, Math.max(min, (wholeNumber(text, 0) ?? min - by) + by))))
  }
  return (
    <input
      id={id}
      className="number-text"
      type="text"
      inputMode="numeric"
      autoComplete="off"
      aria-label={label}
      aria-invalid={!!kept || invalid || undefined}
      aria-describedby={describedBy}
      placeholder={placeholder}
      value={text}
      onChange={(e) => type(e.target.value)}
      onKeyDown={key}
    />
  )
}

export interface SlotsInputProps {
  id: string
  /** 1 and more, -1 = the whole worker, 0 = the text of the pipeline has a number below 1 (left alone until another is typed) */
  value: number
  onChange: (slots: number) => void
  draft: Draft | undefined
  onDraft: (d: Draft | null) => void
  /** beside the field: the largest connected worker, or that there is none; null while it is not known */
  largest: ReactNode
  warning?: string
  error?: string
}

/** How many slots a step takes: a number, or the whole worker. */
export function SlotsInput({ id, value, onChange, draft, onDraft, largest, warning, error }: SlotsInputProps) {
  const whole = value === -1
  const typed = draft && draft.over === value ? draft.message : ''
  return (
    <Field label="Slots" help="step.slots" htmlFor={id} warning={warning} error={typed || error}>
      <div className="slots-row">
        <NumberText id={id} value={value} shown={whole ? '' : undefined} placeholder={whole ? 'all' : undefined} min={1} max={MAX_SLOTS} onChange={onChange} draft={draft} onDraft={onDraft} invalid={!!error} describedBy={`${id}-largest`} />
        <label className="check-row">
          <input
            type="checkbox"
            checked={whole}
            onChange={(e) => {
              onDraft(null)
              onChange(e.target.checked ? -1 : 1)
            }}
          />
          <span>Whole worker</span>
        </label>
        <span className="sub" id={`${id}-largest`}>
          {largest}
        </span>
      </div>
    </Field>
  )
}
