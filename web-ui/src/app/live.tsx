import { useEffect, useState } from 'react'
import { useQueryClient, type QueryClient } from '@tanstack/react-query'
import { emitLog, LiveConnection, type LiveStatus } from '../api/events'
import { keys } from '../api/hooks'
import type { SseEventName, SseEvents } from '../api/types'
import { clockTime } from '../lib/format'

/** An SSE event is only a hint: invalidate what it names and let queries refetch. */
export function applyHint<K extends SseEventName>(qc: QueryClient, name: K, data: SseEvents[K]): void {
  const inv = (queryKey: readonly unknown[]) => void qc.invalidateQueries({ queryKey })
  switch (name) {
    case 'task': {
      const id = (data as SseEvents['task']).id
      inv(keys.task(id))
      inv(keys.diff(id))
      inv(keys.prText(id))
      inv(['tasks'])
      inv(keys.overview)
      inv(keys.workers)
      break
    }
    case 'worker': {
      const id = (data as SseEvents['worker']).id
      inv(keys.worker(id))
      inv(keys.workers)
      inv(keys.overview)
      inv(['cache']) // a worker's report of what it keeps
      inv(keys.storage(id)) // and of what its disk holds
      inv(['services']) // a worker's services change what projects can switch on
      break
    }
    case 'llm_node': {
      const id = (data as SseEvents['llm_node']).id
      inv(keys.llmNode(id))
      inv(keys.llmNodes)
      break
    }
    case 'project': {
      // memory, the project's agents and skills, suggestions and functions change with the project (round 2)
      const id = (data as SseEvents['project']).id
      inv(keys.project(id))
      inv(keys.projects)
      inv(['memory', id])
      inv(keys.agents(id))
      inv(['agents', 'farm']) // `changed_in` names the projects
      inv(['prompt-preview'])
      inv(['skill', id])
      inv(keys.proposals(id))
      inv(keys.actions(id))
      inv(keys.cache(id))
      inv(['services'])
      break
    }
    case 'pipeline': {
      // farm-wide agents, shared texts and applied farm files come with the `pipeline` hint too (id 0 = no single
      // pipeline), and they change what every project sees
      const id = (data as SseEvents['pipeline']).id
      inv(id ? keys.pipeline(id) : ['pipeline'])
      inv(keys.pipelines)
      inv(['agents'])
      inv(['prompt-preview'])
      inv(['preview'])
      inv(keys.texts)
      inv(keys.overview)
      break
    }
    case 'log':
      emitLog(data as SseEvents['log'])
      break
  }
}

/** Opens the event stream while signed in. Returns the banner text when the link has been down for over 5 s. */
export function useLive(enabled: boolean): string | null {
  const qc = useQueryClient()
  const [status, setStatus] = useState<LiveStatus>({ connected: true, asOf: null })
  useEffect(() => {
    if (!enabled) return
    const conn = new LiveConnection('/api/events', {
      onEvent: (name, data) => applyHint(qc, name, data),
      onReconnect: () => void qc.invalidateQueries(),
      onStatus: setStatus,
    })
    conn.start()
    return () => conn.stop()
  }, [enabled, qc])
  if (status.connected || !status.asOf) return null
  return `Connection lost. This page is as of ${clockTime(status.asOf)}.`
}
