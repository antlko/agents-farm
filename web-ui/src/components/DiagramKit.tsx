// Building blocks of the diagrams in the FAQ: inline SVG, no library. Colours come from styles/diagrams.css (tokens only).
import { createContext, useContext, useId, type ReactNode } from 'react'
import '../styles/diagrams.css'

export interface DiagramProps {
  /** the takeaway, one line above the picture */
  headline: string
  /** the accessible name */
  title: string
  /** the accessible description: what the picture says, in words */
  desc: string
  width: number
  height: number
  /** a small grey line below */
  caption?: string
  children: ReactNode
}

/** An arrow head is drawn by the marker of the diagram; the arrows refer to it through this id. */
export const MarkerId = (id: string, amber?: boolean) => `${id}-${amber ? 'amber' : 'grey'}`

const Ctx = createContext('')

export function Diagram({ headline, title, desc, width, height, caption, children }: DiagramProps) {
  const id = useId().replace(/[^A-Za-z0-9_-]/g, '')
  return (
    <figure className="dg">
      <p className="dg-head">{headline}</p>
      <div className="dg-scroll">
        <svg
          className="dg-svg"
          role="img"
          aria-labelledby={`${id}-t ${id}-d`}
          viewBox={`0 0 ${width} ${height}`}
          // fits the card, but never so small that the text gets hard to read: then it scrolls sideways
          style={{ width: '100%', maxWidth: width, minWidth: Math.round(width * 0.78), height: 'auto' }}
        >
          <title id={`${id}-t`}>{title}</title>
          <desc id={`${id}-d`}>{desc}</desc>
          <defs>
            {(['grey', 'amber'] as const).map((c) => (
              <marker key={c} id={MarkerId(id, c === 'amber')} viewBox="0 0 10 10" refX="9" refY="5" markerWidth="8" markerHeight="8" orient="auto">
                <path d="M1 1 L9 5 L1 9" className={`dg-head-${c}`} />
              </marker>
            ))}
          </defs>
          <Ctx.Provider value={id}>{children}</Ctx.Provider>
        </svg>
      </div>
      {caption && <figcaption className="dg-caption">{caption}</figcaption>}
    </figure>
  )
}

/** A white rounded box with a bold title and a small grey line. `hl` is the one highlighted box, `amber` is "we call you". */
export function Box({
  x,
  y,
  w,
  h,
  title,
  sub,
  hl,
  amber,
  dashed,
}: {
  x: number
  y: number
  w: number
  h: number
  title: string
  sub?: string
  hl?: boolean
  amber?: boolean
  dashed?: boolean
}) {
  const cls = ['dg-box', hl && 'dg-hl', amber && 'dg-amber', dashed && 'dg-dashed'].filter(Boolean).join(' ')
  const cx = x + w / 2
  return (
    <g>
      <rect className={cls} x={x} y={y} width={w} height={h} rx={8} />
      <text className="dg-title" x={cx} y={sub ? y + h / 2 - 3 : y + h / 2 + 5} textAnchor="middle">
        {title}
      </text>
      {sub && (
        <text className="dg-sub" x={cx} y={y + h / 2 + 14} textAnchor="middle">
          {sub}
        </text>
      )}
    </g>
  )
}

/** A group frame with a small title in its corner. */
export function Frame({ x, y, w, h, label, dashed }: { x: number; y: number; w: number; h: number; label: string; dashed?: boolean }) {
  return (
    <g>
      <rect className={`dg-frame${dashed ? ' dg-dashed' : ''}`} x={x} y={y} width={w} height={h} rx={12} />
      <text className="dg-frame-label" x={x + 14} y={y + 20}>
        {label}
      </text>
    </g>
  )
}

/** A thin orthogonal arrow along the points, with an optional small label. */
export function Arrow({
  pts,
  label,
  at,
  anchor = 'middle',
  amber,
  noHead,
}: {
  pts: [number, number][]
  label?: string
  /** where the label goes */
  at?: [number, number]
  anchor?: 'start' | 'middle' | 'end'
  amber?: boolean
  noHead?: boolean
}) {
  const id = useContext(Ctx)
  return (
    <g>
      <polyline
        className={`dg-arrow${amber ? ' dg-amber-line' : ''}`}
        points={pts.map((p) => p.join(',')).join(' ')}
        markerEnd={noHead ? undefined : `url(#${MarkerId(id, amber)})`}
      />
      {label && at && (
        <text className={`dg-label${amber ? ' dg-amber-text' : ''}`} x={at[0]} y={at[1]} textAnchor={anchor}>
          {label}
        </text>
      )}
    </g>
  )
}

/** A loose small grey text. */
export function Note({ x, y, text, anchor = 'start', strong }: { x: number; y: number; text: string; anchor?: 'start' | 'middle' | 'end'; strong?: boolean }) {
  return (
    <text className={strong ? 'dg-title' : 'dg-label'} x={x} y={y} textAnchor={anchor}>
      {text}
    </text>
  )
}

/** A dashed vertical line under a name, for the diagrams that go over time. */
export function Lifeline({ x, y1, y2 }: { x: number; y1: number; y2: number }) {
  return <line className="dg-life" x1={x} y1={y1} x2={x} y2={y2} />
}

/** A small circle with a number. */
export function Num({ x, y, n }: { x: number; y: number; n: number }) {
  return (
    <g>
      <circle className="dg-num" cx={x} cy={y} r={11} />
      <text className="dg-num-text" x={x} y={y + 4} textAnchor="middle">
        {n}
      </text>
    </g>
  )
}
