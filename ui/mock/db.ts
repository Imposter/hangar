// SPDX-License-Identifier: MIT
//
// In-memory state for the mock API, seeded with a believable fleet. It implements the
// rules of docs/spec.md closely enough to exercise the UI: release states, channel
// fallback on yank, downgrade refusal, staged rollouts (§13.3, fnv1a64) and the effective
// release of an install (§13.2).

import { compare } from '../src/lib/semver'

export interface MActor {
  sub: string
  name: string
}
export interface MArtifact {
  name: string
  platform: string
  role: 'installable' | 'extra'
  size: number
  sha256: string
  content_type: string
}
export interface MRelease {
  version: string
  state: 'draft' | 'published' | 'yanked'
  notes: string
  requires: Record<string, string>
  created_at: string
  created_by: MActor
  published_at: string | null
  published_by?: MActor
  yanked_at: string | null
  yank_reason: string | null
  artifacts: MArtifact[]
}
export interface MPublication {
  channel: string
  version: string
  previous_version: string | null
  at: string
  by: MActor
  action: string
}
/**
 * §13.3: a channel is a base (the last release that reached 100 %) plus, during a staged
 * rollout, a rolling release. Like the backend: at 100 % `current` is the base and
 * `previous` is null; below 100 % `current` is rolling and `previous` is the base (null if
 * the channel was empty when the rollout started). `bases` records every base, oldest
 * first, for the yank fallback.
 */
export interface MChannel {
  slug: string
  name: string
  current: string | null
  previous: string | null
  bases: string[]
  published_at: string | null
  published_by: MActor | null
  rollout_percent: number
}
export interface MInstallEvent {
  at: string
  kind: 'checkin' | 'report'
  version: string | null
  result: string | null
  detail: string | null
  channel: string | null
  platform: string | null
}
export interface MInstall {
  install_id: string
  platform: string | null
  name: string
  tags: string[]
  requested_channel: string | null
  assigned_channel: string | null
  pinned_version: string | null
  version: string | null
  facts: Record<string, string>
  first_seen: string
  last_seen: string
  last_ip: string
  last_result: 'ok' | 'failed' | 'rolled_back' | 'none'
  last_result_version: string | null
  last_result_at: string | null
  history: MInstallEvent[]
}
export interface MProduct {
  slug: string
  name: string
  description: string
  install_key_hash: string | null
  platforms: { slug: string; name: string }[]
  channels: MChannel[]
  releases: MRelease[]
  history: MPublication[]
  installs: MInstall[]
}
export interface MAudit {
  id: string
  at: string
  actor: MActor
  action: string
  target: string
  before?: unknown
  after?: unknown
}

export interface MockDb {
  me: { sub: string; name: string; email: string; roles: string[]; csrf_token: string }
  signedIn: boolean
  provider: string
  products: MProduct[]
  audit: MAudit[]
  now: number
  /** GET /api/v1/info upload limits (§8.1). Tests shrink them to exercise chunking. */
  limits: { max_upload: number; single_put_max: number; part_size_min: number; part_size_max: number }
  /** Chunked uploads in progress, by id. */
  uploads: Record<string, MUpload>
}

export interface MUpload {
  id: string
  product: string
  version: string
  name: string
  platform: string
  role: 'installable' | 'extra'
  size: number
  sha256: string | null
  content_type: string
  parts: Uint8Array[]
  received: number
  next: number
}

const H = 3600_000
const D = 24 * H

function hex(seed: string): string {
  // Deterministic fake SHA-256 for seed artifacts.
  let h = 2166136261
  let out = ''
  for (let i = 0; out.length < 64; i++) {
    h ^= seed.charCodeAt(i % seed.length) + i
    h = Math.imul(h, 16777619) >>> 0
    out += h.toString(16).padStart(8, '0')
  }
  return out.slice(0, 64)
}

/** FNV-1a 64-bit, as §13.3 specifies for rollout bucketing. */
export function fnv1a64(s: string): bigint {
  let h = 0xcbf29ce484222325n
  const bytes = new TextEncoder().encode(s)
  for (const b of bytes) {
    h ^= BigInt(b)
    h = (h * 0x100000001b3n) & 0xffffffffffffffffn
  }
  return h
}

export function inRollout(installId: string, version: string, percent: number): boolean {
  if (percent >= 100) return true
  return Number(fnv1a64(`${installId}/${version}`) % 10000n) < percent * 100
}

