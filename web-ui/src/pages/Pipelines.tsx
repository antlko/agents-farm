import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api, ApiError, errorText, type StepIssue } from '../api/client'
import { editPipeline, isCannotEdit, keys, usePipeline, usePipelines, useWorkers, validatePipeline } from '../api/hooks'
import type { NodeLostPolicy, Pipeline, PipelineError, PipelineWarning, Spec, StepRange } from '../api/types'
import { Async, Button, Card, CardHeader, ConfirmDialog, Empty, ErrorState, Field, LinkButton, Loading, Notice, PageTitle } from '../ui'
import { listed, relativeTime } from '../lib/format'
import { POLICY_LABEL } from '../lib/labels'
import { useLeaveGuard } from '../lib/leaveGuard'
import { changedTwice, copyName, problemsText, rebaseSpec, sameSpec, stepName } from '../lib/pipelineEdit'
import { PIPELINE_ROW, StepEditor, useMinWidth } from '../components/StepEditor'
import { TextEditor } from '../components/TextEditor'

const TEMPLATE = `name: My pipeline
on_node_lost: ask
steps:
  - id: code
    type: agent
    profile: claude
    subagents: [researcher, adviser]
  - id: test
    type: check
    on_fail: {goto: code, max: 3}
    run: |
      make build
      make test
  - id: review
    type: reviewer
    profile: claude
    on_reject: {goto: code, max: 2}
  - id: approve
    type: approval
  - id: pr
    type: pull_request
`

/** How many step names the list of pipelines shows. */
const NAMES_SHOWN = 10

/** "Code, Review, Approve"; a long pipeline ends with "and 30 more". */
function stepsText(spec: Spec): string {
  const names = spec.steps.map(stepName)
  if (names.length <= NAMES_SHOWN) return names.join(', ')
  return `${names.slice(0, NAMES_SHOWN).join(', ')} and ${names.length - NAMES_SHOWN} more`
}

