// SPDX-License-Identifier: MIT
//
// The spec fixes field names for the main objects but leaves some response envelopes open
// (paging, how a channel names its current release, the CSRF field). These helpers turn
// what the server sends into the types in `types.ts`, accepting the obvious variants, so
// the UI does not break if the backend picks a slightly different shape.

import type {
  Actor,
  Artifact,
  AuditEntry,
  Channel,
  CurrentRelease,
  Install,
  InstallEvent,
  InstallResult,
  InstallStats,
  Platform,
  Requires,
  Me,
  Page,
  Product,
  Publication,
  Release,
  ReleaseState,
} from './types'

type Obj = Record<string, unknown>

const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v)
const str = (v: unknown, d = ''): string => (typeof v === 'string' ? v : typeof v === 'number' ? String(v) : d)
const optStr = (v: unknown): string | undefined => (typeof v === 'string' && v !== '' ? v : undefined)
const arr = (v: unknown): unknown[] => (Array.isArray(v) ? v : [])
const num = (v: unknown): number => (typeof v === 'number' ? v : Number(v ?? 0) || 0)
const nul = (v: unknown): string | null => optStr(v) ?? null
const counts = (v: unknown): Record<string, number> => {
  if (Array.isArray(v)) {
    // [{version|channel|key, count}]
    return Object.fromEntries(
      v.filter(isObj).map((x) => [str(x.key ?? x.version ?? x.channel), num(x.count ?? x.n)]),
    )
  }
  return isObj(v) ? Object.fromEntries(Object.entries(v).map(([k, n]) => [k, num(n)])) : {}
}

export function actor(v: unknown, nameFallback?: unknown): Actor | undefined {
  if (isObj(v)) return { sub: str(v.sub), name: str(v.name ?? v.sub) }
  if (typeof v === 'string' && v) return { sub: v, name: str(nameFallback, v) }
  return undefined
}

export function me(v: unknown): Me {
  const o = isObj(v) ? v : {}
  return {
    sub: str(o.sub),
    name: str(o.name ?? o.sub),
    email: str(o.email),
    roles: arr(o.roles).map((r) => str(r)),
    csrf_token: str(o.csrf_token ?? o.csrf ?? o.csrfToken),
  }
}

function current(o: Obj): CurrentRelease | null {
  const c = o.current ?? o.release ?? o.current_release
  if (isObj(c)) {
    const version = str(c.version)
    if (!version) return null
    return {
      version,
      published_at: optStr(c.published_at ?? c.at ?? o.published_at),
      published_by: actor(c.published_by ?? c.by ?? o.published_by),
    }
  }
  if (typeof c === 'string' && c) {
    return { version: c, published_at: optStr(o.published_at), published_by: actor(o.published_by) }
  }
  if (typeof o.version === 'string' && o.version) {
    return { version: o.version, published_at: optStr(o.published_at), published_by: actor(o.published_by) }
  }
  return null
}

export function channel(v: unknown): Channel {
  const o = isObj(v) ? v : {}
  const slug = str(o.slug ?? o.channel)
  const rp = Number(o.rollout_percent ?? (isObj(o.rollout) ? o.rollout.percent : o.rollout) ?? 100)
  const ad = isObj(o.adoption) ? o.adoption : null
  return {
    slug,
    name: str(o.name, slug),
    current: current(o),
    rollout_percent: Number.isFinite(rp) && rp >= 1 && rp <= 100 ? rp : 100,
    previous_version: optStr(o.previous_version) ?? null,
    adoption: ad
      ? { total: num(ad.total ?? ad.installs), current: num(ad.current ?? ad.on_current ?? ad.installs_current) }
      : null,
  }
}

export function channels(v: unknown): Channel[] {
  const list = isObj(v) ? (v.items ?? v.channels) : v
  return arr(list).map(channel)
}

export function product(v: unknown): Product {
  const o = isObj(v) ? v : {}
  const slug = str(o.slug)
  return {
    slug,
    name: str(o.name, slug),
    description: str(o.description),
    channels: Array.isArray(o.channels) ? o.channels.map(channel) : undefined,
    stats: stats(o.stats ?? o.installs ?? o.install_stats),
    platforms: Array.isArray(o.platforms) ? o.platforms.map(platform) : undefined,
    install_key: Boolean(o.install_key ?? o.has_install_key ?? o.install_key_required ?? false),
  }
}

export function stats(v: unknown): InstallStats | null {
  if (!isObj(v)) return null
  return {
    total: num(v.total),
    seen_24h: num(v.seen_24h ?? v.seen_last_24h ?? v.active_24h),
    by_version: counts(v.by_version ?? v.per_version),
    by_channel: counts(v.by_channel ?? v.per_channel),
    by_platform: counts(v.by_platform ?? v.per_platform),
  }
}

export function products(v: unknown): Product[] {
  const list = isObj(v) ? (v.items ?? v.products) : v
  return arr(list).map(product)
}

