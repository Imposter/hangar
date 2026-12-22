// SPDX-License-Identifier: MIT
//
// Chunked, resumable uploads (§8.1). A file larger than the server's single-request limit
// goes up in parts, one at a time and in order, through
// `POST .../uploads`, `PUT .../uploads/{id}/parts/{n}`, then `POST .../uploads/{id}/complete`.
//
// Part size: each part is one HTTP request, and reverse proxies cut slow requests (Traefik
// reads a body for 60 s, Cloudflare about 100 s). So the first part is 8 MiB, and each
// next one is sized from the measured throughput to take about 20 s, within the server's
// `part_size_min`..`part_size_max`. A part that fails like a timeout (network error, 408,
// 504, 524) is retried at half the size.
//
// Resume: the upload ID is kept in sessionStorage per product, version and file name, so
// after a reload the user picks the same file again and the upload carries on from the
// server's `next_part` (GET .../uploads/{id}).

import { errorFrom, getCsrfToken, request, url, ApiError } from './client'
import * as N from './normalize'
import type { Artifact, ArtifactRole } from './types'

const MiB = 1024 * 1024

export interface UploadLimits {
  /** Largest file the server takes at all. */
  max_upload: number | null
  /** Largest single PUT; anything bigger must be chunked. */
  single_put_max: number | null
  part_size_min: number
  part_size_max: number
}

export const DEFAULT_LIMITS: UploadLimits = { max_upload: null, single_put_max: null, part_size_min: 1 * MiB, part_size_max: 32 * MiB }

/** Whether a file must go up in parts, from GET /api/v1/info. */
export function needsChunking(size: number, l: UploadLimits): boolean {
  const single = Math.min(l.max_upload ?? Infinity, l.single_put_max ?? Infinity)
  return Number.isFinite(single) && size > single
}

export const INITIAL_PART = 8 * MiB
export const TARGET_SECONDS = 20
const PART_TIMEOUT_MS = 55_000
const MAX_ATTEMPTS = 6

export const clampPart = (n: number, l: Pick<UploadLimits, 'part_size_min' | 'part_size_max'>) =>
  Math.max(l.part_size_min, Math.min(l.part_size_max, Math.floor(n)))

/** The next part size for a measured throughput (bytes/s): about 20 s, rounded to 256 KiB. */
export function nextPartSize(bytesPerSecond: number, l: Pick<UploadLimits, 'part_size_min' | 'part_size_max'>): number {
  if (!Number.isFinite(bytesPerSecond) || bytesPerSecond <= 0) return clampPart(INITIAL_PART, l)
  const q = 256 * 1024
  return clampPart(Math.floor((bytesPerSecond * TARGET_SECONDS) / q) * q, l)
}

/** A failure that looks like a proxy or the network gave up on a slow request. */
export const isTimeoutLike = (e: unknown) =>
  e instanceof ApiError && (e.code === 'network' || e.code === 'timeout' || [408, 504, 524].includes(e.status))

const isRetryable = (e: unknown) =>
  isTimeoutLike(e) ||
  (e instanceof ApiError && (e.status === 429 || e.status === 502 || e.status === 503 || e.status >= 520 || e.code === 'part_checksum_mismatch'))

/** Exponential backoff with jitter: 1 s, 2 s, 4 s … up to 30 s. */
export const backoff = (attempt: number) => Math.min(30_000, 1000 * 2 ** (attempt - 1)) * (0.8 + Math.random() * 0.4)

// --- sessionStorage: one entry per upload in progress ---

export interface StoredUpload {
  id: string
  product: string
  version: string
  name: string
  size: number
  lastModified: number
  platform: string
  role: ArtifactRole
  sha256?: string
}

const PREFIX = 'hangar.upload:'
const keyOf = (product: string, version: string, name: string) => `${PREFIX}${product}\u0000${version}\u0000${name}`