export function PipelinesPage() {
  const q = usePipelines()
  const now = new Date()
  return (
    <>
      <PageTitle title="Pipelines" help="pipelines.list">
        <LinkButton to="/pipelines/files">Files</LinkButton>
        <LinkButton to="/pipelines/new" variant="primary">New pipeline</LinkButton>
      </PageTitle>
      <Async query={q}>
        {(list) =>
          list.length === 0 ? (
            <Card>
              <Empty title="No pipelines yet" action={<LinkButton to="/pipelines/new" variant="primary">New pipeline</LinkButton>}>
                A task needs a pipeline: the steps it goes through. One step is enough.
              </Empty>
            </Card>
          ) : (
            <Card>
              <div className="table-scroll">
                <table className="table pipelines-table">
                  <thead>
                    <tr>
                      <th>Pipeline</th>
                      <th>Steps</th>
                      <th>Updated</th>
                    </tr>
                  </thead>
                  <tbody>
                    {list.map((p) => (
                      <tr key={p.id}>
                        <td className="cell-task">
                          <Link to={`/pipelines/${p.id}`} className="task-title">{p.name}</Link>
                          {p.description && <span className="sub">{p.description}</span>}
                        </td>
                        <td data-label="Steps">{stepsText(p.spec)}</td>
                        <td data-label="Updated" className="muted cell-updated">{relativeTime(p.updated_at, now)} ago</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </Card>
          )
        }
      </Async>
    </>
  )
}

const EDIT_AFTER_MS = 250
const VALIDATE_AFTER_MS = 400
const CANNOT_READ = 'Fix the YAML to change steps here.'
const CANNOT_EDIT = 'This YAML cannot be edited from the form. Edit the text instead.'

/** What the editor opens with: a saved pipeline, or the copy of one. `spec` null = the text has to be read first. */
interface StartText {
  yaml: string
  spec: Spec | null
  warnings: PipelineWarning[]
}
/** What the server read in a text. */
interface Known {
  yaml: string
  spec: Spec
}
interface FormEdit {
  /** the steps the change started from */
  base: Spec
  /** what the form shows now */
  want: Spec
}
interface Reading {
  errors: PipelineError[]
  warnings: PipelineWarning[]
  spec: Spec | null
  ranges: StepRange[]
}

/**
 * The text of a pipeline and the form over it: one state, which may break rules for a while. A change of the form is
 * written into the text by the server 250 ms later, a change of the text is read by the server after 400 ms. Nothing is
 * taken back because a rule is broken; only saving needs a pipeline without errors.
 */
function usePipelineText(start: StartText | null) {
  const [yaml, setYamlState] = useState(start?.yaml ?? TEMPLATE)
  const yamlRef = useRef(yaml)
  const setYaml = (v: string) => {
    yamlRef.current = v
    setYamlState(v)
  }
  /** what the form shows: the last readable text, with the form's own change on top until it is written */
  const [spec, setSpec] = useState<Spec | null>(start?.spec ?? null)
  const [errors, setErrorsState] = useState<PipelineError[]>([])
  const errorsRef = useRef(errors)
  const [warnings, setWarnings] = useState<PipelineWarning[]>(start?.warnings ?? [])
  const [ranges, setRanges] = useState<StepRange[]>([])
  const [checking, setChecking] = useState(false)
  /** a form change is not in the text yet */
  const [pending, setPending] = useState(false)
  /** why the form is locked: the text cannot be read, or not be changed from the form */
  const [locked, setLocked] = useState<'' | typeof CANNOT_READ | typeof CANNOT_EDIT>('')
  /** the server did not answer: the form's change is kept and not written, or the text is not checked */
  const [unsent, setUnsent] = useState('')
  const [unchecked, setUnchecked] = useState('')
  const [again, setAgain] = useState(0)
  const [note, setNote] = useState('')

  const known = useRef<Known | null>(start?.spec ? { yaml: start.yaml, spec: start.spec } : null)
  const form = useRef<FormEdit | null>(null)
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const inflight = useRef<Promise<void> | null>(null)
  /** the text before and after the last change of the form: taking the change back gives the old text, with its comments */
  const before = useRef<{ old: Known; text: string } | null>(null)
  /** the last try did not write the form's change */
  const failed = useRef(false)
  /** the text whose errors and lines are shown */
  const shown = useRef<string | null>(null)

  /** Shows what the server read in `text`, which is what the editor holds. */
  function show(text: string, r: Reading) {
    shown.current = text
    errorsRef.current = r.errors
    setErrorsState(r.errors)
    setWarnings(r.warnings)
    setRanges(r.ranges)
    setUnchecked('')
    if (r.spec) known.current = { yaml: text, spec: r.spec }
    setLocked(r.spec ? '' : CANNOT_READ)
  }

  // The text was typed (or the page just opened): read it, at once the first time.
  useEffect(() => {
    if (shown.current === yaml) {
      setChecking(false) // it came from the server's own answer
      return
    }
    let stale = false
    setChecking(true)
    const t = setTimeout(
      () => {
        validatePipeline(yaml)
          .then((r) => {
            if (stale) return
            show(yaml, r)
            if (!r.spec) return
            if (form.current) void run() // the form's change waited for a readable text
            else setSpec(r.spec)
          })
          .catch((e) => !stale && setUnchecked(errorText(e)))
          .finally(() => !stale && setChecking(false))
      },
      shown.current === null ? 0 : VALIDATE_AFTER_MS,
    )
    return () => {
      stale = true
      clearTimeout(t)
    }
  }, [yaml, again])

  /** The form's change stays where it is and waits: for the server, or for a text that can be read. */
  function wait(why = '') {
    failed.current = true
    setUnsent(why)
  }
  /** The form's change is over: written, or it cannot be. */
  function settle(written: boolean) {
    failed.current = !written
    form.current = null
    setPending(false)
    setUnsent('')
    if (known.current) setSpec(known.current.spec)
  }

  async function send(): Promise<void> {
    const text = yamlRef.current
    if (!form.current) return
    if (known.current?.yaml !== text) {
      // the text was typed in since the last answer
      let r
      try {
        r = await validatePipeline(text)
      } catch (e) {
        return wait(errorText(e))
      }
      if (yamlRef.current !== text) return send()
      show(text, r)
      if (!r.spec) return wait()
    }
    const at = known.current!
    // onto what the text says now; the same object when nothing else changed
    const want = rebaseSpec(form.current.base, form.current.want, at.spec)
    if (!want) {
      settle(false)
      setNote('The YAML changed while the form change was being applied. Change it again.')
      return
    }
    const both = changedTwice(form.current.base, form.current.want, at.spec)
    if (both.length > 0) setNote(`Changed in the form and in the YAML at the same time: ${listed(both)}. The value of the form is used.`)
    form.current = { base: at.spec, want }
    setSpec(want)
    const back = before.current?.text === text && sameSpec(before.current.old.spec, want) ? before.current.old.yaml : null
    let res
    try {
      res = back === null ? await editPipeline(text, want) : { ...(await validatePipeline(back)), yaml: back }
    } catch (e) {
      if (yamlRef.current !== text) return send()
      if (isCannotEdit(e)) {
        settle(false)
        setLocked(CANNOT_EDIT)
      } else wait(errorText(e))
      return
    }
    if (yamlRef.current !== text) return send() // the text changed meanwhile: drop the answer and send again
    if (!res.spec) {
      show(text, res)
      return wait()
    }
    before.current = back === null ? { old: at, text: res.yaml } : null
    show(res.yaml, res)
    setYaml(res.yaml)
    setUnsent('')
    const latest = form.current.want
    if (latest === want) settle(true)
    else {
      // the form changed again while this was in the air: its change goes next, on top of this answer
      const next = rebaseSpec(want, latest, res.spec) ?? latest
      form.current = { base: res.spec, want: next }
      setSpec(next)
      schedule()
    }
  }
  function run(): Promise<void> {
    if (timer.current) clearTimeout(timer.current)
    timer.current = null
    // one at a time: what is on its way takes the latest change with it
    if (inflight.current) return inflight.current
    const p = send().finally(() => {
      inflight.current = null
    })
    inflight.current = p
    return p
  }
  function schedule() {
    if (timer.current) clearTimeout(timer.current)
    timer.current = setTimeout(() => void run(), EDIT_AFTER_MS)
  }
  useEffect(
    () => () => {
      if (timer.current) clearTimeout(timer.current)
    },
    [],
  )

  /** Waits until the form's change is in the text. False: it is not, or the text has errors, so it must not be saved. */
  async function flush(): Promise<boolean> {
    failed.current = false
    while (form.current && !failed.current) await run()
    return !failed.current && errorsRef.current.length === 0
  }

  /** A change of the form. */
  function change(next: Spec) {
    if (locked || !spec) return
    form.current = { base: form.current?.base ?? spec, want: next }
    setNote('')
    setPending(true)
    setSpec(next)
    schedule()
  }
  /** A change of the text. */
  function type(text: string) {
    setNote('')
    setYaml(text)
  }
  return { yaml, yamlRef, spec, errors, warnings, ranges, checking, pending, locked, unsent, unchecked, note, change, type, flush, retry: () => void run(), checkAgain: () => setAgain((n) => n + 1) }
}

/** Save stopped because the form's change is not in the text, or broke a rule; the page says why. */
class SaveStopped extends Error {}

const YAML_KEY = 'farm.yaml'
function storedYaml(): boolean | null {
  try {
    const v = localStorage.getItem(YAML_KEY)
    return v === null ? null : v === 'show'
  } catch {
    return null
  }
}
function storeYaml(show: boolean) {
  try {
    localStorage.setItem(YAML_KEY, show ? 'show' : 'hide')
  } catch {
    // a browser that keeps nothing: the choice counts until the page is left
  }
}

/** `pipeline` null: a new one, from the template or from `copy`. */
function Editor({ pipeline, copy = null }: { pipeline: Pipeline | null; copy?: StartText | null }) {
  const nav = useNavigate()
  const qc = useQueryClient()
  const workers = useWorkers()
  const start = pipeline ?? copy
  const text = usePipelineText(start)
  const { yaml, spec, errors, locked } = text
  const [version, setVersion] = useState(pipeline?.version ?? 0)
  const [base, setBase] = useState(pipeline?.yaml ?? '')
  const [selected, setSelected] = useState(start?.spec?.steps[0]?.id ?? PIPELINE_ROW)
  const [unfinished, setUnfinished] = useState<StepIssue[]>([])
  const [remove, setRemove] = useState(false)
  const [saved, setSaved] = useState(false)
  const roomy = useMinWidth(1280)
  const phone = !useMinWidth(760)
  const [yamlOpen, setYamlOpen] = useState(() => storedYaml() ?? roomy)
  // a locked form is changed in the text only
  useEffect(() => {
    if (locked) setYamlOpen(true)
  }, [locked])

  const profiles = useMemo(() => {
    const names = new Set<string>()
    for (const w of workers.data ?? []) for (const p of w.profiles) names.add(p.name)
    return names.size ? [...names] : ['claude', 'codex']
  }, [workers.data])
  const harnesses = useMemo(() => {
    const m: Record<string, string> = { claude: 'claude', codex: 'codex' }
    for (const w of workers.data ?? []) for (const p of w.profiles) m[p.name] = p.local ? 'local' : p.harness
    return m
  }, [workers.data])

  const save = useMutation({
    mutationFn: async () => {
      if (!(await text.flush())) throw new SaveStopped()
      const now = text.yamlRef.current
      return pipeline ? api.put<Pipeline>(`/api/pipelines/${pipeline.id}`, { yaml: now, version }) : api.post<Pipeline>('/api/pipelines', { yaml: now })
    },
    onSuccess: (p) => {
      setVersion(p.version)
      setBase(p.yaml)
      setSaved(true)
      void qc.invalidateQueries({ queryKey: keys.pipelines })
      qc.setQueryData(keys.pipeline(p.id), p)
      if (!pipeline) nav(`/pipelines/${p.id}`, { replace: true })
    },
  })
  const del = useMutation({
    mutationFn: () => api.del(`/api/pipelines/${pipeline!.id}`),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: keys.pipelines })
      nav('/pipelines')
    },
  })
  const dirty = yaml !== base || text.pending
  // the new pipeline opens in an editor of its own, which knows only what was sent: nothing can be typed until then
  const creating = !pipeline && (save.isPending || save.isSuccess)
  // a new pipeline is only "changed" once it differs from the text it started with
  useLeaveGuard((pipeline ? dirty : yaml !== (copy?.yaml ?? TEMPLATE) || text.pending) || unfinished.length > 0)
  const conflict = save.error instanceof ApiError && save.error.code === 'version_conflict'

  // a text over a number that breaks a rule is one problem, not two
  const problems = [...errors.filter((e) => !unfinished.some((u) => u.field === 'slots' && e.field === 'slots' && u.step === e.step)), ...unfinished]
  function showProblem() {
    const p = problems[0]
    if (!p) return
    if (locked) document.querySelector<HTMLElement>('.pipeline-yaml textarea')?.focus()
    else setSelected(p.step || PIPELINE_ROW)
  }
  const errorAt = (field: string) => errors.find((e) => !e.step && e.field === field)?.message
  const step = spec?.steps.find((s) => s.id === selected)

  const change = (next: Spec) => {
    setSaved(false)
    text.change(next)
  }
  const yamlButton = (
    <Button
      aria-expanded={yamlOpen}
      onClick={() => {
        storeYaml(!yamlOpen)
        setYamlOpen(!yamlOpen)
      }}
    >
      {yamlOpen ? 'Hide YAML' : 'Show YAML'}
    </Button>
  )
  const yamlPane = yamlOpen && (
    <Card className="pipeline-yaml">
      <CardHeader title="YAML" help="pipeline.yaml" note={text.checking ? 'Checking...' : errors.length ? problemsText(errors.length) : 'Valid'} />
      <TextEditor
        label="Pipeline YAML"
        value={yaml}
        readOnly={creating}
        onChange={(v) => {
          setSaved(false)
          text.type(v)
        }}
        errors={errors}
        selected={step?.id ?? null}
        ranges={text.ranges}
        onCursorStep={(id) => spec?.steps.some((s) => s.id === id) && setSelected(id)}
        describedBy={errors.length > 0 ? 'yaml-errors' : undefined}
      />
      {errors.length > 0 && (
        <ul className="yaml-errors" id="yaml-errors" role="alert">
          {errors.map((e, i) => (
            <li key={i}>
              {e.line > 0 ? <strong>Line {e.line}:</strong> : null} {e.message}
            </li>
          ))}
        </ul>
      )}
    </Card>
  )

  return (
    <div className="page-wide">
      <PageTitle title={pipeline ? pipeline.name : 'New pipeline'} help={pipeline ? 'pipeline.copies' : undefined}>
        {saved && !dirty && <span className="text-green" role="status">Saved</span>}
        {problems.length > 0 && (
          <Button variant="danger-text" onClick={showProblem}>
            Fix {problemsText(problems.length)} to save.
          </Button>
        )}
        {!phone && yamlButton}
        {pipeline && (
          <LinkButton variant="text" to={`/pipelines/new?from=${pipeline.id}`}>
            Copy
          </LinkButton>
        )}
        {pipeline && <Button variant="danger-text" onClick={() => setRemove(true)}>Delete</Button>}
        <Button
          variant="primary"
          busy={save.isPending}
          disabled={creating || problems.length > 0 || text.checking || locked === CANNOT_READ || (!!pipeline && !dirty)}
          onClick={() => {
            setSaved(false)
            save.mutate()
          }}
        >
          {pipeline ? 'Save pipeline' : 'Create pipeline'}
        </Button>
      </PageTitle>

      {save.isError && !(save.error instanceof SaveStopped) &&
        (conflict ? (
          <Notice tone="warning" title="Someone changed this pipeline" role="alert">
            Reload the page to see the newer version, then apply your edit again.
          </Notice>
        ) : (
          <Notice tone="error" role="alert">{errorText(save.error)}</Notice>
        ))}
      {text.unsent && (
        <Notice tone="warning" title="Not written to the YAML yet." role="alert">
          {text.unsent}{' '}
          <Button small onClick={text.retry}>
            Try again
          </Button>
        </Notice>
      )}
      {text.unchecked && (
        <Notice tone="warning" title="The YAML is not checked yet." role="alert">
          {text.unchecked}{' '}
          <Button small onClick={text.checkAgain}>
            Try again
          </Button>
        </Notice>
      )}
      {locked && (
        <Notice tone="warning" role="alert">
          {locked}
          {text.pending && ' Your last change in the form is written then.'}
        </Notice>
      )}
      {text.note && (
        <Notice tone="warning" role="alert">
          {text.note}
        </Notice>
      )}

      {spec ? (
        <StepEditor
          spec={spec}
          onChange={change}
          selected={selected}
          onSelect={setSelected}
          project={null}
          profiles={profiles}
          harnesses={harnesses}
          blocked={NONE}
          errors={errors}
          warnings={text.warnings}
          readOnly={locked !== '' || creating}
          onUnfinished={setUnfinished}
          pipelineSettings={
            <>
              <Field label="Name" htmlFor="pipeline-name" error={errorAt('name')}>
                <input id="pipeline-name" autoComplete="off" value={spec.name} onChange={(e) => change({ ...spec, name: e.target.value })} />
              </Field>
              <Field label="What it does" help="pipeline.description" htmlFor="pipeline-description" error={errorAt('description')}>
                <input id="pipeline-description" autoComplete="off" value={spec.description} onChange={(e) => change({ ...spec, description: e.target.value })} />
              </Field>
              <Field label="If a worker disappears" help="pipeline.lost" htmlFor="pipeline-lost" error={errorAt('on_node_lost')}>
                <select id="pipeline-lost" value={spec.on_node_lost} onChange={(e) => change({ ...spec, on_node_lost: e.target.value as NodeLostPolicy | '' })}>
                  <option value="">The project's choice</option>
                  {spec.on_node_lost && !(spec.on_node_lost in POLICY_LABEL) && <option value={spec.on_node_lost}>{spec.on_node_lost}</option>}
                  {(Object.keys(POLICY_LABEL) as NodeLostPolicy[]).map((k) => (
                    <option key={k} value={k}>
                      {POLICY_LABEL[k]}
                    </option>
                  ))}
                </select>
              </Field>
            </>
          }
          side={
            phone ? (
              <>
                <div>{yamlButton}</div>
                {yamlPane}
              </>
            ) : (
              yamlPane || undefined
            )
          }
        />
      ) : (
        // the first text of a new pipeline, for a moment; without a connection there is only the text
        (text.unchecked && yamlPane) || <Loading label="Reading the steps..." />
      )}

      {remove && (
        <ConfirmDialog
          title={`Delete ${pipeline?.name}?`}
          body="Tasks that already started keep their own copy. A pipeline that is a project's default cannot be deleted."
          confirmLabel="Delete pipeline"
          busy={del.isPending}
          error={del.error}
          onClose={() => setRemove(false)}
          onConfirm={() => del.mutate()}
        />
      )}
    </div>
  )
}
const NONE: StepIssue[] = []

