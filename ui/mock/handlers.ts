// SPDX-License-Identifier: MIT
//
// MSW handlers for the publisher API (docs/spec.md §5, §8, §13.5), backed by db.ts. Used
// by the tests (msw/node) and by `npm run dev:mock` (msw/browser). Session, CSRF and role
// checks are enforced like the real server, so role gating can be tested end to end.

import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import { compare } from '../src/lib/semver'
import { db, effective, newestFirst, type MChannel, type MInstall, type MProduct, type MRelease, type MUpload } from './db'

const A = '*/api/v1'
type Role = 'viewer' | 'publisher' | 'admin'
const rank: Record<Role, number> = { viewer: 1, publisher: 2, admin: 3 }
const SLUG = /^[a-z0-9][a-z0-9-]{0,62}$/

const err = (status: number, error: string, message: string) => HttpResponse.json({ error, message }, { status })
const noContent = () => new HttpResponse(null, { status: 204 })

function level(): number {
  return Math.max(0, ...db.current.me.roles.map((r) => rank[r.split(':').pop() as Role] ?? 0))
}

const now = () => new Date().toISOString()
const actor = () => ({ sub: db.current.me.sub, name: db.current.me.name })

function audit(action: string, target: string, before?: unknown, after?: unknown) {
  db.current.audit.unshift({
    id: `a${Date.now()}${Math.random().toString(36).slice(2, 6)}`,
    at: now(),
    actor: actor(),
    action,
    target,
    before,
    after,
  })
}

const unauth = () =>
  HttpResponse.json(
    { error: 'unauthenticated', message: 'Sign in to continue.', provider_name: db.current.provider },
    { status: 401 },
  )

/** Wraps a resolver with the session, CSRF and role checks. */
function guard(role: Role, fn: HttpResponseResolver): HttpResponseResolver {
  return async (info) => {
    if (!db.current.signedIn) return unauth()
    if (info.request.method !== 'GET' && info.request.headers.get('X-Hangar-CSRF') !== db.current.me.csrf_token)
      return err(403, 'csrf', 'Missing or wrong X-Hangar-CSRF header.')
    if (level() < rank[role]) return err(403, 'forbidden', `This needs the ${role} role.`)
    return fn(info)
  }
}

const product = (slug: unknown) => db.current.products.find((p) => p.slug === slug)
const release = (p: MProduct, v: unknown) => p.releases.find((r) => r.version === v)
const channelsOf = (p: MProduct, v: string) => p.channels.filter((c) => c.current === v).map((c) => c.slug)

function stats(p: MProduct) {
  const by_version: Record<string, number> = {}
  const by_channel: Record<string, number> = {}
  const by_platform: Record<string, number> = {}
  let seen = 0
  for (const d of p.installs) {
    if (d.version) by_version[d.version] = (by_version[d.version] ?? 0) + 1
    const c = effective(p, d).channel
    by_channel[c] = (by_channel[c] ?? 0) + 1
    if (d.platform) by_platform[d.platform] = (by_platform[d.platform] ?? 0) + 1
    if (Date.now() - Date.parse(d.last_seen) < 24 * 3600_000) seen++
  }
  return { total: p.installs.length, seen_24h: seen, by_version, by_channel, by_platform }
}

function outChannel(p: MProduct, c: MProduct['channels'][number]) {
  const ds = p.installs.filter((d) => effective(p, d).channel === c.slug)
  return {
    slug: c.slug,
    name: c.name,
    current: c.current ? { version: c.current, published_at: c.published_at, published_by: c.published_by } : null,
    previous_version: c.previous,
    rollout_percent: c.rollout_percent,
    adoption: { total: ds.length, current: ds.filter((d) => c.current && d.version === c.current).length },
  }
}

const outProduct = (p: MProduct) => ({
  slug: p.slug,
  name: p.name,
  description: p.description,
  install_key: !!p.install_key_hash,
  default_channel: 'stable',
  platforms: p.platforms,
  stats: stats(p),
  channels: p.channels.map((c) => outChannel(p, c)),
})

const outRelease = (p: MProduct, r: MRelease, full = true) => ({
  ...r,
  artifacts: r.artifacts.map((a) => ({
    ...a,
    download_url: `/api/v1/products/${p.slug}/releases/${encodeURIComponent(r.version)}/artifacts/${encodeURIComponent(a.name)}`,
  })),
  channels: channelsOf(p, r.version),
  history: full ? p.history.filter((h) => h.version === r.version) : undefined,
})

function outInstall(p: MProduct, d: MInstall, full = false) {
  const e = effective(p, d)
  return {
    ...d,
    effective_channel: e.channel,
    effective_version: e.version,
    pin_invalid: e.pinInvalid,
    in_rollout: e.inRollout,
    history: full ? d.history : undefined,
  }
}

