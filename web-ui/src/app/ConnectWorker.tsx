import { createContext, useContext, useState, type ReactNode } from 'react'
import { ConnectWorkerDialog } from '../components/ConnectWorkerDialog'

const Ctx = createContext<() => void>(() => {})
export const useConnectWorker = () => useContext(Ctx)

export function ConnectWorkerProvider({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState(false)
  return (
    <Ctx.Provider value={() => setOpen(true)}>
      {children}
      {open && <ConnectWorkerDialog onClose={() => setOpen(false)} />}
    </Ctx.Provider>
  )
}
