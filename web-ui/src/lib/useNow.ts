import { useEffect, useState } from 'react'

/** A Date that refreshes every `ms`, so relative times stay current. */
export function useNow(ms = 30_000): Date {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    setNow(new Date()) // the old value may be a whole slow interval old
    const t = setInterval(() => setNow(new Date()), ms)
    return () => clearInterval(t)
  }, [ms])
  return now
}
