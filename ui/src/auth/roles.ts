// SPDX-License-Identifier: MIT
//
// Role checks for hiding or disabling actions. The server is the authority; this only
// keeps the UI from offering what will be refused.
//
// `/me` returns `roles[]`. Role names are configurable on the server (§5, default
// `hangar:viewer`, `hangar:publisher`, `hangar:admin`); the UI accepts either the bare
// names or anything ending in `:viewer` / `:publisher` / `:admin`. See ui/NOTES.md.

import type { Me, Role } from '../api/types'

const rank: Record<Role, number> = { viewer: 1, publisher: 2, admin: 3 }

export function normalizeRole(r: string): Role | null {
  const tail = r.split(':').pop()?.toLowerCase() ?? ''
  return tail in rank ? (tail as Role) : null
}

export function level(me: Pick<Me, 'roles'> | null | undefined): number {
  if (!me) return 0
  return Math.max(
    0,
    ...me.roles.map((r) => {
      const n = normalizeRole(r)
      return n ? rank[n] : 0
    }),
  )
}

export const can = {
  view: (me?: Pick<Me, 'roles'> | null) => level(me) >= rank.viewer,
  publish: (me?: Pick<Me, 'roles'> | null) => level(me) >= rank.publisher,
  admin: (me?: Pick<Me, 'roles'> | null) => level(me) >= rank.admin,
}

export function topRole(me?: Pick<Me, 'roles'> | null): Role | null {
  const l = level(me)
  return l >= 3 ? 'admin' : l === 2 ? 'publisher' : l === 1 ? 'viewer' : null
}