async function sha256Hex(buf: ArrayBuffer): Promise<string> {
  const d = await crypto.subtle.digest('SHA-256', buf)
  return Array.from(new Uint8Array(d), (b) => b.toString(16).padStart(2, '0')).join('')
}

function page<T>(items: T[], url: URL) {
  const limit = Math.max(1, Math.min(500, Number(url.searchParams.get('limit') ?? 50) || 50))
  const start = Number(url.searchParams.get('cursor') ?? 0) || 0
  const next = start + limit < items.length ? String(start + limit) : null
  return { items: items.slice(start, start + limit), next_cursor: next }
}

function record(p: MProduct, slug: string, version: string | null, previous: string | null, action: string) {
  p.history.unshift({ channel: slug, version: version as string, previous_version: previous, at: now(), by: actor(), action })
}

const rollingOf = (c: MChannel) => (c.current && c.rollout_percent < 100 ? c.current : null)
const baseOf = (c: MChannel) => (rollingOf(c) ? c.previous : c.current)

function makeBase(c: MChannel, version: string | null) {
  c.current = version
  c.previous = null
  c.rollout_percent = 100
  if (version) c.bases = [...c.bases.filter((b) => b !== version), version]
}

/** §13.3: put a release on a channel. Returns an error response, or null when done. */
function putOn(p: MProduct, c: MChannel, version: string, pct: number, action: string) {
  const before = c.current
  const base = baseOf(c)
  if (version === base && pct < 100)
    return err(409, 'fully_rolled_out', `${version} is already the base of ${c.slug}; it can’t be staged back below 100 %. Put another release on instead.`)
  if (version === base || pct === 100) makeBase(c, version) // the base back on ends a rollout
  else {
    // A new rolling release (or the rolling one at a new percent). The base stays.
    c.current = version
    c.previous = base
    c.rollout_percent = pct
  }
  c.published_at = now()
  c.published_by = actor()
  if (version !== before) record(p, c.slug, version, before, action)
  return null
}

/** The name, platform, role and draft checks shared by the single PUT and chunked uploads. */
function checkArtifact(p: MProduct, r: MRelease, name: string, platform: string, role: string) {
  if (r.state !== 'draft') return err(409, 'not_draft', 'Files can only change while the release is a draft.')
  if (!p.platforms.some((x) => x.slug === platform))
    return err(400, 'unknown_platform', `${p.slug} has no platform ${platform}. Add it in Settings first.`)
  if (role !== 'installable' && role !== 'extra') return err(400, 'bad_role', 'X-Hangar-Role is installable or extra.')
  if (role === 'installable' && r.artifacts.some((a) => a.role === 'installable' && a.platform === platform && a.name !== name))
    return err(409, 'installable_exists', `${platform} already has an installable file in ${r.version}.`)
  return null
}

async function upload(p: MProduct, r: MRelease, name: string, body: ArrayBuffer, h: Headers, type: string) {
  if (r.state !== 'draft') return err(409, 'not_draft', 'Files can only change while the release is a draft.')
  const single = Math.min(db.current.limits.max_upload, db.current.limits.single_put_max)
  if (body.byteLength > single) return err(413, 'use_chunked_upload', `Files over ${single} bytes go up in parts (§8.1).`)
  const platform = h.get('X-Hangar-Platform') || 'any'
  const role = (h.get('X-Hangar-Role') || 'installable') as 'installable' | 'extra'
  const bad = checkArtifact(p, r, name, platform, role)
  if (bad) return bad
  const sha = await sha256Hex(body)
  const declared = h.get('X-Hangar-SHA256')
  if (declared && declared.toLowerCase() !== sha)
    return err(422, 'checksum_mismatch', `X-Hangar-SHA256 was ${declared} but the server received ${sha}.`)
  const a = { name, platform, role, size: body.byteLength, sha256: sha, content_type: type || 'application/octet-stream' }
  r.artifacts = [...r.artifacts.filter((x) => x.name !== name), a]
  audit('artifact.upload', `${p.slug}@${r.version}/${name}`, undefined, { sha256: sha, size: a.size, platform, role })
  return HttpResponse.json(a, { status: 201 })
}

function validRequires(v: unknown): v is Record<string, string> {
  return typeof v === 'object' && v !== null && !Array.isArray(v) && Object.values(v).every((x) => typeof x === 'string')
}

const outUpload = (u: MUpload) => ({
  id: u.id,
  name: u.name,
  platform: u.platform,
  role: u.role,
  size: u.size,
  sha256: u.sha256,
  content_type: u.content_type,
  part_size: db.current.limits.part_size_max,
  part_size_min: db.current.limits.part_size_min,
  part_size_max: db.current.limits.part_size_max,
  received_bytes: u.received,
  next_part: u.next,
  expires_at: new Date(Date.now() + 24 * 3600_000).toISOString(),
})