function store(): Storage | null {
  try {
    return typeof sessionStorage === 'undefined' ? null : sessionStorage
  } catch {
    return null
  }
}

export function saveUpload(u: StoredUpload) {
  store()?.setItem(keyOf(u.product, u.version, u.name), JSON.stringify(u))
}
export function forgetUpload(product: string, version: string, name: string) {
  store()?.removeItem(keyOf(product, version, name))
}
export function findUpload(product: string, version: string, name: string): StoredUpload | null {
  const raw = store()?.getItem(keyOf(product, version, name))
  if (!raw) return null
  try {
    return JSON.parse(raw) as StoredUpload
  } catch {
    return null
  }
}
/** Uploads of this release that a reload interrupted. */
export function pendingUploads(product: string, version: string): StoredUpload[] {
  const s = store()
  if (!s) return []
  const out: StoredUpload[] = []
  for (let i = 0; i < s.length; i++) {
    const k = s.key(i)
    if (!k?.startsWith(PREFIX)) continue
    const u = findUpload(...(k.slice(PREFIX.length).split('\u0000') as [string, string, string]))
    if (u && u.product === product && u.version === version) out.push(u)
  }
  return out.sort((a, b) => a.name.localeCompare(b.name))
}

/** The file picked again after a reload must be the one the upload started with. */
export function sameFile(f: File, u: StoredUpload): string | null {
  if (f.name !== u.name) return `That’s ${f.name}; the interrupted upload is ${u.name}.`
  if (f.size !== u.size) return `${f.name} is not the same file: it is ${f.size} bytes, the upload was ${u.size}.`
  return null
}

// --- the API ---

interface UploadState {
  id: string
  size: number
  received_bytes: number
  next_part: number
  part_size_min?: number
  part_size_max?: number
}

const base = (product: string, version: string) =>
  `/api/v1/products/${encodeURIComponent(product)}/releases/${encodeURIComponent(version)}/uploads`

function state(j: unknown): UploadState {
  const o = (j ?? {}) as Record<string, unknown>
  return {
    id: String(o.id ?? ''),
    size: Number(o.size ?? 0),
    received_bytes: Number(o.received_bytes ?? 0),
    next_part: Number(o.next_part ?? 1),
    part_size_min: typeof o.part_size_min === 'number' ? o.part_size_min : undefined,
    part_size_max: typeof o.part_size_max === 'number' ? o.part_size_max : undefined,
  }
}

/** One part over XHR, for upload progress. Resolves with the server's position. */
export function putPart(
  path: string,
  blob: Blob,
  sha256: string | undefined,
  onBytes: (loaded: number) => void,
  signal: AbortSignal,
): Promise<{ received_bytes: number; next_part: number; complete: boolean }> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('PUT', url(path))
    xhr.withCredentials = true
    xhr.timeout = PART_TIMEOUT_MS
    xhr.setRequestHeader('Accept', 'application/json')
    xhr.setRequestHeader('Content-Type', 'application/octet-stream')
    const csrf = getCsrfToken()
    if (csrf) xhr.setRequestHeader('X-Hangar-CSRF', csrf)
    if (sha256) xhr.setRequestHeader('X-Hangar-Part-SHA256', sha256)
    xhr.upload.onprogress = (e) => onBytes(e.loaded)
    xhr.onerror = () => reject(new ApiError(0, 'network', 'The connection dropped while sending a part.'))
    xhr.ontimeout = () => reject(new ApiError(0, 'timeout', 'A part took too long to send.'))
    xhr.onabort = () => reject(new ApiError(0, 'aborted', 'The upload was stopped.'))
    xhr.onload = () => {
      let body: unknown
      try {
        body = xhr.responseText ? JSON.parse(xhr.responseText) : undefined
      } catch {
        body = xhr.responseText
      }
      if (xhr.status >= 200 && xhr.status < 300) {
        const o = (body ?? {}) as Record<string, unknown>
        resolve({ received_bytes: Number(o.received_bytes), next_part: Number(o.next_part), complete: !!o.complete })
      } else reject(errorFrom(xhr.status, body))
    }
    if (signal.aborted) return reject(new ApiError(0, 'aborted', 'The upload was stopped.'))
    signal.addEventListener('abort', () => xhr.abort(), { once: true })
    xhr.send(blob)
  })
}

