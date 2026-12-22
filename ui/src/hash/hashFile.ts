// SPDX-License-Identifier: MIT
//
// Hash a file off the main thread. Uses one shared worker (worker.ts); where Workers are
// unavailable (tests, very old browsers) it falls back to hashing on the main thread with
// the same code.

import { handleHashRequest, type HashResponse } from './protocol'

let worker: Worker | null = null
let nextId = 1
const pending = new Map<number, { onProgress?: (d: number, t: number) => void; resolve: (h: string) => void; reject: (e: Error) => void }>()

function getWorker(): Worker | null {
  if (typeof Worker === 'undefined') return null
  if (!worker) {
    try {
      worker = new Worker(new URL('./worker.ts', import.meta.url), { type: 'module' })
    } catch {
      return null
    }
    worker.onmessage = (e: MessageEvent<HashResponse>) => dispatch(e.data)
    worker.onerror = (e) => {
      for (const [id, p] of pending) {
        p.reject(new Error(e.message || 'The hashing worker failed.'))
        pending.delete(id)
      }
      worker = null
    }
  }
  return worker
}

function dispatch(m: HashResponse) {
  const p = pending.get(m.id)
  if (!p) return
  if (m.type === 'progress') p.onProgress?.(m.done, m.total)
  else if (m.type === 'done') {
    pending.delete(m.id)
    p.resolve(m.sha256)
  } else {
    pending.delete(m.id)
    p.reject(new Error(m.message))
  }
}

export function hashFile(blob: Blob, onProgress?: (done: number, total: number) => void): Promise<string> {
  const id = nextId++
  return new Promise((resolve, reject) => {
    pending.set(id, { onProgress, resolve, reject })
    const w = getWorker()
    if (w) w.postMessage({ id, blob })
    else void handleHashRequest({ id, blob }, dispatch)
  })
}