export function effective(p: MProduct, d: MInstall) {
  let pinInvalid = false
  if (d.pinned_version) {
    const r = p.releases.find((x) => x.version === d.pinned_version)
    if (r && r.state === 'published') {
      return { channel: d.assigned_channel ?? d.requested_channel ?? 'stable', version: r.version, pinInvalid, inRollout: true }
    }
    pinInvalid = true
  }
  const slug = d.assigned_channel ?? d.requested_channel ?? 'stable'
  const c = p.channels.find((x) => x.slug === slug)
  if (!c || !c.current) return { channel: slug, version: null, pinInvalid, inRollout: false }
  const inside = inRollout(d.install_id, c.current, c.rollout_percent)
  return { channel: slug, version: inside ? c.current : c.previous, pinInvalid, inRollout: inside }
}


const people = {
  alex: { sub: 'u-1001', name: 'Alex Example' },
  ci: { sub: 'client:github-actions', name: 'GitHub Actions' },
  sam: { sub: 'u-1002', name: 'Sam Okafor' },
}

function deviceFiles(version: string, size: number): MArtifact[] {
  return [
    { name: `thermostat-${version}.bin`, platform: 'esp32s3', role: 'installable', size, sha256: hex(`bin-${version}`), content_type: 'application/octet-stream' },
    { name: 'thermostat.elf', platform: 'esp32s3', role: 'extra', size: size * 3 + 4096, sha256: hex(`elf-${version}`), content_type: 'application/octet-stream' },
  ]
}

function desktopFiles(version: string): MArtifact[] {
  return [
    { name: `Acme-${version}-setup.exe`, platform: 'windows-x64', role: 'installable', size: 88_412_160, sha256: hex(`win-${version}`), content_type: 'application/vnd.microsoft.portable-executable' },
    { name: `Acme-${version}-arm64.dmg`, platform: 'macos-arm64', role: 'installable', size: 102_334_976, sha256: hex(`mac-${version}`), content_type: 'application/x-apple-diskimage' },
    { name: `acme_${version}_amd64.AppImage`, platform: 'linux-amd64', role: 'installable', size: 97_001_472, sha256: hex(`lin-${version}`), content_type: 'application/octet-stream' },
    { name: 'SHA256SUMS', platform: 'any', role: 'extra', size: 312, sha256: hex(`sums-${version}`), content_type: 'text/plain' },
  ]
}