export interface ChunkedProgress {
  sent: number
  total: number
  /** Smoothed bytes per second, or 0 before the first measurement. */
  rate: number
}

export interface ChunkedOptions {
  product: string
  version: string
  file: File
  platform: string
  role: ArtifactRole
  /** The whole file's SHA-256, declared at creation and checked on completion. */
  sha256?: string
  limits: UploadLimits
  onProgress?: (p: ChunkedProgress) => void
  /** Per-part SHA-256 (X-Hangar-Part-SHA256); omit to send parts without one. */
  hashPart?: (b: Blob) => Promise<string>
  /** Injected for tests. */
  sleep?: (ms: number, signal: AbortSignal) => Promise<void>
  now?: () => number
  send?: typeof putPart
}

const realSleep = (ms: number, signal: AbortSignal) =>
  new Promise<void>((resolve, reject) => {
    const t = setTimeout(resolve, ms)
    signal.addEventListener(
      'abort',
      () => {
        clearTimeout(t)
        reject(new ApiError(0, 'aborted', 'The upload was stopped.'))
      },
      { once: true },
    )
  })

export const isAborted = (e: unknown) => e instanceof ApiError && e.code === 'aborted'

/**
 * A resumable upload of one file. `run()` sends what is left and resolves with the
 * artifact; `pause()` stops it (run rejects with code `aborted`) and `run()` again carries
 * on; `cancel()` stops it and abandons it on the server.
 */
export class ChunkedUpload {
  private ctl: AbortController | null = null
  private id: string | null
  private partSize: number
  private limits: UploadLimits
  private rate = 0

  constructor(private o: ChunkedOptions) {
    this.limits = o.limits
    this.partSize = clampPart(INITIAL_PART, o.limits)
    this.id = findUpload(o.product, o.version, o.file.name)?.id ?? null
  }

  get uploadId() {
    return this.id
  }

  pause() {
    this.ctl?.abort()
  }

  async cancel() {
    this.ctl?.abort()
    const id = this.id
    this.id = null
    forgetUpload(this.o.product, this.o.version, this.o.file.name)
    if (id) await request('DELETE', `${base(this.o.product, this.o.version)}/${encodeURIComponent(id)}`).catch(() => {})
  }

  private async open(): Promise<UploadState> {
    const o = this.o
    const root = base(o.product, o.version)
    if (this.id) {
      try {
        const s = state(await request('GET', `${root}/${encodeURIComponent(this.id)}`))
        if (s.size === o.file.size) return this.adopt(s)
      } catch (e) {
        // Expired or gone: start over. Anything else (offline, 5xx) is the caller's to retry.
        if (!(e instanceof ApiError && (e.status === 404 || e.status === 410))) throw e
      }
      forgetUpload(o.product, o.version, o.file.name)
      this.id = null
    }
    const s = state(
      await request('POST', root, {
        name: o.file.name,
        platform: o.platform || 'any',
        role: o.role,
        size: o.file.size,
        ...(o.sha256 ? { sha256: o.sha256 } : {}),
        content_type: o.file.type || 'application/octet-stream',
      }),
    )
    this.id = s.id
    saveUpload({
      id: s.id,
      product: o.product,
      version: o.version,
      name: o.file.name,
      size: o.file.size,
      lastModified: o.file.lastModified,
      platform: o.platform,
      role: o.role,
      sha256: o.sha256,
    })
    return this.adopt(s)
  }

  private adopt(s: UploadState): UploadState {
    if (s.part_size_min || s.part_size_max)
      this.limits = { ...this.limits, part_size_min: s.part_size_min ?? this.limits.part_size_min, part_size_max: s.part_size_max ?? this.limits.part_size_max }
    this.partSize = clampPart(this.partSize, this.limits)
    return s
  }