export function artifact(v: unknown): Artifact {
  const o = isObj(v) ? v : {}
  return {
    name: str(o.name),
    platform: str(o.platform, 'any'),
    role: o.role === 'extra' ? 'extra' : 'installable',
    size: typeof o.size === 'number' ? o.size : Number(o.size ?? 0),
    sha256: str(o.sha256),
    content_type: str(o.content_type, 'application/octet-stream'),
    download_url: optStr(o.download_url),
  }
}

export function publication(v: unknown): Publication {
  const o = isObj(v) ? v : {}
  return {
    channel: str(o.channel),
    version: str(o.version),
    previous_version: optStr(o.previous_version ?? o.previous) ?? null,
    at: str(o.at ?? o.published_at ?? o.created_at),
    by: actor(o.by ?? o.actor ?? o.published_by),
    action: optStr(o.action),
  }
}

const states: ReleaseState[] = ['draft', 'published', 'yanked']

export function release(v: unknown): Release {
  const o = isObj(v) ? v : {}
  const st = str(o.state)
  const chans = arr(o.channels).map((c) => (isObj(c) ? str(c.slug ?? c.channel) : str(c)))
  return {
    version: str(o.version),
    state: (states as string[]).includes(st) ? (st as ReleaseState) : o.yanked_at ? 'yanked' : 'draft',
    notes: str(o.notes),
    requires: requires(o.requires),
    created_at: optStr(o.created_at),
    created_by: actor(o.created_by),
    published_at: optStr(o.published_at) ?? null,
    published_by: actor(o.published_by),
    yanked_at: optStr(o.yanked_at) ?? null,
    yank_reason: optStr(o.yank_reason ?? o.reason) ?? null,
    artifacts: arr(o.artifacts).map(artifact),
    channels: chans.filter(Boolean),
    history: arr(o.history).map(publication),
  }
}

export function page<T>(v: unknown, item: (x: unknown) => T, key: string): Page<T> {
  if (Array.isArray(v)) return { items: v.map(item), next_cursor: null }
  const o = isObj(v) ? v : {}
  const list = o.items ?? o[key] ?? o.data
  return { items: arr(list).map(item), next_cursor: optStr(o.next_cursor ?? o.cursor) ?? null }
}

export function audit(v: unknown): AuditEntry {
  const o = isObj(v) ? v : {}
  return {
    id: str(o.id),
    at: str(o.at ?? o.created_at ?? o.time),
    actor: actor(o.actor ?? o.sub, o.name) ?? { sub: '', name: 'system' },
    action: str(o.action),
    target: str(o.target ?? o.object),
    before: o.before,
    after: o.after,
  }
}

const results: InstallResult[] = ['ok', 'failed', 'rolled_back', 'none']

export function installEvent(v: unknown): InstallEvent {
  const o = isObj(v) ? v : {}
  return {
    at: str(o.at ?? o.time ?? o.created_at),
    kind: str(o.kind ?? o.type, o.result ? 'report' : 'checkin'),
    version: nul(o.version ?? o.current),
    result: nul(o.result),
    detail: nul(o.detail),
    channel: nul(o.channel ?? o.install_channel),
    platform: nul(o.platform),
  }
}

export function install(v: unknown): Install {
  const o = isObj(v) ? v : {}
  const lr = str(o.last_result, 'none')
  const eff = isObj(o.effective) ? o.effective : {}
  return {
    install_id: str(o.install_id ?? o.id),
    platform: nul(o.platform),
    name: str(o.name),
    tags: arr(o.tags).map((t) => str(t)).filter(Boolean),
    requested_channel: nul(o.requested_channel),
    assigned_channel: nul(o.assigned_channel),
    pinned_version: nul(o.pinned_version),
    version: nul(o.version),
    facts: requires(o.facts),
    first_seen: nul(o.first_seen),
    last_seen: nul(o.last_seen),
    last_ip: nul(o.last_ip),
    last_result: (results as string[]).includes(lr) ? (lr as InstallResult) : 'none',
    last_result_version: nul(o.last_result_version),
    last_result_at: nul(o.last_result_at),
    effective_channel: nul(o.effective_channel ?? eff.channel),
    effective_version: nul(o.effective_version ?? o.effective_release ?? eff.version),
    pin_invalid: Boolean(o.pin_invalid ?? eff.pin_invalid),
    in_rollout: typeof (o.in_rollout ?? eff.in_rollout) === 'boolean' ? Boolean(o.in_rollout ?? eff.in_rollout) : undefined,
    update_pending: typeof o.update_pending === 'boolean' ? o.update_pending : undefined,
    history: arr(o.history ?? o.events).map(installEvent),
  }
}

/** A string map; non-string values are shown as JSON. */
export function requires(v: unknown): Requires {
  if (!isObj(v)) return {}
  return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, typeof x === 'string' ? x : JSON.stringify(x)]))
}

export function platform(v: unknown): Platform {
  if (typeof v === 'string') return { slug: v, name: v }
  const o = isObj(v) ? v : {}
  const slug = str(o.slug)
  return { slug, name: str(o.name, slug) }
}

export function platforms(v: unknown): Platform[] {
  const list = isObj(v) ? (v.items ?? v.platforms) : v
  return arr(list).map(platform)
}
