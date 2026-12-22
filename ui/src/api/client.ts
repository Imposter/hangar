// SPDX-License-Identifier: MIT
//
// A small typed client for the publisher API (docs/spec.md §8). The browser is signed in
// by the `hangar_session` cookie (§5, BFF pattern: no token reaches JavaScript); every
// state-changing request carries `X-Hangar-CSRF` with the token from `GET /api/v1/me`.

import * as N from './normalize'
import type {
  ApiErrorBody,
  AuditEntry,
  BulkSet,
  Channel,
  Install,
  InstallFilters,
  InstallUpdate,
  Platform,
  Requires,
  Me,
  Page,
  Product,
  Release,
  ReleaseState,
} from './types'

export const API = '/api/v1'

/** An API failure, carrying the spec's `{error, message}` body when there is one. */
export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly body: unknown
  constructor(status: number, code: string, message: string, body?: unknown) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.body = body
  }
}

const fallbackMessages: Record<number, string> = {
  400: 'The request was not valid.',
  401: 'You are not signed in.',
  403: 'Your account does not have permission to do that.',
  404: 'Not found.',
  409: 'That conflicts with the current state.',
  410: 'That is no longer available.',
  413: 'The file is larger than the server allows.',
  422: 'The checksum did not match what the server received.',
}

export function errorFrom(status: number, body: unknown): ApiError {
  const b = (typeof body === 'object' && body !== null ? body : {}) as Partial<ApiErrorBody>
  const code = typeof b.error === 'string' && b.error ? b.error : `http_${status}`
  const message =
    typeof b.message === 'string' && b.message
      ? b.message
      : (fallbackMessages[status] ?? `The server answered ${status}.`)
  if (code === 'dev_mode_host') {
    const host = typeof window !== 'undefined' ? window.location.host : 'this address'
    return new ApiError(
      status,
      code,
      `This Hangar runs in development sign-in mode, which only answers on localhost, 127.0.0.1 or [::1]. You opened it as ${host}. Open it on the machine it runs on, at http://localhost or http://127.0.0.1 with its port.`,
      body,
    )
  }
  return new ApiError(status, code, message, body)
}

let csrfToken = ''
export function setCsrfToken(t: string) {
  csrfToken = t
}
export function getCsrfToken() {
  return csrfToken
}

/** Absolute URL on this origin. Same-origin by design (the backend embeds the UI). */
export function url(path: string): string {
  const origin = typeof window !== 'undefined' ? window.location.origin : 'http://localhost'
  return new URL(path, origin).toString()
}

type Method = 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'

export async function request<T = unknown>(method: Method, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (method !== 'GET' && csrfToken) headers['X-Hangar-CSRF'] = csrfToken
  let res: Response
  try {
    res = await fetch(url(path), {
      method,
      headers,
      credentials: 'same-origin',
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new ApiError(0, 'network', 'Could not reach the server. Check your connection and try again.')
  }
  const text = await res.text()
  let data: unknown = undefined
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = text
    }
  }
  if (!res.ok) throw errorFrom(res.status, data)
  return data as T
}

const enc = encodeURIComponent
const p = (product: string) => `${API}/products/${enc(product)}`
const r = (product: string, version: string) => `${p(product)}/releases/${enc(version)}`

