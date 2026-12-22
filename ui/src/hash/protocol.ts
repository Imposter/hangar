// SPDX-License-Identifier: MIT
// Messages between the page and the hashing worker.

import { sha256Blob } from './sha256'

export interface HashRequest {
  id: number
  blob: Blob
  chunkSize?: number
}

export type HashResponse =
  | { id: number; type: 'progress'; done: number; total: number }
  | { id: number; type: 'done'; sha256: string }
  | { id: number; type: 'error'; message: string }

/** The worker's message handler, kept separate from the worker global so it can be tested. */
export async function handleHashRequest(req: HashRequest, post: (m: HashResponse) => void): Promise<void> {
  try {
    let last = 0
    const sha256 = await sha256Blob(
      req.blob,
      (done, total) => {
        // Throttle progress messages to roughly every 1 % (and always the last one).
        if (done === total || done - last >= total / 100) {
          last = done
          post({ id: req.id, type: 'progress', done, total })
        }
      },
      req.chunkSize,
    )
    post({ id: req.id, type: 'done', sha256 })
  } catch (e) {
    post({ id: req.id, type: 'error', message: e instanceof Error ? e.message : String(e) })
  }
}
