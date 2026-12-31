import { useId, useMemo, useState } from 'react'
import { useNavigate } from 'react-router'
import { ApiError, errorText, stepIssues, type StepIssue } from '../api/client'
import { useTaskAction } from '../api/hooks'
import type { PipelineStep, Spec, TaskDetail } from '../api/types'
import { Button, Dialog, Field, HelpTip, Notice } from '../ui'
import { hours } from '../lib/format'
import { TIME_LIMITS } from '../lib/labels'
import { RETRY_TEXT_MAX, browserPatch, type FromRetry } from '../lib/retry'
import { runsAgent, specChanged, stepName, updateStep } from '../lib/pipelineEdit'
import { useStepInfo } from '../lib/stepInfo'
import { StepModelFields, useWorkerProfiles } from './StepModel'

const clone = <T,>(v: T): T => JSON.parse(JSON.stringify(v)) as T

/** One step of the window: its name, where its model runs, program, model and effort, and the Browser box. */
function RetryStep({ step, original, onPatch, projectId, issues, profiles, harnesses }: { step: PipelineStep; original?: PipelineStep; onPatch: (p: Partial<PipelineStep>) => void; projectId: number; issues: StepIssue[]; profiles: string[]; harnesses: Record<string, string> }) {
  const info = useStepInfo(projectId, harnesses)
  const prefix = `retry-${step.id}`
  const own = issues.filter((i) => i.step === step.id)
  // machine, program, model and effort are shown at their fields; the rest of what is wrong with the step stands under it
  const loose = [...new Set(own.filter((i) => !['machine', 'profile', 'model', 'effort'].includes(i.field)).map((i) => i.message))]
  return (
    <li className="retry-step" aria-label={stepName(step)}>
      <span className="retry-step-name strong">{stepName(step)}</span>
      <div className="retry-step-fields">
        <StepModelFields step={step} onPatch={onPatch} projectId={projectId} profiles={profiles} harnesses={harnesses} info={info} issues={own} idPrefix={prefix} />
        <label className="check-row retry-browser">
          <input type="checkbox" checked={step.browser !== false} onChange={(e) => onPatch(browserPatch(e.target.checked, step, original))} />
          <span>Browser</span>
        </label>
      </div>
      {loose.map((m) => (
        <p key={m} className="field-error" role="alert">
          {m}
        </p>
      ))}
    </li>
  )
}

/**
 * Retry of a failed or canceled task, or of a step whose worker is lost: where to start from, a message for the agents,
 * the model and browser of the steps that run again, and whether to keep the work done so far. Without it the New task
 * page opens, filled in as this task was.
 */
