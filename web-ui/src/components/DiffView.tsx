import { useState } from 'react'
import { ChevronDown, ChevronRight } from 'lucide-react'
import { ApiError } from '../api/client'
import { useDiff } from '../api/hooks'
import type { DiffFile } from '../api/types'
import { Empty, ErrorState, Loading, Notice } from '../ui'
import { fileLabel, parsePatch, splitFiles, totals } from '../lib/diff'

function FileDiff({ file, open, onToggle }: { file: DiffFile; open: boolean; onToggle: () => void }) {
  const lines = open && !file.binary ? parsePatch(file.patch) : []
  return (
    <div className="diff-file">
      <button type="button" className="diff-file-head" aria-expanded={open} onClick={onToggle}>
        {open ? <ChevronDown size={16} aria-hidden="true" /> : <ChevronRight size={16} aria-hidden="true" />}
        <span className="diff-path">{fileLabel(file)}</span>
        <span className="diff-status">{file.status}</span>
        <span className="diff-counts">
          {file.additions > 0 && <span className="add">+{file.additions}</span>}
          {file.deletions > 0 && <span className="del">{'\u2212'}{file.deletions}</span>}
        </span>
      </button>
      {open && (
        <div className="diff-body">
          {file.binary ? (
            <p className="diff-note">Binary file, not shown.</p>
          ) : lines.length === 0 ? (
            <p className="diff-note">No textual changes.</p>
          ) : (
            <table className="diff-table">
              <tbody>
                {lines.map((l, i) => (
                  <tr key={i} className={`dl dl-${l.kind}`}>
                    <td className="dn" aria-hidden="true">{l.oldNo ?? ''}</td>
                    <td className="dn" aria-hidden="true">{l.newNo ?? ''}</td>
                    <td className="dm" aria-label={l.kind === 'add' ? 'added' : l.kind === 'del' ? 'removed' : undefined}>{l.kind === 'add' ? '+' : l.kind === 'del' ? '\u2212' : ''}</td>
                    <td className="dt">{l.text}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          {file.truncated && <p className="diff-note">This file is large. Only the first 500 KB is shown.</p>}
        </div>
      )}
    </div>
  )
}

export function FileList({ files, title }: { files: DiffFile[]; title: string }) {
  const [closed, setClosed] = useState<Set<string>>(() => new Set(files.length > 8 ? files.slice(1).map((f) => f.path) : []))
  if (files.length === 0) return null
  const t = totals(files)
  return (
    <section className="diff-section" aria-label={title}>
      <h3>
        {title} <span className="muted">({files.length})</span>
        <span className="diff-counts">
          <span className="add">+{t.additions}</span>
          <span className="del">{'\u2212'}{t.deletions}</span>
        </span>
      </h3>
      {files.map((f) => (
        <FileDiff
          key={f.path}
          file={f}
          open={!closed.has(f.path)}
          onToggle={() =>
            setClosed((s) => {
              const n = new Set(s)
              if (n.has(f.path)) n.delete(f.path)
              else n.add(f.path)
              return n
            })
          }
        />
      ))}
    </section>
  )
}

export function DiffView({ taskId, testsChanged }: { taskId: number; testsChanged: boolean }) {
  const q = useDiff(taskId)
  if (q.isPending) return <Loading label="Loading the changes..." />
  if (q.isError) {
    if (q.error instanceof ApiError && q.error.status === 404)
      return <Empty title="No changes to show yet">They appear when the agent finishes its first step.</Empty>
    return <ErrorState error={q.error} onRetry={() => void q.refetch()} />
  }
  const { code, tests } = splitFiles(q.data.files)
  if (q.data.files.length === 0) return <Empty title="No changes yet">The agent has not changed any files.</Empty>
  const all = totals(q.data.files)
  return (
    <div className="diff">
      <p className="diff-summary">
        {q.data.files.length} {q.data.files.length === 1 ? 'file' : 'files'} changed <span className="add">+{all.additions}</span> <span className="del">{'\u2212'}{all.deletions}</span>
      </p>
      {testsChanged && (
        <Notice tone="warning" title="Tests were changed">
          Passing checks may mean the tests were edited to pass. Look at the changed tests below.
        </Notice>
      )}
      <FileList files={code} title="Code" />
      <FileList files={tests} title="Tests changed" />
    </div>
  )
}
