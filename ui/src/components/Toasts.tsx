// SPDX-License-Identifier: MIT
import { createContext, useCallback, useContext, useState, type ReactNode } from 'react'
import { IconX } from './Icons'

interface Toast {
  id: number
  text: ReactNode
}
const Ctx = createContext<(t: ReactNode) => void>(() => {})
let n = 0

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<Toast[]>([])
  const push = useCallback((text: ReactNode) => {
    const id = ++n
    setToasts((t) => [...t, { id, text }])
    setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), 5000)
  }, [])
  return (
    <Ctx.Provider value={push}>
      {children}
      <div className="toasts" role="status" aria-live="polite">
        {toasts.map((t) => (
          <div key={t.id} className="toast">
            <span className="grow">{t.text}</span>
            <button
              className="btn btn-ghost btn-sm"
              style={{ color: 'inherit' }}
              aria-label="Dismiss"
              onClick={() => setToasts((x) => x.filter((y) => y.id !== t.id))}
            >
              <IconX />
            </button>
          </div>
        ))}
      </div>
    </Ctx.Provider>
  )
}

export const useToast = () => useContext(Ctx)