function findUpload(params: Record<string, unknown>) {
  const u = db.current.uploads[String(params.id)]
  return u && u.product === params.p && u.version === params.v ? u : null
}

/** §8.1 chunked uploads. */
const uploadHandlers = [
  http.post(
    `${A}/products/:p/releases/:v/uploads`,
    guard('publisher', async ({ params, request }) => {
      const p = product(params.p)
      const r = p && release(p, params.v)
      if (!p || !r) return err(404, 'not_found', 'No such release.')
      const b = (await request.json()) as { name?: string; platform?: string; role?: string; size?: number; sha256?: string; content_type?: string }
      const name = String(b.name ?? '')
      const platform = b.platform || 'any'
      const role = b.role || 'installable'
      const bad = checkArtifact(p, r, name, platform, role)
      if (bad) return bad
      if (!b.size || b.size < 1) return err(400, 'bad_size', 'size is at least 1 byte.')
      if (b.size > db.current.limits.max_upload) return err(413, 'too_large', 'The file is larger than the server allows.')
      const u: MUpload = {
        id: `up${Date.now().toString(36)}${Math.random().toString(36).slice(2, 8)}`,
        product: p.slug,
        version: r.version,
        name,
        platform,
        role: role as MUpload['role'],
        size: b.size,
        sha256: b.sha256 ?? null,
        content_type: b.content_type || 'application/octet-stream',
        parts: [],
        received: 0,
        next: 1,
      }
      db.current.uploads[u.id] = u
      return HttpResponse.json(outUpload(u), { status: 201 })
    }),
  ),
  http.get(
    `${A}/products/:p/releases/:v/uploads/:id`,
    guard('publisher', ({ params }) => {
      const u = findUpload(params)
      return u ? HttpResponse.json(outUpload(u)) : err(404, 'not_found', 'No such upload; it may have expired.')
    }),
  ),
  http.put(
    `${A}/products/:p/releases/:v/uploads/:id/parts/:n`,
    guard('publisher', async ({ params, request }) => {
      const u = findUpload(params)
      if (!u) return err(404, 'not_found', 'No such upload; it may have expired.')
      const n = Number(params.n)
      const pos = { received_bytes: u.received, next_part: u.next }
      if (n < u.next) return HttpResponse.json({ error: 'part_received', message: `Part ${n} is already in.`, ...pos }, { status: 409 })
      if (n > u.next) return HttpResponse.json({ error: 'part_out_of_order', message: `Expected part ${u.next}.`, ...pos }, { status: 409 })
      const body = new Uint8Array(await request.arrayBuffer())
      const { part_size_min: min, part_size_max: max } = db.current.limits
      const last = u.received + body.byteLength === u.size
      if (body.byteLength > max || u.received + body.byteLength > u.size || (!last && body.byteLength < min))
        return err(400, 'bad_part_size', `Parts are ${min} to ${max} bytes; only the last may be smaller.`)
      const declared = request.headers.get('X-Hangar-Part-SHA256')
      if (declared && declared.toLowerCase() !== (await sha256Hex(body.buffer as ArrayBuffer)))
        return err(422, 'part_checksum_mismatch', `Part ${n} did not match its X-Hangar-Part-SHA256.`)
      u.parts.push(body)
      u.received += body.byteLength
      u.next += 1
      return HttpResponse.json({ received_bytes: u.received, next_part: u.next, complete: u.received === u.size })
    }),
  ),
  http.post(
    `${A}/products/:p/releases/:v/uploads/:id/complete`,
    guard('publisher', async ({ params }) => {
      const u = findUpload(params)
      if (!u) return err(404, 'not_found', 'No such upload; it may have expired.')
      const p = product(params.p)
      const r = p && release(p, params.v)
      if (!p || !r) return err(404, 'not_found', 'No such release.')
      if (u.received !== u.size) return err(409, 'incomplete', `${u.received} of ${u.size} bytes are in.`)
      const all = new Uint8Array(u.size)
      let o = 0
      for (const part of u.parts) {
        all.set(part, o)
        o += part.byteLength
      }
      const sha = await sha256Hex(all.buffer as ArrayBuffer)
      if (u.sha256 && u.sha256.toLowerCase() !== sha) {
        delete db.current.uploads[u.id]
        return err(422, 'checksum_mismatch', `The declared SHA-256 was ${u.sha256} but the parts hash to ${sha}.`)
      }
      const bad = checkArtifact(p, r, u.name, u.platform, u.role)
      if (bad) return bad
      const a = { name: u.name, platform: u.platform, role: u.role, size: u.size, sha256: sha, content_type: u.content_type }
      const replaced = r.artifacts.some((x) => x.name === u.name)
      r.artifacts = [...r.artifacts.filter((x) => x.name !== u.name), a]
      delete db.current.uploads[u.id]
      audit('artifact.upload', `${p.slug}@${r.version}/${u.name}`, undefined, { sha256: sha, size: a.size, platform: u.platform, role: u.role, chunked: true })
      return HttpResponse.json(a, { status: replaced ? 200 : 201 })
    }),
  ),
  http.delete(
    `${A}/products/:p/releases/:v/uploads/:id`,
    guard('publisher', ({ params }) => {
      const u = findUpload(params)
      if (u) delete db.current.uploads[u.id]
      return noContent()
    }),
  ),
]