/** The saved text of a pipeline under the first free name; its comments and its description stay. Nothing is stored. */
async function readCopy(id: number): Promise<StartText> {
  const [p, all] = await Promise.all([api.get<Pipeline>(`/api/pipelines/${id}`), api.get<Pipeline[]>('/api/pipelines')])
  const name = copyName(p.name, all.map((x) => x.name))
  try {
    return await editPipeline(p.yaml, { ...p.spec, name })
  } catch (e) {
    if (!isCannotEdit(e)) throw e
    // a text the server cannot rewrite: only the line of the name changes, and the editor reads it like a typed one
    return { yaml: p.yaml.replace(/^name:.*$/m, () => `name: ${JSON.stringify(name)}`), spec: null, warnings: [] }
  }
}

/** `/pipelines/new?from=<id>` */
function CopyEditor({ from }: { from: number }) {
  // read once: the text in the editor is the person's from then on
  const q = useQuery({ queryKey: ['pipeline-copy', from], queryFn: () => readCopy(from), staleTime: Infinity, gcTime: 0 })
  if (q.isPending) return <Loading label="Copying the pipeline..." />
  // a later read that fails does not take the editor away, with what was typed in it
  if (!q.data) return q.error instanceof ApiError && q.error.status === 404 ? <Missing /> : <ErrorState error={q.error} onRetry={() => void q.refetch()} />
  return <Editor pipeline={null} copy={q.data} />
}

const Missing = () => <Empty title="This pipeline does not exist" action={<LinkButton to="/pipelines">All pipelines</LinkButton>} />

export function PipelinePage() {
  const raw = useParams().id
  const from = Number(useSearchParams()[0].get('from'))
  const isNew = raw === 'new'
  const id = Number(raw)
  const q = usePipeline(isNew ? 0 : id, !isNew)
  if (isNew) return from > 0 ? <CopyEditor key={`copy-${from}`} from={from} /> : <Editor key="new" pipeline={null} />
  if (!Number.isFinite(id)) return <Missing />
  if (q.isPending) return <Loading label="Loading the pipeline..." />
  if (!q.data) {
    if (q.error instanceof ApiError && q.error.status === 404) return <Missing />
    return <ErrorState error={q.error} onRetry={() => void q.refetch()} />
  }
  return <Editor key={`${q.data.id}`} pipeline={q.data} />
}