export const api = {
  me: async (): Promise<Me> => N.me(await request('GET', `${API}/me`)),

  async logout(): Promise<string | null> {
    // POST /auth/logout ends the session and may redirect to the provider's
    // end_session_endpoint. fetch cannot follow a cross-origin redirect usefully, so
    // the caller navigates to the URL returned here (when the server gives one in JSON)
    // or to the sign-in page. See ui/NOTES.md.
    const res = await fetch(url('/auth/logout'), {
      method: 'POST',
      credentials: 'same-origin',
      redirect: 'manual',
      headers: { 'X-Hangar-CSRF': csrfToken, Accept: 'application/json' },
    }).catch(() => null)
    if (!res || res.type === 'opaqueredirect') return null
    try {
      const j = (await res.json()) as Record<string, unknown>
      const next = j.redirect ?? j.redirect_url ?? j.end_session_url
      return typeof next === 'string' ? next : null
    } catch {
      return null
    }
  },

  /** Public server info (no auth): the sign-in provider's display name and limits. */
  async info(): Promise<{
    provider_name: string | null
    max_upload: number | null
    single_put_max: number | null
    part_size_min: number | null
    part_size_max: number | null
  }> {
    const j = (await request('GET', `${API}/info`)) as Record<string, unknown>
    const num = (k: string) => (typeof j?.[k] === 'number' && (j[k] as number) > 0 ? (j[k] as number) : null)
    return {
      provider_name: typeof j?.provider_name === 'string' && j.provider_name ? j.provider_name : null,
      max_upload: num('max_upload'),
      single_put_max: num('single_put_max'),
      part_size_min: num('part_size_min'),
      part_size_max: num('part_size_max'),
    }
  },
  product: async (slug: string): Promise<Product> => N.product(await request('GET', p(slug))),
  products: async (): Promise<Product[]> => N.products(await request('GET', `${API}/products`)),
  createProduct: async (b: { slug: string; name: string; description: string }) =>
    N.product(await request('POST', `${API}/products`, b)),
  updateProduct: async (slug: string, b: { name?: string; description?: string }) =>
    N.product(await request('PATCH', p(slug), b)),
  deleteProduct: (slug: string) => request('DELETE', p(slug)),

  channels: async (product: string): Promise<Channel[]> =>
    N.channels(await request('GET', `${p(product)}/channels`)),
  createChannel: async (product: string, b: { slug: string; name: string }) =>
    N.channel(await request('POST', `${p(product)}/channels`, b)),
  deleteChannel: (product: string, channel: string) =>
    request('DELETE', `${p(product)}/channels/${enc(channel)}`),
  setChannelRelease: (
    product: string,
    channel: string,
    version: string,
    allowDowngrade = false,
    rolloutPercent?: number,
  ) =>
    request('PUT', `${p(product)}/channels/${enc(channel)}/release`, {
      version,
      ...(allowDowngrade ? { allow_downgrade: true } : {}),
      ...(rolloutPercent !== undefined && rolloutPercent !== 100 ? { rollout_percent: rolloutPercent } : {}),
    }),
  setRollout: (product: string, channel: string, percent: number) =>
    request('PATCH', `${p(product)}/channels/${enc(channel)}/rollout`, { percent }),
  channelHistory: async (product: string, channel: string) =>
    N.page(await request('GET', `${p(product)}/channels/${enc(channel)}/history`), N.publication, 'history')
      .items,

  async releases(
    product: string,
    opts: { state?: ReleaseState | ''; limit?: number; cursor?: string | null } = {},
  ): Promise<Page<Release>> {
    const q = new URLSearchParams()
    if (opts.state) q.set('state', opts.state)
    if (opts.limit) q.set('limit', String(opts.limit))
    if (opts.cursor) q.set('cursor', opts.cursor)
    const qs = q.toString()
    return N.page(await request('GET', `${p(product)}/releases${qs ? `?${qs}` : ''}`), N.release, 'releases')
  },
  release: async (product: string, version: string) => N.release(await request('GET', r(product, version))),
  createRelease: async (product: string, b: { version: string; notes: string; requires: Requires }) =>
    N.release(await request('POST', `${p(product)}/releases`, b)),
  updateRelease: async (product: string, version: string, b: { notes?: string; requires?: Requires }) =>
    N.release(await request('PATCH', r(product, version), b)),
  deleteRelease: (product: string, version: string) => request('DELETE', r(product, version)),
  deleteArtifact: (product: string, version: string, name: string) =>
    request('DELETE', `${r(product, version)}/artifacts/${enc(name)}`),
  publish: async (product: string, version: string) =>
    N.release(await request('POST', `${r(product, version)}/publish`)),
  yank: (product: string, version: string, reason: string, promoteRolling = false) =>
    request('POST', `${r(product, version)}/yank`, promoteRolling ? { reason, promote_rolling: true } : { reason }),

  platforms: async (product: string): Promise<Platform[]> =>
    N.platforms(await request('GET', `${p(product)}/platforms`)),
  createPlatform: async (product: string, b: { slug: string; name: string }) =>
    N.platform(await request('POST', `${p(product)}/platforms`, b)),
  deletePlatform: (product: string, platform: string) =>
    request('DELETE', `${p(product)}/platforms/${enc(platform)}`),

  async installs(
    product: string,
    f: InstallFilters & { limit?: number; cursor?: string | null } = {},
  ): Promise<Page<Install>> {
    const q = new URLSearchParams()
    for (const k of ['channel', 'version', 'platform', 'tag', 'seen_within', 'q'] as const) {
      const v = f[k]
      if (v) q.set(k, v)
    }
    if (f.limit) q.set('limit', String(f.limit))
    if (f.cursor) q.set('cursor', f.cursor)
    const qs = q.toString()
    return N.page(await request('GET', `${p(product)}/installs${qs ? `?${qs}` : ''}`), N.install, 'installs')
  },
  install: async (product: string, id: string) =>
    N.install(await request('GET', `${p(product)}/installs/${enc(id)}`)),
  updateInstall: async (product: string, id: string, b: InstallUpdate) =>
    N.install(await request('PATCH', `${p(product)}/installs/${enc(id)}`, b)),
  bulkInstalls: (product: string, ids: string[], set: BulkSet) =>
    request('POST', `${p(product)}/installs/bulk`, { ids, set }),
  deleteInstall: (product: string, id: string) => request('DELETE', `${p(product)}/installs/${enc(id)}`),
  async rotateInstallKey(product: string): Promise<string> {
    const r = (await request('POST', `${p(product)}/install-key`)) as Record<string, unknown> | string
    if (typeof r === 'string') return r
    const k = r?.key ?? r?.install_key ?? r?.secret
    return typeof k === 'string' ? k : ''
  },
  removeInstallKey: (product: string) => request('DELETE', `${p(product)}/install-key`),

  async audit(opts: { limit?: number; cursor?: string | null } = {}): Promise<Page<AuditEntry>> {
    const q = new URLSearchParams()
    if (opts.limit) q.set('limit', String(opts.limit))
    if (opts.cursor) q.set('cursor', opts.cursor)
    const qs = q.toString()
    return N.page(await request('GET', `${API}/audit${qs ? `?${qs}` : ''}`), N.audit, 'entries')
  },
}

export const artifactUploadPath = (product: string, version: string, name: string) =>
  `${r(product, version)}/artifacts/${enc(name)}`

/** Public download URL (client API, §7.2). Only works for published releases. */
export const artifactDownloadUrl = (sha256: string, name: string) => `/v1/artifacts/${sha256}/${enc(name)}`
