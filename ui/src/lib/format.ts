// SPDX-License-Identifier: MIT

export function bytes(n: number): string {
  if (!Number.isFinite(n)) return '—'
  if (n < 1024) return `${n} B`
  const units = ['KiB', 'MiB', 'GiB']
  let v = n / 1024
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v < 10 ? v.toFixed(1) : Math.round(v)} ${units[i]}`
}

export function dateTime(iso?: string | null): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })
}

export function relative(iso?: string | null, now = Date.now()): string {
  if (!iso) return '—'
  const t = new Date(iso).getTime()
  if (Number.isNaN(t)) return iso
  const s = Math.round((t - now) / 1000)
  const rtf = new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' })
  const abs = Math.abs(s)
  if (abs < 60) return rtf.format(s, 'second')
  if (abs < 3600) return rtf.format(Math.round(s / 60), 'minute')
  if (abs < 86400) return rtf.format(Math.round(s / 3600), 'hour')
  if (abs < 86400 * 30) return rtf.format(Math.round(s / 86400), 'day')
  return dateTime(iso)
}

export const shortSha = (h: string) => (h.length > 16 ? `${h.slice(0, 8)}…${h.slice(-8)}` : h)

const EXTRA_EXT = ['elf', 'map', 'pdb', 'sym', 'dsym', 'dbg', 'debug', 'sha256', 'sig', 'asc', 'txt', 'md', 'json']

/** Default role for a dropped file (§2: at most one installable per platform). */
export function guessRole(name: string, platformHasInstallable: boolean): 'installable' | 'extra' {
  const ext = name.toLowerCase().split('.').pop() ?? ''
  if (EXTRA_EXT.includes(ext)) return 'extra'
  return platformHasInstallable ? 'extra' : 'installable'
}

/** Default platform for a dropped file: the only one, or one whose slug is in the name, else `any`. */
export function guessPlatform(name: string, platforms: string[]): string {
  const real = platforms.filter((p) => p !== 'any')
  if (platforms.length === 1) return platforms[0]!
  const lower = name.toLowerCase()
  const hit = [...real].sort((a, b) => b.length - a.length).find((p) => lower.includes(p))
  if (hit) return hit
  return platforms.includes('any') ? 'any' : (platforms[0] ?? 'any')
}