export const handlers = [
  http.get(`${A}/info`, () =>
    HttpResponse.json({
      name: 'hangar',
      version: 'mock',
      auth: 'oidc',
      provider_name: db.current.provider,
      login_url: '/auth/login',
      ...db.current.limits,
    }),
  ),
  ...uploadHandlers,
  http.get(`${A}/me`, () => (db.current.signedIn ? HttpResponse.json(db.current.me) : unauth())),
  http.post('*/auth/logout', () => {
    db.current.signedIn = false
    if (typeof document !== 'undefined') document.cookie = 'hangar_mock=out; path=/'
    return noContent()
  }),

  // Products
  http.get(`${A}/products`, guard('viewer', () => HttpResponse.json({ items: db.current.products.map(outProduct) }))),
  http.post(
    `${A}/products`,
    guard('admin', async ({ request }) => {
      const b = (await request.json()) as { slug?: string; name?: string; description?: string }
      if (!b.slug || !SLUG.test(b.slug)) return err(400, 'bad_slug', 'Slug must match [a-z0-9][a-z0-9-]{0,62}.')
      if (product(b.slug)) return err(409, 'exists', `A product called ${b.slug} already exists.`)
      const p: MProduct = {
        slug: b.slug,
        name: b.name || b.slug,
        description: b.description ?? '',
        install_key_hash: null,
        platforms: [{ slug: 'any', name: 'Any' }],
        channels: ['stable', 'beta'].map((s) => ({
          slug: s,
          name: s[0]!.toUpperCase() + s.slice(1),
          current: null,
          previous: null,
          bases: [],
          published_at: null,
          published_by: null,
          rollout_percent: 100,
        })),
        releases: [],
        history: [],
        installs: [],
      }
      db.current.products.push(p)
      audit('product.create', p.slug, undefined, { slug: p.slug, name: p.name })
      return HttpResponse.json(outProduct(p), { status: 201 })
    }),
  ),
  http.get(
    `${A}/products/:p`,
    guard('viewer', ({ params }) => {
      const p = product(params.p)
      if (!p) return err(404, 'not_found', `No product called ${String(params.p)}.`)
      return HttpResponse.json(outProduct(p))
    }),
  ),
  http.patch(
    `${A}/products/:p`,
    guard('admin', async ({ params, request }) => {
      const p = product(params.p)
      if (!p) return err(404, 'not_found', 'No such product.')
      const b = (await request.json()) as { name?: string; description?: string }
      const before = { name: p.name, description: p.description }
      if (b.name !== undefined) p.name = b.name
      if (b.description !== undefined) p.description = b.description
      audit('product.update', p.slug, before, { name: p.name, description: p.description })
      return HttpResponse.json(outProduct(p))
    }),
  ),
  http.delete(
    `${A}/products/:p`,
    guard('admin', ({ params }) => {
      const p = product(params.p)
      if (!p) return err(404, 'not_found', 'No such product.')
      if (p.releases.some((r) => r.state !== 'draft'))
        return err(409, 'has_releases', 'A product with published releases can’t be deleted.')
      db.current.products = db.current.products.filter((x) => x !== p)
      audit('product.delete', p.slug)
      return noContent()
    }),
  ),

  // Platforms
  http.get(
    `${A}/products/:p/platforms`,
    guard('viewer', ({ params }) => {
      const p = product(params.p)
      if (!p) return err(404, 'not_found', 'No such product.')
      return HttpResponse.json({ items: p.platforms })
    }),
  ),
  http.post(
    `${A}/products/:p/platforms`,
    guard('admin', async ({ params, request }) => {
      const p = product(params.p)
      if (!p) return err(404, 'not_found', 'No such product.')
      const b = (await request.json()) as { slug?: string; name?: string }
      if (!b.slug || !SLUG.test(b.slug)) return err(400, 'bad_slug', 'Invalid platform slug.')
      if (p.platforms.some((x) => x.slug === b.slug)) return err(409, 'exists', `Platform ${b.slug} already exists.`)
      const pl = { slug: b.slug, name: b.name || b.slug }
      p.platforms.push(pl)
      audit('platform.create', `${p.slug}/${pl.slug}`, undefined, pl)
      return HttpResponse.json(pl, { status: 201 })
    }),
  ),
  http.delete(
    `${A}/products/:p/platforms/:pl`,
    guard('admin', ({ params }) => {
      const p = product(params.p)
      if (!p) return err(404, 'not_found', 'No such product.')
      if (p.releases.some((r) => r.artifacts.some((a) => a.platform === params.pl)))
        return err(409, 'in_use', `Files in some releases use ${String(params.pl)}.`)
      p.platforms = p.platforms.filter((x) => x.slug !== params.pl)
      audit('platform.delete', `${p.slug}/${String(params.pl)}`)
      return noContent()
    }),
  ),

  // Channels
  http.get(
    `${A}/products/:p/channels`,
    guard('viewer', ({ params }) => {
      const p = product(params.p)
      if (!p) return err(404, 'not_found', `No product called ${String(params.p)}.`)
      return HttpResponse.json({ items: p.channels.map((c) => outChannel(p, c)) })
    }),
  ),
  http.post(
    `${A}/products/:p/channels`,
    guard('admin', async ({ params, request }) => {
      const p = product(params.p)
      if (!p) return err(404, 'not_found', 'No such product.')
      const b = (await request.json()) as { slug?: string; name?: string }
      if (!b.slug || !SLUG.test(b.slug)) return err(400, 'bad_slug', 'Invalid channel slug.')
      if (p.channels.some((c) => c.slug === b.slug)) return err(409, 'exists', `Channel ${b.slug} already exists.`)
      const c = { slug: b.slug, name: b.name || b.slug, current: null, previous: null, bases: [], published_at: null, published_by: null, rollout_percent: 100 }
      p.channels.push(c)
      audit('channel.create', `${p.slug}/${c.slug}`, undefined, c)
      return HttpResponse.json(outChannel(p, c), { status: 201 })
    }),
  ),
  http.delete(
    `${A}/products/:p/channels/:c`,
    guard('admin', ({ params }) => {
      const p = product(params.p)
      const c = p?.channels.find((x) => x.slug === params.c)
      if (!p || !c) return err(404, 'not_found', 'No such channel.')
      if (c.current) return err(409, 'not_empty', 'Only an empty channel can be deleted.')
      p.channels = p.channels.filter((x) => x !== c)
      audit('channel.delete', `${p.slug}/${c.slug}`)
      return noContent()
    }),
  ),
  http.put(
    `${A}/products/:p/channels/:c/release`,
    guard('publisher', async ({ params, request }) => {
      const p = product(params.p)
      const c = p?.channels.find((x) => x.slug === params.c)
      if (!p || !c) return err(404, 'not_found', 'No such channel.')
      const b = (await request.json()) as { version?: string; allow_downgrade?: boolean; rollout_percent?: number }
      const r = release(p, b.version)
      if (!r) return err(404, 'not_found', `No release ${b.version}.`)
      if (r.state !== 'published')
        return err(409, 'not_published', `${r.version} is ${r.state}; only published releases can be put on a channel.`)
      const down = !!c.current && compare(r.version, c.current) < 0
      if (down && !b.allow_downgrade)
        return err(409, 'downgrade', `${c.slug} serves ${c.current}, which is newer than ${r.version}. Send allow_downgrade to move it back.`)
      const pct = b.rollout_percent ?? 100
      if (!Number.isInteger(pct) || pct < 1 || pct > 100) return err(400, 'bad_rollout', 'rollout_percent must be 1–100.')
      const before = { version: c.current }
      const refused = putOn(p, c, r.version, pct, down ? 'downgrade' : 'publish')
      if (refused) return refused
      audit('channel.set_release', `${p.slug}/${c.slug}`, before, { version: r.version, rollout_percent: pct })
      return HttpResponse.json(outChannel(p, c))
    }),
  ),
  http.patch(
    `${A}/products/:p/channels/:c/rollout`,
    guard('publisher', async ({ params, request }) => {
      const p = product(params.p)
      const c = p?.channels.find((x) => x.slug === params.c)
      if (!p || !c) return err(404, 'not_found', 'No such channel.')
      const pct = Number(((await request.json()) as { percent?: number }).percent)
      if (!Number.isInteger(pct) || pct < 1 || pct > 100) return err(400, 'bad_rollout', 'percent must be 1–100.')
      if (!c.current) return err(409, 'empty', 'The channel has no release to roll out.')
      if (!rollingOf(c) && pct < 100)
        return err(409, 'fully_rolled_out', `${c.current} is fully rolled out on ${c.slug}; it can’t be staged back down. Put another release on instead.`)
      const before = { percent: c.rollout_percent }
      if (pct === 100) makeBase(c, c.current)
      else c.rollout_percent = pct
      audit('channel.rollout', `${p.slug}/${c.slug}`, before, { percent: pct })
      return HttpResponse.json(outChannel(p, c))
    }),
  ),
  http.get(
    `${A}/products/:p/channels/:c/history`,
    guard('viewer', ({ params }) => {
      const p = product(params.p)
      if (!p) return err(404, 'not_found', 'No such product.')
      return HttpResponse.json({ items: p.history.filter((h) => h.channel === params.c) })
    }),
  ),

  // Releases
  http.get(
    `${A}/products/:p/releases`,
    guard('viewer', ({ params, request }) => {
      const p = product(params.p)
      if (!p) return err(404, 'not_found', `No product called ${String(params.p)}.`)
      const url = new URL(request.url)
      const st = url.searchParams.get('state')
      const list = [...p.releases]
        .filter((r) => !st || r.state === st)
        .sort(newestFirst)
        .map((r) => outRelease(p, r, false))
      return HttpResponse.json(page(list, url))
    }),
  ),
  http.post(
    `${A}/products/:p/releases`,
    guard('publisher', async ({ params, request }) => {
      const p = product(params.p)
      if (!p) return err(404, 'not_found', 'No such product.')
      const b = (await request.json()) as { version?: string; notes?: string; requires?: unknown }
      if (!b.version || !/^\d+\.\d+\.\d+/.test(b.version)) return err(400, 'bad_version', 'version must be semver.')
      if (b.requires !== undefined && !validRequires(b.requires)) return err(400, 'bad_requires', 'requires must map strings to strings.')
      if (release(p, b.version)) return err(409, 'exists', `Release ${b.version} already exists.`)
      const r: MRelease = {
        version: b.version,
        state: 'draft',
        notes: b.notes ?? '',
        requires: (b.requires as Record<string, string>) ?? {},
        created_at: now(),
        created_by: actor(),
        published_at: null,
        yanked_at: null,
        yank_reason: null,
        artifacts: [],
      }
      p.releases.push(r)
      audit('release.create', `${p.slug}@${r.version}`, undefined, { version: r.version, requires: r.requires })
      return HttpResponse.json(outRelease(p, r), { status: 201 })
    }),
  ),
  http.get(
    `${A}/products/:p/releases/:v`,
    guard('viewer', ({ params }) => {
      const p = product(params.p)
      const r = p && release(p, params.v)
      if (!p || !r) return err(404, 'not_found', `No release ${String(params.v)}.`)
      return HttpResponse.json(outRelease(p, r))
    }),
  ),
  http.patch(
    `${A}/products/:p/releases/:v`,
    guard('publisher', async ({ params, request }) => {
      const p = product(params.p)
      const r = p && release(p, params.v)
      if (!p || !r) return err(404, 'not_found', 'No such release.')
      const b = (await request.json()) as { notes?: string; requires?: unknown }
      if (b.requires !== undefined) {
        if (!validRequires(b.requires)) return err(400, 'bad_requires', 'requires must map strings to strings.')
        if (r.state !== 'draft' && JSON.stringify(b.requires) !== JSON.stringify(r.requires))
          return err(409, 'not_draft', 'requires can only change while the release is a draft.')
      }
      const before = { notes: r.notes, requires: r.requires }
      if (b.notes !== undefined) r.notes = b.notes
      if (b.requires !== undefined && r.state === 'draft') r.requires = b.requires as Record<string, string>
      audit('release.update', `${p.slug}@${r.version}`, before, { notes: r.notes, requires: r.requires })
      return HttpResponse.json(outRelease(p, r))
    }),
  ),
  http.delete(
    `${A}/products/:p/releases/:v`,
    guard('publisher', ({ params }) => {
      const p = product(params.p)
      const r = p && release(p, params.v)
      if (!p || !r) return err(404, 'not_found', 'No such release.')
      if (r.state !== 'draft') return err(409, 'not_draft', 'Only drafts can be deleted.')
      p.releases = p.releases.filter((x) => x !== r)
      audit('release.delete', `${p.slug}@${r.version}`)
      return noContent()
    }),
  ),
  http.put(
    `${A}/products/:p/releases/:v/artifacts/:name`,
    guard('publisher', async ({ params, request }) => {
      const p = product(params.p)
      const r = p && release(p, params.v)
      if (!p || !r) return err(404, 'not_found', 'No such release.')
      return upload(p, r, String(params.name), await request.arrayBuffer(), request.headers, request.headers.get('Content-Type') ?? '')
    }),
  ),
  http.post(
    `${A}/products/:p/releases/:v/artifacts/:name/form`,
    guard('publisher', async ({ params, request }) => {
      const p = product(params.p)
      const r = p && release(p, params.v)
      if (!p || !r) return err(404, 'not_found', 'No such release.')
      const f = (await request.formData()).get('file')
      if (!(f instanceof Blob)) return err(400, 'no_file', 'Missing the file field.')
      return upload(p, r, String(params.name), await f.arrayBuffer(), request.headers, f.type)
    }),
  ),
  http.delete(
    `${A}/products/:p/releases/:v/artifacts/:name`,
    guard('publisher', ({ params }) => {
      const p = product(params.p)
      const r = p && release(p, params.v)
      if (!p || !r) return err(404, 'not_found', 'No such release.')
      if (r.state !== 'draft') return err(409, 'not_draft', 'Files can only change while the release is a draft.')
      r.artifacts = r.artifacts.filter((a) => a.name !== params.name)
      audit('artifact.delete', `${p.slug}@${r.version}/${String(params.name)}`)
      return noContent()
    }),
  ),
  http.post(
    `${A}/products/:p/releases/:v/publish`,
    guard('publisher', ({ params }) => {
      const p = product(params.p)
      const r = p && release(p, params.v)
      if (!p || !r) return err(404, 'not_found', 'No such release.')
      if (r.state !== 'draft') return err(409, 'not_draft', `${r.version} is already ${r.state}.`)
      if (!r.artifacts.some((a) => a.role === 'installable'))
        return err(409, 'installable_required', 'A release needs at least one installable file.')
      r.state = 'published'
      r.published_at = now()
      r.published_by = actor()
      audit('release.publish', `${p.slug}@${r.version}`, { state: 'draft' }, { state: 'published' })
      return HttpResponse.json(outRelease(p, r))
    }),
  ),
  http.post(
    `${A}/products/:p/releases/:v/yank`,
    guard('publisher', async ({ params, request }) => {
      const p = product(params.p)
      const r = p && release(p, params.v)
      if (!p || !r) return err(404, 'not_found', 'No such release.')
      const b = (await request.json()) as { reason?: string; promote_rolling?: boolean }
      if (!b.reason?.trim()) return err(400, 'reason_required', 'A reason is required.')
      if (r.state !== 'published') return err(409, 'not_published', `${r.version} is ${r.state}.`)
      const v = r.version
      const usable = (x: string) => x !== v && release(p, x)?.state === 'published'
      const earlierBase = (c: MChannel) => {
        const i = c.bases.lastIndexOf(v)
        return [...(i < 0 ? c.bases : c.bases.slice(0, i))].reverse().find(usable) ?? null
      }
      // §13.3: refuse before changing anything if a rollout would lose its base.
      const stuck = p.channels.filter((c) => rollingOf(c) && rollingOf(c) !== v && c.previous === v && !earlierBase(c))
      if (stuck.length && !b.promote_rolling)
        return err(
          409,
          'rollout_needs_base',
          `${v} is the base of ${stuck.map((c) => c.slug).join(', ')} while ${stuck.map((c) => rollingOf(c)).join(', ')} rolls out, and there is no earlier base to fall back to. Send promote_rolling to roll it out to everyone instead.`,
        )
      const was = channelsOf(p, v)
      r.state = 'yanked'
      r.yanked_at = now()
      r.yank_reason = b.reason.trim()
      for (const c of p.channels) {
        const rolling = rollingOf(c)
        const before = c.current
        if (rolling === v) {
          makeBase(c, c.previous) // the rollout ends; everyone gets the base
        } else if (rolling && c.previous === v) {
          const prev = earlierBase(c)
          if (prev) c.previous = prev
          else makeBase(c, rolling) // promote_rolling
        } else if (!rolling && c.current === v) {
          makeBase(c, earlierBase(c))
        } else continue
        c.bases = c.bases.filter((x) => x !== v)
        if (c.current !== before) record(p, c.slug, c.current, before, c.current ? 'fallback' : 'cleared')
        else record(p, c.slug, c.current, v, 'fallback')
      }
      audit('release.yank', `${p.slug}@${r.version}`, { state: 'published', channels: was }, { state: 'yanked', reason: r.yank_reason })
      return HttpResponse.json(outRelease(p, r))
    }),
  ),

  // §13.5 installs
  http.get(
    `${A}/products/:p/installs`,
    guard('viewer', ({ params, request }) => {
      const p = product(params.p)
      if (!p) return err(404, 'not_found', 'No such product.')
      const u = new URL(request.url)
      const g = (k: string) => u.searchParams.get(k)
      const within = g('seen_within')
      const ms = within ? ({ '1h': 3600e3, '24h': 86400e3, '7d': 7 * 86400e3, '30d': 30 * 86400e3 } as Record<string, number>)[within] : undefined
      const q = g('q')?.toLowerCase()
      const list = p.installs
        .filter((d) => !g('channel') || effective(p, d).channel === g('channel'))
        .filter((d) => !g('version') || d.version === g('version'))
        .filter((d) => !g('platform') || d.platform === g('platform'))
        .filter((d) => !g('tag') || d.tags.includes(g('tag')!))
        .filter((d) => !ms || Date.now() - Date.parse(d.last_seen) <= ms)
        .filter((d) => !q || `${d.install_id} ${d.name}`.toLowerCase().includes(q))
        .sort((a, b) => Date.parse(b.last_seen) - Date.parse(a.last_seen))
        .map((d) => outInstall(p, d))
      return HttpResponse.json(page(list, u))
    }),
  ),
  http.post(
    `${A}/products/:p/installs/bulk`,
    guard('publisher', async ({ params, request }) => {
      const p = product(params.p)
      if (!p) return err(404, 'not_found', 'No such product.')
      const b = (await request.json()) as { ids?: string[]; set?: Record<string, unknown> }
      const set = b.set ?? {}
      if (set.assigned_channel && !p.channels.some((c) => c.slug === set.assigned_channel))
        return err(400, 'bad_channel', `No channel ${String(set.assigned_channel)}.`)
      if (set.pinned_version && !release(p, set.pinned_version))
        return err(400, 'bad_version', `No release ${String(set.pinned_version)}.`)
      let n = 0
      for (const d of p.installs.filter((x) => b.ids?.includes(x.install_id))) {
        if ('assigned_channel' in set) d.assigned_channel = (set.assigned_channel as string | null) ?? null
        if ('pinned_version' in set) d.pinned_version = (set.pinned_version as string | null) ?? null
        if (Array.isArray(set.add_tags)) d.tags = [...new Set([...d.tags, ...(set.add_tags as string[])])]
        if (Array.isArray(set.remove_tags)) d.tags = d.tags.filter((t) => !(set.remove_tags as string[]).includes(t))
        n++
      }
      audit('install.bulk', `${p.slug}/installs`, undefined, { ids: b.ids, set })
      return HttpResponse.json({ updated: n })
    }),
  ),
  http.get(
    `${A}/products/:p/installs/:id`,
    guard('viewer', ({ params }) => {
      const p = product(params.p)
      const d = p?.installs.find((x) => x.install_id === params.id)
      if (!p || !d) return err(404, 'not_found', `No install ${String(params.id)}.`)
      return HttpResponse.json(outInstall(p, d, true))
    }),
  ),
  http.patch(
    `${A}/products/:p/installs/:id`,
    guard('publisher', async ({ params, request }) => {
      const p = product(params.p)
      const d = p?.installs.find((x) => x.install_id === params.id)
      if (!p || !d) return err(404, 'not_found', 'No such install.')
      const b = (await request.json()) as Partial<MInstall>
      if (b.assigned_channel && !p.channels.some((c) => c.slug === b.assigned_channel)) return err(400, 'bad_channel', 'No such channel.')
      if (b.pinned_version && !release(p, b.pinned_version)) return err(400, 'bad_version', 'No such release.')
      const before = { name: d.name, tags: d.tags, assigned_channel: d.assigned_channel, pinned_version: d.pinned_version }
      if (b.name !== undefined) d.name = b.name
      if (b.tags !== undefined) d.tags = b.tags
      if ('assigned_channel' in b) d.assigned_channel = b.assigned_channel ?? null
      if ('pinned_version' in b) d.pinned_version = b.pinned_version ?? null
      audit('install.update', `${p.slug}/${d.install_id}`, before, b)
      return HttpResponse.json(outInstall(p, d, true))
    }),
  ),
  http.delete(
    `${A}/products/:p/installs/:id`,
    guard('admin', ({ params }) => {
      const p = product(params.p)
      if (!p) return err(404, 'not_found', 'No such product.')
      p.installs = p.installs.filter((d) => d.install_id !== params.id)
      audit('install.delete', `${p.slug}/${String(params.id)}`)
      return noContent()
    }),
  ),
  http.post(
    `${A}/products/:p/install-key`,
    guard('admin', ({ params }) => {
      const p = product(params.p)
      if (!p) return err(404, 'not_found', 'No such product.')
      const bytes = crypto.getRandomValues(new Uint8Array(24))
      const key = 'hgi_' + Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
      p.install_key_hash = 'sha256:mock'
      audit('product.install_key_rotate', p.slug)
      return HttpResponse.json({ key }, { status: 201 })
    }),
  ),
  http.delete(
    `${A}/products/:p/install-key`,
    guard('admin', ({ params }) => {
      const p = product(params.p)
      if (!p) return err(404, 'not_found', 'No such product.')
      p.install_key_hash = null
      audit('product.install_key_remove', p.slug)
      return noContent()
    }),
  ),

  http.get(`${A}/audit`, guard('admin', ({ request }) => HttpResponse.json(page(db.current.audit, new URL(request.url))))),
]
