import { useSyncExternalStore } from 'react'

/** Whether a media query holds now; `fallback` where the browser cannot tell (tests). */
export function useMedia(query: string, fallback = true): boolean {
  return useSyncExternalStore(
    (changed) => {
      const m = window.matchMedia?.(query)
      m?.addEventListener('change', changed)
      return () => m?.removeEventListener('change', changed)
    },
    () => window.matchMedia?.(query).matches ?? fallback,
  )
}
