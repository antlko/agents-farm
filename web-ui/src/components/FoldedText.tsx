import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
import { Button } from '../ui'

/**
 * A long text, cut to `lines` lines with a button that opens the rest. The button is there only when the text really is
 * cut, which is measured again when the width changes (a window resize, a phone turned around).
 */
export function FoldedText({ text, lines = 8 }: { text: string; lines?: number }) {
  const ref = useRef<HTMLDivElement>(null)
  const [open, setOpen] = useState(false)
  const [cut, setCut] = useState(false)
  const id = useId()

  const measure = useCallback(() => {
    const el = ref.current
    // an opened text stays as it is, so the button to close it does not vanish under the finger
    if (!el || open) return
    setCut(el.scrollHeight > el.clientHeight + 1)
  }, [open])
  useLayoutEffect(measure, [measure, text, lines])
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const ro = new ResizeObserver(() => measure())
    ro.observe(el)
    window.addEventListener('resize', measure)
    return () => {
      ro.disconnect()
      window.removeEventListener('resize', measure)
    }
  }, [measure])

  return (
    <>
      <div id={id} ref={ref} className={`folded${open ? ' is-open' : ''}`} style={{ ['--fold-lines' as string]: lines }}>
        {text}
      </div>
      {(cut || open) && (
        <Button small variant="text" className="fold-toggle" aria-expanded={open} aria-controls={id} onClick={() => setOpen(!open)}>
          {open ? 'Show less' : 'Show more'}
        </Button>
      )}
    </>
  )
}
