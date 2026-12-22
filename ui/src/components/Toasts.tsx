// SPDX-License-Identifier: MIT
//
// Toasts, as in Gatehouse: success only (errors stay inline by the control that caused
// them). Bottom-left, newest at the bottom, at most three, each for six seconds (paused
// while hovered or focused), in a polite live region. Built here rather than with sonner,
// which injects its own <style> elements (a strict CSP only lets nonced ones in).
import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { Check, X } from 'lucide-react'
import { cn } from '@/lib/cn'

interface ToastItem {
  id: number
  text: ReactNode
}

const Ctx = createContext<(text: ReactNode) => void>(() => {})

/** const toast = useToast(); toast('Saved.') */
export const useToast = () => useContext(Ctx)

export const toastLimit = 3
export const toastMillis = 6000

export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<ToastItem[]>([])
  const next = useRef(1)
  const dismiss = useCallback((id: number) => setItems((xs) => xs.filter((x) => x.id !== id)), [])
  const show = useCallback((text: ReactNode) => {
    const id = next.current++
    setItems((xs) => [...xs, { id, text }].slice(-toastLimit))
  }, [])
  return (
    <Ctx.Provider value={show}>
      {children}
      <section
        className="pointer-events-none fixed start-4 end-4 bottom-4 z-[60] flex flex-col gap-2 md:end-auto md:start-6 md:bottom-6 md:w-[min(32.5rem,calc(100vw-3rem))]"
        aria-live="polite"
        aria-label="Notifications"
      >
        {items.map((x) => (
          <Toast key={x.id} item={x} dismiss={dismiss} />
        ))}
      </section>
    </Ctx.Provider>
  )
}

function Toast({ item, dismiss }: { item: ToastItem; dismiss: (id: number) => void }) {
  const [paused, setPaused] = useState(false)
  useEffect(() => {
    if (paused) return
    const h = window.setTimeout(() => dismiss(item.id), toastMillis)
    return () => window.clearTimeout(h)
  }, [paused, item.id, dismiss])
  return (
    <div
      className={cn(
        'pointer-events-auto flex items-center gap-2.5 rounded-xl bg-inverse py-2.5 ps-3.5 pe-2 text-sm text-inverse-foreground shadow-dialog',
        'animate-in duration-200 fade-in-0 slide-in-from-bottom-2 motion-reduce:animate-none',
      )}
      role="status"
      onMouseEnter={() => setPaused(true)}
      onMouseLeave={() => setPaused(false)}
      onFocus={() => setPaused(true)}
      onBlur={() => setPaused(false)}
    >
      <Check className="size-4 shrink-0 text-inverse-link" aria-hidden="true" />
      <span className="min-w-0 flex-1">{item.text}</span>
      <button
        type="button"
        className="inline-flex size-8 shrink-0 items-center justify-center rounded-md text-inverse-foreground/80 transition-colors outline-none hover:bg-inverse-foreground/15 hover:text-inverse-foreground focus-visible:ring-2 focus-visible:ring-inverse-link"
        aria-label="Dismiss"
        onClick={() => dismiss(item.id)}
      >
        <X className="size-3.5" aria-hidden="true" />
      </button>
    </div>
  )
}
