// SPDX-License-Identifier: MIT
import { createHash } from 'node:crypto'
import { screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it } from 'vitest'
import { ApiError, setCsrfToken } from '../src/api/client'
import { ChunkedUpload, findUpload, nextPartSize, putPart, type UploadLimits } from '../src/api/chunked'
import { db } from '../mock/db'
import { product, renderApp } from './render'
import { server } from './setup'

const KiB = 1024
const limits: UploadLimits = { max_upload: 1024 * KiB, single_put_max: 8 * KiB, part_size_min: 1 * KiB, part_size_max: 4 * KiB }

/** Deterministic bytes, so the expected SHA-256 is known. */
function fileOf(name: string, size: number) {
  const b = new Uint8Array(size)
  for (let i = 0; i < size; i++) b[i] = (i * 31 + 7) & 0xff
  return { file: new File([b], name, { type: 'application/octet-stream' }), sha: createHash('sha256').update(b).digest('hex') }
}

/** Requests the mock saw, as "METHOD /parts/n" style strings (upload routes only). */
function recordUploads() {
  const seen: string[] = []
  server.events.on('request:start', ({ request }) => {
    const u = new URL(request.url)
    const m = u.pathname.match(/\/uploads(?:\/[^/]+)?(\/parts\/\d+|\/complete)?$/)
    if (m) seen.push(`${request.method} ${m[1] ?? (u.pathname.endsWith('/uploads') ? '/uploads' : '/upload')}`)
  })
  return seen
}

const opts = (file: File, sha?: string) => ({
  product: 'acme-thermostat',
  version: '0.4.0',
  file,
  platform: 'esp32s3',
  role: 'installable' as const,
  sha256: sha,
  limits,
  sleep: async () => {},
})

beforeEach(() => {
  sessionStorage.clear()
  server.events.removeAllListeners()
  db.current.limits = { max_upload: limits.max_upload!, single_put_max: limits.single_put_max!, part_size_min: limits.part_size_min, part_size_max: limits.part_size_max }
  db.current.me.roles = ['hangar:publisher']
  setCsrfToken(db.current.me.csrf_token)
})

describe('chunked uploads (§8.1)', () => {
  it('sizes parts from throughput, within the bounds', () => {
    const b = { part_size_min: 5 * 1024 * KiB, part_size_max: 32 * 1024 * KiB }
    expect(nextPartSize(0, b)).toBe(8 * 1024 * KiB) // nothing measured yet: 8 MiB
    expect(nextPartSize(1024 * KiB, b)).toBe(20 * 1024 * KiB) // 1 MiB/s: 20 s worth
    expect(nextPartSize(100 * KiB, b)).toBe(5 * 1024 * KiB) // slow link: the minimum
    expect(nextPartSize(100 * 1024 * KiB, b)).toBe(32 * 1024 * KiB) // fast link: the maximum
  })

  it('sends parts in order, one at a time, and completes into an artifact', async () => {
    const seen = recordUploads()
    const { file, sha } = fileOf('big.bin', 18 * KiB + 100)
    const up = new ChunkedUpload(opts(file, sha))
    const art = await up.run()
    expect(art).toMatchObject({ name: 'big.bin', sha256: sha, size: file.size })
    expect(seen[0]).toBe('POST /uploads')
    expect(seen.at(-1)).toBe('POST /complete')
    const parts = seen.filter((s) => s.startsWith('PUT')).map((s) => Number(s.split('/').pop()))
    expect(parts).toEqual(parts.map((_, i) => i + 1))
    expect(parts.length).toBeGreaterThanOrEqual(5) // at most 4 KiB a part
    expect(product().releases.find((r) => r.version === '0.4.0')!.artifacts.find((a) => a.name === 'big.bin')?.sha256).toBe(sha)
    expect(findUpload('acme-thermostat', '0.4.0', 'big.bin')).toBeNull() // nothing left to resume
    expect(db.current.uploads).toEqual({})
  })

  it('resumes after a reload from the server’s next part, with the stored upload ID', async () => {
    const { file, sha } = fileOf('big.bin', 16 * KiB)
    let n = 0
    const first: ChunkedUpload = new ChunkedUpload({
      ...opts(file, sha),
      send: (...a) => {
        if (++n === 3) first.pause() // stop during the third part
        return putPart(...a)
      },
    })
    await expect(first.run()).rejects.toMatchObject({ code: 'aborted' })
    const stored = findUpload('acme-thermostat', '0.4.0', 'big.bin')!
    expect(stored.id).toBeTruthy()
    expect(db.current.uploads[stored.id]!.next).toBe(3)

    // A fresh page: a new uploader finds the ID and asks the server where it is.
    const seen = recordUploads()
    const again = new ChunkedUpload(opts(file, sha))
    expect(again.uploadId).toBe(stored.id)
    const art = await again.run()
    expect(art?.sha256).toBe(sha)
    expect(seen[0]).toBe('GET /upload')
    expect(seen.find((s) => s.startsWith('PUT'))).toBe('PUT /parts/3')
  })

  it('retries a part that timed out, at half the size, after a backoff', async () => {
    const { file, sha } = fileOf('big.bin', 12 * KiB)
    const sizes: number[] = []
    const waits: number[] = []
    let failed = false
    const up = new ChunkedUpload({
      ...opts(file, sha),
      sleep: async (ms) => void waits.push(ms),
      send: (path, blob, ...rest) => {
        sizes.push(blob.size)
        if (path.endsWith('/parts/2') && !failed) {
          failed = true
          return Promise.reject(new ApiError(0, 'network', 'dropped'))
        }
        return putPart(path, blob, ...rest)
      },
    })
    const art = await up.run()
    expect(art?.sha256).toBe(sha)
    expect(waits).toHaveLength(1)
    expect(waits[0]).toBeGreaterThan(0)
    // Part 2 was tried at the full size, then again at half of it.
    expect(sizes[2]).toBe(sizes[1]! / 2)
  })

  it('gives up on a part after repeated failures instead of looping', async () => {
    const { file } = fileOf('big.bin', 12 * KiB)
    const up = new ChunkedUpload({ ...opts(file), send: () => Promise.reject(new ApiError(504, 'http_504', 'Gateway timeout')) })
    await expect(up.run()).rejects.toMatchObject({ status: 504 })
  })

  it('cancel stops the upload and DELETEs it on the server', async () => {
    const seen = recordUploads()
    const { file, sha } = fileOf('big.bin', 16 * KiB)
    let n = 0
    const up: ChunkedUpload = new ChunkedUpload({
      ...opts(file, sha),
      send: (...a) => {
        if (++n === 2) void up.cancel()
        return putPart(...a)
      },
    })
    await expect(up.run()).rejects.toMatchObject({ code: 'aborted' })
    await waitFor(() => expect(seen).toContain('DELETE /upload'))
    expect(db.current.uploads).toEqual({})
    expect(findUpload('acme-thermostat', '0.4.0', 'big.bin')).toBeNull()
  })
})

