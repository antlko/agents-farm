import { useEffect, useMemo, useRef, useState, type SyntheticEvent } from 'react'
import type { StepRange } from '../api/types'
import { tokenize as tokenizeYaml, type Token } from '../lib/yamlTokens'

/** Line height in px; the CSS uses the same number (styles/yaml.css). */
export const LINE_HEIGHT = 20
const PAD_TOP = 8

/** "Line 4" or "Lines 4 to 9" for the live region. */
export function rangeText(r: Pick<StepRange, 'start' | 'end'>): string {
  return r.start === r.end ? `Line ${r.start}` : `Lines ${r.start} to ${r.end}`
}

/** The step whose lines hold `line`, or null when the cursor is outside every step. */
export function stepAtLine(ranges: StepRange[], line: number): StepRange | null {
  return ranges.find((r) => line >= r.start && line <= r.end) ?? null
}

const NO_RANGES: StepRange[] = []

export interface TextEditorProps {
  value: string
  onChange: (v: string) => void
  /** the name of the field for a screen reader, for example "Pipeline YAML" */
  label: string
  /** colours the text, one list of tokens per line; YAML when it is left out. `tokenizeMd` is for the file of an agent */
  tokenize?: (src: string) => Token[][]
  /** lines with a problem get a red number (line 0 marks nothing); the messages are the page's to show */
  errors?: { line: number }[]
  /** a file that is only shown: it can be selected and copied, not changed */
  readOnly?: boolean
  /** the parts of the text a page can choose (the steps of a pipeline) and the id of the chosen one, which gets a soft band */
  ranges?: StepRange[]
  selected?: string | null
  /** the cursor is in this part */
  onCursorStep?: (id: string) => void
  /** the id of an element that says more, such as the list of errors */
  describedBy?: string
  /** long lines break instead of running out of view: for texts that are mostly prose. Not together with `ranges` */
  wrap?: boolean
}

function Coloured({ line }: { line: Token[] }) {
  return line.map((t, j) => (
    <span key={j} className={`y-${t.kind}`}>
      {t.text}
    </span>
  ))
}

/**
 * The same editor with lines that break. The coloured copy gives the height and holds the line numbers, the textarea
 * covers it exactly, and the box around both scrolls; so both always break their lines at the same width.
 */
function WrappingEditor({ value, onChange, label, tokenize = tokenizeYaml, errors = [], readOnly = false, describedBy }: TextEditorProps) {
  const tokens = useMemo(() => tokenize(value), [tokenize, value])
  const bad = new Set(errors.map((e) => e.line))
  return (
    <div className="yaml yaml-wrap">
      <div className="yaml-wrap-in">
        <pre className="yaml-pre" aria-hidden="true">
          {tokens.map((line, i) => (
            <span key={i} className="yaml-line">
              <span className={`yaml-no${bad.has(i + 1) ? ' yaml-bad' : ''}`}>{i + 1}</span>
              <Coloured line={line} />
              {'\n'}
            </span>
          ))}
        </pre>
        <textarea
          className="yaml-text"
          aria-label={label}
          aria-invalid={bad.size > 0 || undefined}
          aria-describedby={describedBy}
          readOnly={readOnly}
          spellCheck={false}
          value={value}
          onChange={(e) => onChange(e.target.value)}
        />
      </div>
    </div>
  )
}

export function TextEditor(props: TextEditorProps) {
  return props.wrap ? <WrappingEditor {...props} /> : <ScrollingEditor {...props} />
}

/**
 * A coloured text with line numbers: the YAML of a pipeline, the file of an agent. A real textarea with transparent text
 * lies over a `<pre aria-hidden>` that holds the coloured copy, so undo, find and screen readers work as in any textarea.
 */
function ScrollingEditor({ value, onChange, label, tokenize = tokenizeYaml, errors = [], readOnly = false, ranges = NO_RANGES, selected = null, onCursorStep, describedBy }: TextEditorProps) {
  const ta = useRef<HTMLTextAreaElement>(null)
  const layer = useRef<HTMLDivElement>(null)
  const gutter = useRef<HTMLDivElement>(null)
  const tokens = useMemo(() => tokenize(value), [tokenize, value])
  const lines = tokens.length
  const bad = new Set(errors.map((e) => e.line))
  const range = ranges.find((r) => r.id === selected) ?? null
  const [said, setSaid] = useState('')
  const rangeRef = useRef(range)
  rangeRef.current = range

  function follow() {
    const t = ta.current
    if (!t) return
    if (layer.current) layer.current.style.transform = `translate(${-t.scrollLeft}px, ${-t.scrollTop}px)`
    if (gutter.current) gutter.current.style.transform = `translateY(${-t.scrollTop}px)`
  }

  // a part was chosen: bring its lines into view without moving the focus, and say where they are
  useEffect(() => {
    const r = rangeRef.current
    if (!r) {
      setSaid('')
      return
    }
    setSaid(rangeText(r))
    const t = ta.current
    if (!t) return
    const top = (r.start - 1) * LINE_HEIGHT
    const bottom = r.end * LINE_HEIGHT + PAD_TOP * 2
    if (top < t.scrollTop) t.scrollTop = Math.max(0, top - LINE_HEIGHT)
    else if (bottom > t.scrollTop + t.clientHeight) t.scrollTop = Math.max(0, Math.min(top - LINE_HEIGHT, bottom - t.clientHeight))
    follow()
    // only a different part is announced and scrolled to, not every shift of its lines while typing
  }, [selected, range !== null])

  function cursor(e: SyntheticEvent<HTMLTextAreaElement>) {
    if (!onCursorStep) return
    const at = e.currentTarget.selectionStart ?? 0
    const line = e.currentTarget.value.slice(0, at).split('\n').length
    const r = stepAtLine(ranges, line)
    if (r && r.id !== selected) onCursorStep(r.id)
  }

  return (
    <div className="yaml">
      <div className="yaml-gutter" aria-hidden="true">
        <div ref={gutter}>
          {Array.from({ length: lines }, (_, i) => (
            <div key={i} className={bad.has(i + 1) ? 'yaml-bad' : ''}>
              {i + 1}
            </div>
          ))}
        </div>
      </div>
      <div className="yaml-area">
        <div className="yaml-clip" aria-hidden="true">
          <div className="yaml-layer" ref={layer}>
            {range && <div className="yaml-band" data-testid="yaml-band" style={{ top: PAD_TOP + (range.start - 1) * LINE_HEIGHT, height: (range.end - range.start + 1) * LINE_HEIGHT }} />}
            <pre className="yaml-pre">
              {tokens.map((line, i) => (
                <span key={i} className="yaml-line">
                  <Coloured line={line} />
                  {'\n'}
                </span>
              ))}
            </pre>
          </div>
        </div>
        <textarea
          ref={ta}
          className="yaml-text"
          aria-label={label}
          aria-invalid={bad.size > 0 || undefined}
          aria-describedby={describedBy}
          readOnly={readOnly}
          spellCheck={false}
          wrap="off"
          value={value}
          onChange={(e) => onChange(e.target.value)}
          onScroll={follow}
          onKeyUp={cursor}
          onClick={cursor}
          onSelect={cursor}
        />
      </div>
      <p className="visually-hidden" role="status" aria-live="polite">
        {said}
      </p>
    </div>
  )
}
