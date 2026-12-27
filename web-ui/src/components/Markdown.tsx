import { lazy, Suspense } from 'react'

const Rendered = lazy(() => import('./MarkdownView'))

/**
 * Agent text as formatted markdown. The renderer (react-markdown + remark-gfm) is loaded on first use.
 * No raw HTML, links are safe, images only from this task's artifacts. Until the renderer arrives the
 * plain text is shown, so nothing jumps.
 */
export function Markdown({ text, children, className = '' }: { text?: string; children?: string; className?: string }) {
  const src = text ?? children ?? ''
  if (!src.trim()) return null
  return (
    <Suspense fallback={<div className={`md md-plain ${className}`}>{src}</div>}>
      <Rendered text={src} className={className} />
    </Suspense>
  )
}