  async run(): Promise<Artifact | null> {
    const o = this.o
    const ctl = (this.ctl = new AbortController())
    const sleep = o.sleep ?? realSleep
    const now = o.now ?? (() => performance.now())
    const send = o.send ?? putPart
    const total = o.file.size
    let attempt = 0
    const retry = async (e: unknown) => {
      if (isAborted(e) || ctl.signal.aborted || !isRetryable(e) || ++attempt >= MAX_ATTEMPTS) throw e
      await sleep(backoff(attempt), ctl.signal)
    }

    let s: UploadState
    for (;;) {
      try {
        s = await this.open()
        break
      } catch (e) {
        await retry(e)
      }
    }
    let offset = s.received_bytes
    let n = s.next_part
    o.onProgress?.({ sent: offset, total, rate: this.rate })
    attempt = 0

    while (offset < total) {
      const size = Math.min(this.partSize, total - offset)
      const blob = o.file.slice(offset, offset + size)
      const t0 = now()
      try {
        const sha = o.hashPart ? await o.hashPart(blob) : undefined
        const path = `${base(o.product, o.version)}/${encodeURIComponent(this.id!)}/parts/${n}`
        const res = await send(path, blob, sha, (l) => o.onProgress?.({ sent: offset + Math.min(l, size), total, rate: this.rate }), ctl.signal)
        const secs = Math.max(0.001, (now() - t0) / 1000)
        const r = size / secs
        this.rate = this.rate ? this.rate * 0.6 + r * 0.4 : r
        this.partSize = nextPartSize(this.rate, this.limits)
        offset = res.received_bytes
        n = res.next_part
        attempt = 0
        o.onProgress?.({ sent: offset, total, rate: this.rate })
      } catch (e) {
        if (e instanceof ApiError && e.status === 409 && (e.code === 'part_received' || e.code === 'part_out_of_order')) {
          // The server is ahead (a lost response) or behind: carry on from where it is.
          const b = state(e.body)
          offset = b.received_bytes
          n = b.next_part
          continue
        }
        if (e instanceof ApiError && e.status === 409 && e.code === 'part_in_progress') {
          await retry(new ApiError(503, 'part_in_progress', e.message))
          const g = state(await request('GET', `${base(o.product, o.version)}/${encodeURIComponent(this.id!)}`))
          offset = g.received_bytes
          n = g.next_part
          continue
        }
        if (isTimeoutLike(e)) this.partSize = clampPart(this.partSize / 2, this.limits)
        await retry(e)
      }
    }

    for (;;) {
      try {
        const art = await request('POST', `${base(o.product, o.version)}/${encodeURIComponent(this.id!)}/complete`)
        forgetUpload(o.product, o.version, o.file.name)
        this.id = null
        o.onProgress?.({ sent: total, total, rate: this.rate })
        return art && typeof art === 'object' ? N.artifact(art) : null
      } catch (e) {
        if (e instanceof ApiError && e.status === 422) {
          // checksum_mismatch: the server discarded the upload.
          forgetUpload(o.product, o.version, o.file.name)
          this.id = null
          throw e
        }
        await retry(e)
      }
    }
  }
}

/** "Uploading 1.2 GiB of 2.0 GiB · 8.1 MiB/s · about 2 min left" pieces. */
export function eta(p: ChunkedProgress): number | null {
  if (!p.rate || p.sent >= p.total) return null
  return (p.total - p.sent) / p.rate
}

export function duration(secs: number): string {
  if (secs < 60) return `${Math.max(1, Math.round(secs))} s`
  if (secs < 3600) return `${Math.round(secs / 60)} min`
  const h = Math.floor(secs / 3600)
  const m = Math.round((secs % 3600) / 60)
  return m ? `${h} h ${m} min` : `${h} h`
}
