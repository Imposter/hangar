// SPDX-License-Identifier: MIT
import { NavLink, Outlet, Link } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api, setCsrfToken } from '../api/client'
import { useMe } from '../auth/session'
import { can, topRole } from '../auth/roles'
import logo from '../assets/hangar.svg'

function initials(name: string) {
  const parts = name.trim().split(/\s+/).filter(Boolean)
  return ((parts[0]?.[0] ?? '?') + (parts.length > 1 ? (parts[parts.length - 1]?.[0] ?? '') : '')).toUpperCase()
}

export function Layout() {
  const me = useMe()
  const qc = useQueryClient()
  const [leaving, setLeaving] = useState(false)
  const role = topRole(me)

  async function signOut() {
    setLeaving(true)
    const next = await api.logout()
    setCsrfToken('')
    qc.clear()
    window.location.assign(next ?? '/sign-in')
  }

  return (
    <div className="shell">
      <header className="topbar">
        <div className="topbar-inner">
          <Link to="/" className="brand">
            <img src={logo} alt="" width={28} height={28} />
            Hangar
          </Link>
          <nav className="nav" aria-label="Main">
            <NavLink to="/" end>
              Products
            </NavLink>
            {can.admin(me) && <NavLink to="/admin/audit">Audit log</NavLink>}
            {can.admin(me) && <NavLink to="/admin/settings">Settings</NavLink>}
          </nav>
          <div className="user">
            <span className="avatar" aria-hidden="true">
              {initials(me.name || me.email || me.sub)}
            </span>
            <span className="user-name">
              {me.name || me.email || me.sub}
              <small>{role ? role[0]!.toUpperCase() + role.slice(1) : 'No role'}</small>
            </span>
            <button className="btn btn-sm" onClick={signOut} disabled={leaving}>
              Sign out
            </button>
          </div>
        </div>
      </header>
      <main className="main">
        <Outlet />
      </main>
    </div>
  )
}
