// SPDX-License-Identifier: MIT
//
// Types for the publisher API (docs/spec.md §8). The spec names the endpoints and the
// main fields but not every response shape; where it is silent, these types are the UI's
// reading of it, and `normalize.ts` accepts the obvious variants. See ui/NOTES.md.

export type Role = 'viewer' | 'publisher' | 'admin'

export interface Me {
  sub: string
  name: string
  email: string
  roles: string[]
  csrf_token: string
}

export interface Actor {
  sub: string
  name: string
}

export interface CurrentRelease {
  version: string
  published_at?: string
  published_by?: Actor
}

export interface Channel {
  slug: string
  name: string
  current: CurrentRelease | null
  /** §13.3: share of installs offered the current release, 1–100. */
  rollout_percent: number
  /** The release installs outside the rollout keep (§13.3), when the server says. */
  previous_version?: string | null
  /** Installs on this channel, and how many of them run its current release, when the server says. */
  adoption?: { total: number; current: number } | null
}

export interface Product {
  slug: string
  name: string
  description: string
  channels?: Channel[]
  /** §13.5 "product summary counts". */
  stats?: InstallStats | null
  platforms?: Platform[]
  /** §13.1: whether install endpoints require X-Hangar-Install-Key. */
  install_key?: boolean
}

export interface Platform {
  slug: string
  name: string
}

export type ArtifactRole = 'installable' | 'extra'

/** §2: free string keys and values that Hangar stores and shows but never interprets. */
export type Requires = Record<string, string>

export interface InstallStats {
  total: number
  seen_24h: number
  by_version: Record<string, number>
  by_channel: Record<string, number>
  by_platform: Record<string, number>
}

export type InstallResult = 'ok' | 'failed' | 'rolled_back' | 'none'

export interface Install {
  install_id: string
  platform: string | null
  name: string
  tags: string[]
  requested_channel: string | null
  assigned_channel: string | null
  pinned_version: string | null
  version: string | null
  /** The last reported `req.*` facts, e.g. {"hw": "B"}. */
  facts: Record<string, string>
  first_seen: string | null
  last_seen: string | null
  last_ip: string | null
  last_result: InstallResult
  last_result_version: string | null
  last_result_at: string | null
  /** Computed by the server (§13.2). */
  effective_channel: string | null
  effective_version: string | null
  pin_invalid: boolean
  in_rollout?: boolean
  /** Server-computed "update pending", when it sends one. */
  update_pending?: boolean
  history: InstallEvent[]
}

export interface InstallEvent {
  at: string
  /** "checkin" (a manifest fetch) or "report". */
  kind: string
  version: string | null
  result: string | null
  detail: string | null
  channel: string | null
  platform: string | null
}

export interface InstallUpdate {
  name?: string
  tags?: string[]
  assigned_channel?: string | null
  pinned_version?: string | null
}

export interface BulkSet {
  assigned_channel?: string | null
  pinned_version?: string | null
  add_tags?: string[]
  remove_tags?: string[]
}

export interface InstallFilters {
  channel?: string
  version?: string
  platform?: string
  tag?: string
  seen_within?: string
  q?: string
}

export type ReleaseState = 'draft' | 'published' | 'yanked'

export interface Artifact {
  name: string
  platform: string
  role: ArtifactRole
  size: number
  sha256: string
  content_type: string
  /** Publisher-API download (works for drafts and yanked releases too), when the server gives one. */
  download_url?: string
}

export interface Publication {
  channel: string
  version: string
  previous_version?: string | null
  at: string
  by?: Actor
  /** e.g. "publish", "promote", "fallback" (after a yank). Free text. */
  action?: string
}

export interface Release {
  version: string
  state: ReleaseState
  notes: string
  requires: Requires
  created_at?: string
  created_by?: Actor
  published_at?: string | null
  published_by?: Actor
  yanked_at?: string | null
  yank_reason?: string | null
  artifacts: Artifact[]
  channels: string[]
  history: Publication[]
}

export interface Page<T> {
  items: T[]
  next_cursor?: string | null
}

export interface AuditEntry {
  id: string
  at: string
  actor: Actor
  action: string
  target: string
  before?: unknown
  after?: unknown
}

export interface ApiErrorBody {
  error: string
  message?: string
}