describe('chunked uploads in the release editor', () => {
  it('uploads a file over the single-request limit in parts', async () => {
    const { user } = renderApp('/p/acme-thermostat/releases/0.4.0/edit', { roles: ['hangar:publisher'] })
    const { file, sha } = fileOf('thermostat-esp32s3-0.4.0.bin', 20 * KiB)
    await user.upload(await screen.findByTestId('file-input'), file)
    const item = await screen.findByTestId('upload-item')
    await user.click(screen.getByRole('button', { name: 'Upload file' }))
    await waitFor(() => expect(within(item).getByText('Uploaded')).toBeInTheDocument(), { timeout: 5000 })
    const a = product().releases.find((r) => r.version === '0.4.0')!.artifacts.find((x) => x.name === file.name)
    expect(a?.sha256).toBe(sha)
    expect(db.current.audit[0]).toMatchObject({ action: 'artifact.upload', after: { chunked: true } })
  })

  it('offers to resume an interrupted upload, and checks the file picked again', async () => {
    const { file, sha } = fileOf('thermostat-esp32s3-0.4.0.bin', 16 * KiB)
    // Two parts went up before the page was reloaded.
    let n = 0
    const first: ChunkedUpload = new ChunkedUpload({
      ...opts(file, sha),
      send: (...a) => {
        if (++n === 3) first.pause()
        return putPart(...a)
      },
    })
    await expect(first.run()).rejects.toMatchObject({ code: 'aborted' })

    const { user } = renderApp('/p/acme-thermostat/releases/0.4.0/edit', { roles: ['hangar:publisher'] })
    const item = await screen.findByTestId('upload-item')
    expect(within(item).getByText('Interrupted')).toBeInTheDocument()
    const pick = within(item).getByLabelText(`Choose ${file.name} again`)

    await user.upload(pick, fileOf(file.name, 15 * KiB).file)
    expect(within(item).getByText(/is not the same file/)).toBeInTheDocument()

    await user.upload(pick, file)
    await waitFor(() => expect(within(item).getByText('Uploaded')).toBeInTheDocument(), { timeout: 5000 })
    expect(product().releases.find((r) => r.version === '0.4.0')!.artifacts.find((x) => x.name === file.name)?.sha256).toBe(sha)
  })
})