export function RetryDialog({ task, onClose }: { task: TaskDetail; onClose: () => void }) {
  const nav = useNavigate()
  const m = useTaskAction(task.id)
  const uid = useId()
  const { profiles, harnesses } = useWorkerProfiles()
  const isFunction = task.action !== ''
  const keys = task.retry_from
  const [from, setFrom] = useState(keys[keys.length - 1] ?? '')
  const [text, setText] = useState('')
  const [keep, setKeep] = useState(true)
  const [spec, setSpec] = useState<Spec>(() => clone(task.pipeline))

  // the time limit: asked only when it is used up; the smallest that is larger than the time used is chosen
  const usedUp = task.run_time_s >= task.time_limit_s
  const fits = useMemo(() => TIME_LIMITS.filter((s) => s > task.run_time_s), [task.run_time_s])
  const [limit, setLimit] = useState(fits[0] ?? 0)
  const noLimit = usedUp && fits.length === 0
  const used = `Used: ${hours(task.run_time_s)} of ${hours(task.time_limit_s)}.`
  // when no limit is large enough, the only way is a new task
  const kept = keep && !noLimit

  const changed = !isFunction && specChanged(spec, task.pipeline)
  const startAt = kept ? Math.max(0, spec.steps.findIndex((s) => s.id === from)) : 0
  const runs = isFunction ? [] : spec.steps.slice(startAt).filter(runsAgent)
  const nameOf = (key: string) => task.steps.find((s) => s.key === key)?.name ?? key

  const err = m.error instanceof ApiError ? m.error : null
  const issues = stepIssues(m.error)
  const known = new Set(['from', 'text', 'time_limit_s'])
  const noticeText = m.isError && !err?.fields.from && !err?.fields.text && !err?.fields.time_limit_s && !issues.some((i) => i.step !== '') ? errorText(m.error) : null
  // a step that does not stand in the window (an earlier one the work can go back to) is named with its problem
  const hiddenIssues = issues.filter((i) => i.step !== '' && !runs.some((s) => s.id === i.step))
  const wholeIssues = issues.filter((i) => i.step === '' && !(err && Object.keys(err.fields).some((k) => known.has(k))))

  function patch(id: string, p: Partial<PipelineStep>) {
    if (m.isError) m.reset()
    setSpec((s) => updateStep(s, id, p))
  }
  function submit() {
    if (!kept) {
      const state: FromRetry = { message: text.trim(), pipeline: changed ? spec : null }
      nav(`/tasks/new?from=${task.id}`, { state })
      return
    }
    m.mutate(
      {
        path: 'retry',
        body: { from, ...(text.trim() ? { text: text.trim() } : {}), ...(changed ? { pipeline: spec } : {}), ...(usedUp ? { time_limit_s: limit } : {}) },
      },
      { onSuccess: onClose },
    )
  }

  return (
    <Dialog title="Retry" onClose={onClose} wide>
      <form
        className="stack retry-form"
        onSubmit={(e) => {
          e.preventDefault()
          submit()
        }}
      >
        {kept && keys.length > 1 && (
          <Field label="Start from" help="retry.from" htmlFor={`${uid}-from`} error={err?.fields.from}>
            <select
              id={`${uid}-from`}
              value={from}
              onChange={(e) => {
                if (m.isError) m.reset()
                setFrom(e.target.value)
              }}
            >
              {keys.map((k) => (
                <option key={k} value={k}>
                  {nameOf(k)}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label="Anything to add? (optional)" help="retry.text" htmlFor={`${uid}-text`} error={err?.fields.text}>
          <textarea
            id={`${uid}-text`}
            rows={3}
            maxLength={RETRY_TEXT_MAX}
            value={text}
            placeholder="For example: Also handle the case where the list is empty."
            onChange={(e) => {
              if (m.isError) m.reset()
              setText(e.target.value)
            }}
          />
        </Field>
        {runs.length > 0 && (
          <div className="field" role="group" aria-label="Steps">
            <div className="label-row">
              <span className="field-label">Steps</span>
              <HelpTip id="retry.steps" />
            </div>
            <ul className="retry-steps">
              {runs.map((s) => (
                <RetryStep key={s.id} step={s} original={task.pipeline.steps.find((x) => x.id === s.id)} onPatch={(p) => patch(s.id, p)} projectId={task.project.id} issues={issues} profiles={profiles} harnesses={harnesses} />
              ))}
            </ul>
          </div>
        )}
        {usedUp && !noLimit && kept && (
          <Field label="Time limit" help="retry.limit" htmlFor={`${uid}-limit`} error={err?.fields.time_limit_s} hint={used}>
            <select id={`${uid}-limit`} value={limit} onChange={(e) => setLimit(Number(e.target.value))}>
              {fits.map((s) => (
                <option key={s} value={s}>
                  {hours(s)}
                </option>
              ))}
            </select>
          </Field>
        )}
        {noLimit && (
          <Notice tone="warning" role="status">
            The time of this task is used up, and no limit is large enough to go on. Start a new task instead.
          </Notice>
        )}
        {!isFunction && (
          <div className="stack retry-keep">
            <div className="label-row">
              <label className="check-row">
                <input type="checkbox" checked={kept} disabled={noLimit} onChange={(e) => setKeep(e.target.checked)} />
                <span className="strong">Keep what was done so far</span>
              </label>
              <HelpTip id="retry.keep" />
            </div>
            {kept ? (
              <Notice tone="warning">The changes and reports made so far are kept. The agent continues from them.</Notice>
            ) : (
              <Notice tone="neutral">A new task starts from zero, with the form filled in as this one was. This task stays as it is.</Notice>
            )}
          </div>
        )}
        {wholeIssues.map((i) => (
          <p key={i.message} className="field-error" role="alert">
            {i.message}
          </p>
        ))}
        {hiddenIssues.map((i) => (
          <p key={`${i.step}-${i.message}`} className="field-error" role="alert">
            {nameOf(i.step)}: {i.message}
          </p>
        ))}
        {noticeText && (
          <Notice tone="error" role="alert">
            {noticeText}
          </Notice>
        )}
        <div className="row-end">
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" busy={m.isPending}>
            {kept ? 'Retry' : 'Open new task form'}
          </Button>
        </div>
      </form>
    </Dialog>
  )
}
