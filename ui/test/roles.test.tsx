// SPDX-License-Identifier: MIT
import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { can, normalizeRole, topRole } from '../src/auth/roles'
import { db } from '../mock/db'
import { renderApp } from './render'

describe('role names', () => {
  it('accepts bare and prefixed names and ranks them', () => {
    expect(normalizeRole('hangar:publisher')).toBe('publisher')
    expect(normalizeRole('admin')).toBe('admin')
    expect(normalizeRole('hangar:unknown')).toBeNull()
    expect(can.publish({ roles: ['hangar:viewer'] })).toBe(false)
    expect(can.publish({ roles: ['hangar:viewer', 'acme:admin'] })).toBe(true)
    expect(topRole({ roles: [] })).toBeNull()
  })
})

describe('role-aware UI', () => {
  it('viewers see releases and channels but no actions', async () => {
    renderApp('/p/acme-thermostat', { roles: ['hangar:viewer'] })
    const stable = await screen.findByTestId('channel-stable')
    expect(within(stable).getByText('0.2.0')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /New release/ })).toBeNull()
    expect(within(stable).queryByRole('button', { name: /Promote|Change/ })).toBeNull()
    expect(screen.queryByRole('slider')).toBeNull()
    expect(screen.queryByRole('link', { name: 'Audit log' })).toBeNull()
    expect(screen.queryByRole('link', { name: 'Settings' })).toBeNull()
  })

  it('viewers get no yank or put-on-channel on a release, and no editor', async () => {
    renderApp('/p/acme-thermostat/releases/0.2.0', { roles: ['hangar:viewer'] })
    expect(await screen.findByRole('heading', { level: 1, name: '0.2.0' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Yank' })).toBeNull()
    expect(screen.queryByRole('button', { name: /Put on channel/ })).toBeNull()
  })

  it('viewers are told the editor is for publishers', async () => {
    renderApp('/p/acme-thermostat/releases/new', { roles: ['hangar:viewer'] })
    expect(await screen.findByText('Publishers only')).toBeInTheDocument()
  })

  it('publishers can act but not administer', async () => {
    renderApp('/p/acme-thermostat', { roles: ['hangar:publisher'] })
    const beta = await screen.findByTestId('channel-beta')
    expect(within(beta).getByRole('button', { name: /Promote/ })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /New release/ })).toBeInTheDocument()
    expect(within(beta).getByRole('slider', { name: /Rollout/ })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Settings' })).toBeNull()
  })

  it('admins see the admin pages; others get a designed refusal', async () => {
    renderApp('/admin/audit', { roles: ['hangar:publisher'] })
    expect(await screen.findByText('Administrators only')).toBeInTheDocument()
  })

  it('admins see the audit log', async () => {
    renderApp('/admin/audit', { roles: ['hangar:admin'] })
    expect(await screen.findByRole('cell', { name: 'release.yank' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Settings' })).toBeInTheDocument()
  })

  it('sends signed-out users to sign in with the provider name', async () => {
    db.current.signedIn = false
    renderApp('/p/acme-thermostat')
    const link = await screen.findByRole('link', { name: 'Sign in with Gatehouse' })
    expect(link).toHaveAttribute('href', '/auth/login?return_to=%2Fp%2Facme-thermostat')
  })

  it('shows API errors as {error, message}', async () => {
    renderApp('/p/nope', { roles: ['hangar:viewer'] })
    expect(await screen.findByText('Not found')).toBeInTheDocument()
    expect(screen.getByText('No product called nope.')).toBeInTheDocument()
  })
})
