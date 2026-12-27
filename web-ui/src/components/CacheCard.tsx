import { errorText } from '../api/client'
import { useClearCache, useProjectCache } from '../api/hooks'
import type { CacheWorker } from '../api/types'
import { Async, Button, Card, CardHeader } from '../ui'
import { diskSize } from '../lib/format'

/** What one worker keeps for the project, in small text: the copy of the repository and the folders of failed steps. */
function size(w: CacheWorker): string {
  if (w.bytes === 0) return diskSize(0)
  if (w.step_bytes === 0) return `${diskSize(w.bytes)}, repository copy`
  if (w.mirror_bytes === 0) return `${diskSize(w.bytes)}, kept step folders`
  return `${diskSize(w.bytes)} (repository copy ${diskSize(w.mirror_bytes)}, kept step folders ${diskSize(w.step_bytes)})`
}

/** Project, Settings: how much this project takes on each worker, and a way to clear it from here. */
export function CacheCard({ projectId }: { projectId: number }) {
  const q = useProjectCache(projectId)
  const clear = useClearCache(projectId)
  return (
    <Card>
      <CardHeader title="Cache" help="project.cache" />
      <div className="card-body stack">
        <Async query={q} loading="Loading the cache...">
          {(data) => {
            const rows = data.workers
            const canClear = rows.filter((w) => w.bytes > 0 && !w.pending && !w.update_required)
            if (rows.length === 0) return <p className="muted">Nothing is kept for this project.</p>
            return (
              <>
                <ul className="repo-list cache-list">
                  {rows.map((w) => (
                    <li key={w.worker_id} className="repo-item">
                      <div className="repo-item-head">
                        <div>
                          <span className="strong">{w.name}</span>
                          {w.update_required ? (
                            <span className="sub">Update this worker to see its cache</span>
                          ) : (
                            <span className="sub">{size(w)}</span>
                          )}
                        </div>
                        {w.pending ? (
                          <span className="muted" role="status">
                            {w.online ? 'Clearing…' : 'Will clear when the worker is online'}
                          </span>
                        ) : (
                          !w.update_required &&
                          w.bytes > 0 && (
                            <Button small aria-label={`Clear the cache on ${w.name}`} busy={clear.isPending && clear.variables === w.worker_id} onClick={() => clear.mutate(w.worker_id)}>
                              Clear
                            </Button>
                          )
                        )}
                      </div>
                    </li>
                  ))}
                </ul>
                {(canClear.length >= 2 || clear.isError) && (
                  <div className="row-end">
                    {clear.isError && (
                      <span className="text-red" role="alert">
                        {errorText(clear.error)}
                      </span>
                    )}
                    {canClear.length >= 2 && (
                      <Button busy={clear.isPending && clear.variables === null} onClick={() => clear.mutate(null)}>
                        Clear all
                      </Button>
                    )}
                  </div>
                )}
              </>
            )
          }}
        </Async>
      </div>
    </Card>
  )
}
