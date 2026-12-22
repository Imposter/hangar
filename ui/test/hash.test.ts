// SPDX-License-Identifier: MIT
// @vitest-environment node
import { createHash, randomBytes } from 'node:crypto'
import { describe, expect, it } from 'vitest'
import { handleHashRequest, type HashResponse } from '../src/hash/protocol'
import { sha256Blob } from '../src/hash/sha256'
import { Sha256 } from '../src/hash/sha256js'

describe('incremental SHA-256 (hashing worker)', () => {
  const bytes = randomBytes(10_000 + 37)
  const expected = createHash('sha256').update(bytes).digest('hex')

  it('matches a one-shot digest when fed in many chunks', async () => {
    const progress: number[] = []
    const h = await sha256Blob(new Blob([bytes]), (d) => progress.push(d), 1000)
    expect(h).toBe(expected)
    expect(progress[0]).toBe(0)
    expect(progress.at(-1)).toBe(bytes.length)
    expect(progress.length).toBe(12) // 0, then 11 slices
  })

  it('hashes an empty file', async () => {
    expect(await sha256Blob(new Blob([]))).toBe(createHash('sha256').digest('hex'))
  })

  it('posts throttled progress, then the digest, tagged with the request id', async () => {
    const out: HashResponse[] = []
    await handleHashRequest({ id: 7, blob: new Blob([bytes]), chunkSize: 100 }, (m) => out.push(m))
    const last = out.at(-1)!
    expect(last).toEqual({ id: 7, type: 'done', sha256: expected })
    const prog = out.filter((m) => m.type === 'progress')
    expect(prog.length).toBeGreaterThan(5)
    expect(prog.length).toBeLessThanOrEqual(102) // throttled to ~1 % steps
    expect(out.every((m) => m.id === 7)).toBe(true)
  })

  it('reports a read failure as an error message', async () => {
    const bad = { size: 10, slice: () => ({ arrayBuffer: () => Promise.reject(new Error('disk gone')) }) } as unknown as Blob
    const out: HashResponse[] = []
    await handleHashRequest({ id: 1, blob: bad }, (m) => out.push(m))
    expect(out.at(-1)).toEqual({ id: 1, type: 'error', message: 'disk gone' })
  })
})

describe('plain TypeScript SHA-256 fallback (no WebAssembly)', () => {
  it.each([0, 1, 55, 56, 63, 64, 65, 1000, 70_001])('matches node:crypto for %i bytes, fed unevenly', async (n) => {
    const bytes = randomBytes(n)
    const expected = createHash('sha256').update(bytes).digest('hex')
    expect(await sha256Blob(new Blob([bytes]), undefined, 37, 'js')).toBe(expected)
    const h = new Sha256()
    for (let i = 0; i < n; i += 13) h.update(bytes.subarray(i, i + 13))
    expect(h.digestHex()).toBe(expected)
  })

  it('is used when WebAssembly is blocked', async () => {
    const real = globalThis.WebAssembly
    // Simulate a CSP without 'wasm-unsafe-eval'.
    globalThis.WebAssembly = {
      ...real,
      compile: () => Promise.reject(new Error('blocked by CSP')),
      instantiate: () => Promise.reject(new Error('blocked by CSP')),
    } as unknown as typeof WebAssembly
    try {
      const bytes = randomBytes(5000)
      expect(await sha256Blob(new Blob([bytes]))).toBe(createHash('sha256').update(bytes).digest('hex'))
    } finally {
      globalThis.WebAssembly = real
    }
  })
})
