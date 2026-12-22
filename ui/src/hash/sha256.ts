// SPDX-License-Identifier: MIT
//
// Incremental SHA-256 of a Blob, read in slices so a large file is never held whole.
//
// Web Crypto's `crypto.subtle.digest` only hashes a complete buffer: it has no streaming
// (init/update/final) interface. So this uses hash-wasm's small WebAssembly SHA-256,
// which does, pinned in package.json. It runs inside a Web Worker (worker.ts) so hashing
// a big file never blocks the page. Where WebAssembly is blocked (a CSP without
// 'wasm-unsafe-eval'), it falls back to the plain TypeScript SHA-256 in sha256js.ts.

import { createSHA256 } from 'hash-wasm'
import { Sha256 } from './sha256js'

interface Hasher {
  update(b: Uint8Array): unknown
  digest(): string
}

export type Engine = 'wasm' | 'js'

async function hasher(engine?: Engine): Promise<Hasher> {
  if (engine !== 'js') {
    try {
      const h = await createSHA256()
      h.init()
      return { update: (b) => h.update(b), digest: () => h.digest('hex') }
    } catch (e) {
      if (engine === 'wasm') throw e
    }
  }
  const h = new Sha256()
  return { update: (b) => h.update(b), digest: () => h.digestHex() }
}

export const CHUNK_SIZE = 4 * 1024 * 1024

export async function sha256Blob(
  blob: Blob,
  onProgress?: (done: number, total: number) => void,
  chunkSize = CHUNK_SIZE,
  engine?: Engine,
): Promise<string> {
  const h = await hasher(engine)
  const total = blob.size
  let done = 0
  onProgress?.(0, total)
  while (done < total) {
    const end = Math.min(done + chunkSize, total)
    const buf = new Uint8Array(await blob.slice(done, end).arrayBuffer())
    h.update(buf)
    done = end
    onProgress?.(done, total)
  }
  return h.digest()
}
