import { useState } from 'react'
import { useModels } from '../api/hooks'
import { defaultEffortOf, EFFORT_LABEL, effortsFor, findModel, isAlias, modelGroups, modelLabel, stepModel, type ModelValue } from '../api/models'
import type { Effort, ModelInfo } from '../api/types'
import { Field, type HelpId } from '../ui'

export type { ModelValue } from '../api/models'

const OTHER = '__other__'
const MODEL_RE = /^[A-Za-z0-9][A-Za-z0-9._:/[\]-]{0,99}$/

export interface ModelPickerProps {
  /** the agent program: only its models are offered */
  harness: string
  /** what is set here; '' = as `base` */
  value: ModelValue
  /** what applies when nothing is set here: the component's own model and effort, or a function's. '' values = there is nothing below */
  base: ModelValue
  /** whose model `base` is, for "from Coder"; '' = do not say where the model comes from */
  baseTitle: string
  /** gets the whole new value; the model and effort of `base` are sent as '' */
  onChange: (v: ModelValue) => void
  idPrefix?: string
  disabled?: boolean
  /** the names of the two fields when a form has more than one picker */
  labels?: { model: string; effort: string }
  /** a "?" button after the label of the model */
  help?: HelpId
  /** what the rules say about the two values */
  errors?: { model?: string; effort?: string }
}

/**
 * Model and effort of a step, an agent or a project function. Both fields always show a concrete entry: what is set
 * here, else that of `base`.
 */
export function ModelPicker({ harness, value, base, baseTitle, onChange, idPrefix = 'model', disabled, labels = { model: 'Model', effort: 'Effort' }, help, errors = {} }: ModelPickerProps) {
  const catalogue = useModels()
  const models = catalogue.data ?? []
  const groups = modelGroups(models, harness)
  const [pickedOther, setOther] = useState(false)
  const [note, setNote] = useState('')

  /** what a value means on top of `base` */
  const effective = (v: ModelValue): ModelValue => stepModel(v, { model: base.model, effort: base.effort, codex_model: base.model, codex_effort: base.effort }, 'claude', models)
  const now = effective(value)
  const efforts = effortsFor(models, now.model)
  const listed = [...groups.current, ...groups.older].some((m) => m.id === now.model)
  const alias = isAlias(models, now.model)
  // "Other model..." was chosen here, or the value is not in the list. The list may arrive after the first render, so
  // this is worked out each time instead of once.
  const other = pickedOther || (!catalogue.isPending && value.model !== '' && value.model !== base.model && !listed && !alias)

  if (!base.model && !value.model && !catalogue.isPending && groups.current.length === 0) return <p className="muted">This program has no models.</p>

  /** `typed`: the text is not finished, so the model of `base` stays as it is until the field is left */
  function change(model: string, typed = false) {
    const next: ModelValue = { model: model === base.model && !typed ? '' : model, effort: value.effort }
    const to = next.model || base.model
    setNote('')
    if (now.effort && !effortsFor(models, to).includes(now.effort)) {
      next.effort = base.model ? '' : defaultEffortOf(models, to)
      const used = effective(next).effort
      setNote(`${modelLabel(models, to)} has no such level. ${used ? EFFORT_LABEL[used] : 'Its own'} is used now.`)
    }
    onChange(next)
  }
  function pick(id: string) {
    setOther(id === OTHER)
    if (id !== OTHER) change(id)
    else if (listed || alias) change('')
  }
  function pickEffort(effort: Effort) {
    setNote('')
    onChange({ model: value.model, effort: effort === effective({ model: value.model, effort: '' }).effort ? '' : effort })
  }

  const shown = findModel(models, now.model)
  const bad = other && value.model !== '' && !MODEL_RE.test(value.model)
  const origin = !baseTitle ? '' : value.model ? 'set in this step' : `from ${baseTitle}`
  const option = (m: ModelInfo) => (
    <option key={m.id} value={m.id}>
      {m.label}
    </option>
  )
  return (
    <div className="model-picker">
      <div className="model-col">
        <Field label={labels.model} help={help} htmlFor={`${idPrefix}-model`} error={errors.model || (bad ? 'Use letters, digits and . _ : / [ ] - only.' : undefined)}>
          <select id={`${idPrefix}-model`} value={other ? OTHER : now.model} disabled={disabled} onChange={(e) => pick(e.target.value)}>
            {!other && !listed && <option value={now.model}>{now.model ? modelLabel(models, now.model) : 'Choose a model'}</option>}
            {groups.current.map(option)}
            {groups.older.length > 0 && <optgroup label="Older">{groups.older.map(option)}</optgroup>}
            <option value={OTHER}>Other model...</option>
          </select>
        </Field>
        {other && (
          <Field label={`${labels.model} ID`} htmlFor={`${idPrefix}-other`}>
            <input
              id={`${idPrefix}-other`}
              className="mono"
              spellCheck={false}
              value={value.model}
              disabled={disabled}
              onChange={(e) => {
                setOther(true) // stays open while the text is emptied
                change(e.target.value.trim(), true)
              }}
              onBlur={() => {
                if (value.model !== '' && value.model === base.model) pick(base.model)
              }}
            />
          </Field>
        )}
        {!other && now.model !== '' && (
          <span className="sub model-id">
            <span className="mono">{shown && shown.id !== now.model ? `${now.model} = ${shown.id}` : now.model}</span>
            {origin && <span>, {origin}</span>}
          </span>
        )}
      </div>
      <div className="model-col">
        <Field label={labels.effort} htmlFor={`${idPrefix}-effort`} error={errors.effort}>
          <select id={`${idPrefix}-effort`} value={now.effort} disabled={disabled} onChange={(e) => pickEffort(e.target.value as Effort)}>
            {now.effort === '' && <option value="">Set by the program</option>}
            {now.effort !== '' && !efforts.includes(now.effort) && <option value={now.effort}>{EFFORT_LABEL[now.effort] ?? now.effort}</option>}
            {efforts.map((e) => (
              <option key={e} value={e}>
                {EFFORT_LABEL[e]}
              </option>
            ))}
          </select>
        </Field>
        {note && (
          <span className="sub" role="status">
            {note}
          </span>
        )}
      </div>
    </div>
  )
}
