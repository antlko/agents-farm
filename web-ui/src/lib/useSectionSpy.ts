import { useEffect, useState } from 'react'

/** How far below the top of the window a heading may be and still count as the one being read. */
const READING_LINE = 120

function readingLine(viewHeight: number): number {
  return Math.min(READING_LINE, viewHeight / 4)
}

/**
 * How far the reading line moves down near the end of a page, so that short last sections, which can never reach its
 * usual place, are marked one after another. Nothing at the top of the page, the whole window at its bottom.
 */
export function lineShift(viewHeight: number, scrolled: number, left: number): number {
  return Math.max(0, Math.min(scrolled, viewHeight - readingLine(viewHeight) - left))
}

/**
 * The section being read: the last one whose heading has passed the reading line. A section the address points to
 * keeps the mark while its heading is above that line, or visible at the end of a page that cannot scroll further.
 */
export function sectionAt(tops: { id: string; top: number }[], target: string, viewHeight: number, atEnd: boolean, lower = 0): string {
  const line = readingLine(viewHeight) + lower
  const linked = tops.find((h) => h.id === target)
  if (linked && linked.top >= 0 && linked.top <= (atEnd ? viewHeight : line)) return linked.id
  if (atEnd) return tops[tops.length - 1]?.id ?? ''
  let at = tops[0]?.id ?? ''
  for (const h of tops) {
    if (h.top > line) break
    at = h.id
  }
  return at
}

/** Follows the scrolling of the page. `ids` are the ids of the headings in page order; `target` is the one in the address. */
export function useSectionSpy(ids: string[], target: string): string {
  const [current, setCurrent] = useState(target)
  const all = ids.join(' ')
  useEffect(() => {
    const list = all ? all.split(' ') : []
    let frame = 0
    const read = () => {
      frame = 0
      const tops = list.flatMap((id) => {
        const el = document.getElementById(id)
        return el ? [{ id, top: el.getBoundingClientRect().top }] : []
      })
      const page = document.documentElement
      const atEnd = page.scrollHeight > window.innerHeight && window.scrollY + window.innerHeight >= page.scrollHeight - 2
      const left = page.scrollHeight - window.scrollY - window.innerHeight
      setCurrent(sectionAt(tops, target, window.innerHeight, atEnd, lineShift(window.innerHeight, window.scrollY, left)))
    }
    const later = () => {
      frame ||= requestAnimationFrame(read)
    }
    later()
    window.addEventListener('scroll', later, { passive: true })
    window.addEventListener('resize', later)
    return () => {
      cancelAnimationFrame(frame)
      window.removeEventListener('scroll', later)
      window.removeEventListener('resize', later)
    }
  }, [all, target])
  return current
}