export function seed(now = Date.now()): MockDb {
  const t = (ago: number) => new Date(now - ago).toISOString()
  const rel = (
    version: string,
    state: MRelease['state'],
    ago: number,
    notes: string,
    by: MActor = people.ci,
    extra: Partial<MRelease> = {},
  ): MRelease => ({
    version,
    state,
    notes,
    requires: { hw: '>=B' },
    created_at: t(ago + H),
    created_by: by,
    published_at: state === 'draft' ? null : t(ago),
    published_by: state === 'draft' ? undefined : by,
    yanked_at: null,
    yank_reason: null,
    artifacts: deviceFiles(version, 1_400_000 + version.length * 13_337),
    ...extra,
  })

  const thermostatReleases: MRelease[] = [
    rel('0.4.0', 'draft', 2 * H, '## 0.4.0\n\n- Updates over Wi-Fi through Hangar\n- Holiday schedules\n', people.alex, {
      artifacts: [],
    }),
    rel(
      '0.3.0-beta.2',
      'published',
      1 * D,
      '## 0.3.0-beta.2\n\n- Fixes the schedule after a daylight-saving change\n- New heating curve with less overshoot\n\n| Mode | Hysteresis |\n|---|---|\n| Comfort | 0.3 °C |\n| Eco | 0.8 °C |\n',
    ),
    rel('0.3.0-beta.1', 'yanked', 3 * D, '## 0.3.0-beta.1\n\n- First beta of the new heating curve', people.ci, {
      yanked_at: t(2 * D),
      yank_reason: 'Heating stayed on past the set point on some boards.',
    }),
    rel(
      '0.2.0',
      'published',
      9 * D,
      '## 0.2.0\n\n- Smoother screen transitions\n- Away mode from the app\n- The temperature shows straight after start-up',
      people.alex,
    ),
    rel('0.1.0', 'published', 30 * D, '## 0.1.0\n\nFirst release.', people.alex, { requires: {} }),
  ]
  const thermostatHistory: MPublication[] = [
    { channel: 'beta', version: '0.3.0-beta.2', previous_version: '0.2.0', at: t(1 * D), by: people.ci, action: 'publish' },
    { channel: 'beta', version: '0.2.0', previous_version: '0.3.0-beta.1', at: t(2 * D), by: people.alex, action: 'fallback' },
    { channel: 'beta', version: '0.3.0-beta.1', previous_version: '0.2.0', at: t(3 * D), by: people.ci, action: 'publish' },
    { channel: 'stable', version: '0.2.0', previous_version: '0.1.0', at: t(8 * D), by: people.alex, action: 'promote' },
    { channel: 'beta', version: '0.2.0', previous_version: '0.1.0', at: t(9 * D), by: people.alex, action: 'publish' },
    { channel: 'stable', version: '0.1.0', previous_version: null, at: t(30 * D), by: people.alex, action: 'publish' },
    { channel: 'beta', version: '0.1.0', previous_version: null, at: t(30 * D), by: people.alex, action: 'publish' },
  ]

  const installs: MInstall[] = []
  const names = ['Kitchen', 'Bedroom', 'Office', 'Workshop', 'Garage', 'Nursery', 'Lab bench', 'Living room']
  for (let i = 0; i < 24; i++) {
    const h2 = (n: number) => (n & 0xff).toString(16).padStart(2, '0')
    const mac = `f4:12:fa:${h2(0x20 + i)}:${h2(0x9c + i * 7)}:${h2(0x10 + i * 11)}`
    const beta = i % 4 === 0
    const ver = beta ? (i % 8 === 0 ? '0.3.0-beta.2' : '0.2.0') : i % 5 === 0 ? '0.1.0' : '0.2.0'
    const seen = i === 7 ? 6 * D : i === 13 ? 2 * D : ((i * 17) % 50) * 60_000 + 30_000
    const failed = i === 9
    const ch = beta ? 'beta' : 'stable'
    installs.push({
      install_id: mac,
      platform: 'esp32s3',
      name: i < names.length ? names[i]! : '',
      tags: i % 3 === 0 ? ['lab'] : i % 3 === 1 ? ['home'] : [],
      requested_channel: ch,
      assigned_channel: i === 5 ? 'beta' : null,
      pinned_version: i === 11 ? '0.1.0' : null,
      version: ver,
      facts: { hw: i % 6 === 0 ? 'A' : 'B', board: 'acme-tb2' },
      first_seen: t(28 * D - i * H),
      last_seen: t(seen),
      last_ip: '203.0.113.0/24',
      last_result: failed ? 'failed' : i % 2 ? 'ok' : 'none',
      last_result_version: failed ? '0.3.0-beta.2' : i % 2 ? ver : null,
      last_result_at: failed || i % 2 ? t(seen - 5 * 60_000) : null,
      history: [
        { at: t(seen), kind: 'checkin', version: ver, result: null, detail: null, channel: ch, platform: 'esp32s3' },
        ...(failed
          ? [{ at: t(seen + 5 * 60_000), kind: 'report' as const, version: '0.3.0-beta.2', result: 'failed', detail: 'hash mismatch after download', channel: ch, platform: 'esp32s3' }]
          : i % 2
            ? [{ at: t(seen + 5 * 60_000), kind: 'report' as const, version: ver, result: 'ok', detail: 'confirmed after a healthy start', channel: ch, platform: 'esp32s3' }]
            : []),
        { at: t(seen + 6 * H), kind: 'checkin', version: ver === '0.2.0' ? '0.1.0' : ver, result: null, detail: null, channel: ch, platform: 'esp32s3' },
      ],
    })
  }

  const desktopInstalls: MInstall[] = ['windows-x64', 'windows-x64', 'macos-arm64', 'linux-amd64', 'windows-x64'].map((pl, i) => ({
    install_id: `6f1c${i}e2a-4b7d-4c1e-9a0b-0c2d4e6f80${i}${i}`,
    platform: pl,
    name: '',
    tags: [],
    requested_channel: i === 4 ? 'beta' : 'stable',
    assigned_channel: null,
    pinned_version: null,
    version: i === 3 ? '2.3.0' : '2.4.1',
    facts: pl.startsWith('windows') ? { os: '10.0.22631' } : pl.startsWith('macos') ? { os: '15.2' } : { os: 'ubuntu-24.04' },
    first_seen: t(20 * D),
    last_seen: t((i + 1) * 3 * H),
    last_ip: '198.51.100.0/24',
    last_result: 'ok',
    last_result_version: '2.4.1',
    last_result_at: t(2 * D),
    history: [],
  }))

  // `previous` is the earlier base: the base under a rollout, else the one before current.
  const chan = (slug: string, current: string | null, previous: string | null, ago: number | null, by: MActor | null, rollout = 100): MChannel => ({
    slug,
    name: slug[0]!.toUpperCase() + slug.slice(1),
    current,
    previous: rollout < 100 ? previous : null,
    bases: [previous, rollout < 100 ? null : current].filter((x): x is string => !!x),
    published_at: ago === null ? null : t(ago),
    published_by: by,
    rollout_percent: rollout,
  })

  return {
    me: {
      sub: people.alex.sub,
      name: people.alex.name,
      email: 'alex@example.com',
      roles: ['hangar:admin'],
      csrf_token: 'mock-csrf-token',
    },
    signedIn: true,
    provider: 'Gatehouse',
    now,
    products: [
      {
        slug: 'acme-thermostat',
        name: 'Acme Thermostat',
        description: 'Wi-Fi thermostat',
        install_key_hash: null,
        platforms: [
          { slug: 'any', name: 'Any' },
          { slug: 'esp32s3', name: 'ESP32-S3' },
        ],
        channels: [chan('stable', '0.2.0', '0.1.0', 8 * D, people.alex), chan('beta', '0.3.0-beta.2', '0.2.0', 1 * D, people.ci, 25)],
        releases: thermostatReleases,
        history: thermostatHistory,
        installs,
      },
      {
        slug: 'acme-desktop',
        name: 'Acme Desktop',
        description: 'Desktop companion app',
        install_key_hash: 'sha256:seeded',
        platforms: [
          { slug: 'any', name: 'Any' },
          { slug: 'windows-x64', name: 'Windows (x64)' },
          { slug: 'macos-arm64', name: 'macOS (Apple silicon)' },
          { slug: 'linux-amd64', name: 'Linux (x86-64)' },
        ],
        channels: [chan('stable', '2.4.1', '2.3.0', 12 * D, people.sam), chan('beta', null, null, null, null), chan('nightly', '2.5.0-dev.7', '2.4.1', 5 * H, people.ci)],
        releases: [
          rel('2.5.0-dev.7', 'published', 5 * H, '- Nightly build', people.ci, { requires: {}, artifacts: desktopFiles('2.5.0-dev.7') }),
          rel('2.4.1', 'published', 12 * D, '## 2.4.1\n\n- Faster start-up\n- Fixes sign-in on macOS 15', people.sam, {
            requires: { os: '>=10.0.19045', min_from: '2.0.0' },
            artifacts: desktopFiles('2.4.1'),
          }),
          rel('2.3.0', 'published', 40 * D, '## 2.3.0\n\n- Dark mode', people.sam, { requires: {}, artifacts: desktopFiles('2.3.0') }),
        ],
        history: [
          { channel: 'nightly', version: '2.5.0-dev.7', previous_version: '2.4.1', at: t(5 * H), by: people.ci, action: 'publish' },
          { channel: 'stable', version: '2.4.1', previous_version: '2.3.0', at: t(12 * D), by: people.sam, action: 'publish' },
        ],
        installs: desktopInstalls,
      },
      {
        slug: 'garage-door',
        name: 'Garage door opener',
        description: '',
        install_key_hash: null,
        platforms: [{ slug: 'any', name: 'Any' }],
        channels: [chan('stable', null, null, null, null), chan('beta', null, null, null, null)],
        releases: [],
        history: [],
        installs: [],
      },
    ],
    limits: { max_upload: 2 * 1024 ** 3, single_put_max: 64 * 1024 ** 2, part_size_min: 1024 ** 2, part_size_max: 32 * 1024 ** 2 },
    uploads: {},
    audit: [
      { id: 'a5', at: t(1 * D), actor: people.ci, action: 'channel.set_release', target: 'acme-thermostat/beta', before: { version: '0.2.0' }, after: { version: '0.3.0-beta.2', rollout_percent: 25 } },
      { id: 'a4', at: t(1 * D + 60_000), actor: people.ci, action: 'release.publish', target: 'acme-thermostat@0.3.0-beta.2', before: { state: 'draft' }, after: { state: 'published' } },
      { id: 'a3', at: t(2 * D), actor: people.alex, action: 'release.yank', target: 'acme-thermostat@0.3.0-beta.1', before: { state: 'published', channels: ['beta'] }, after: { state: 'yanked', reason: 'Heating stayed on past the set point on some boards.' } },
      { id: 'a2', at: t(8 * D), actor: people.alex, action: 'channel.set_release', target: 'acme-thermostat/stable', before: { version: '0.1.0' }, after: { version: '0.2.0' } },
      { id: 'a1', at: t(30 * D), actor: people.alex, action: 'product.create', target: 'acme-thermostat', after: { slug: 'acme-thermostat', name: 'Acme Thermostat' } },
    ],
  }
}

export const db: { current: MockDb } = { current: seed() }
export const resetDb = (s?: Partial<MockDb>) => {
  db.current = { ...seed(), ...s }
  return db.current
}

export function newestFirst(a: MRelease, b: MRelease) {
  return compare(b.version, a.version)
}
