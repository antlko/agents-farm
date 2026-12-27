import { useMemo, useState } from 'react'
import { Button } from '../ui'
import { foldSame, lineDiff } from '../lib/diff'

const FOLD_LINES = 24

/** What changes between two texts, line by line: "-" goes away, "+" is new. In a long one equal lines far from a change are left out; a change never is. */
export function LineDiff({ before, after }: { before: string; after: string }) {
  const rows = useMemo(() => lineDiff(before, after), [before, after])
  const folded = useMemo(() => foldSame(rows), [rows])
  const [all, setAll] = useState(false)
  const long = rows.length > FOLD_LINES && folded.length < rows.length
  return (
    <div className="suggest-text">
      <pre className="suggest-pre line-diff" aria-label="Changes to the current text" tabIndex={0}>
        {(all || !long ? rows : folded).map((r, i) =>
          r.kind === 'gap' ? (
            <span key={i} className="ld ld-gap">
              {`... ${r.skipped} equal lines\n`}
            </span>
          ) : (
            <span key={i} className={`ld ld-${r.kind}`}>
              {r.kind === 'add' ? '+ ' : r.kind === 'del' ? '- ' : '  '}
              {r.text}
              {'\n'}
            </span>
          ),
        )}
      </pre>
      {long && (
        <Button small variant="text" aria-expanded={all} onClick={() => setAll(!all)}>
          {all ? 'Show only the changes' : `Show all ${rows.length} lines`}
        </Button>
      )}
    </div>
  )
}
