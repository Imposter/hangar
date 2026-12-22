// SPDX-License-Identifier: MIT
import { screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { product, renderApp } from './render'

describe('installs', () => {
  it('flags installs that are behind, and bulk-moves the selection to a channel', async () => {
    const { user } = renderApp('/p/acme-thermostat/installs', { roles: ['hangar:publisher'] })
    const rows = await screen.findAllByTestId('install-row')
    expect(rows.length).toBe(24)
    expect(screen.getAllByText('update pending').length).toBeGreaterThan(0)
    await user.click(within(rows[0]!).getByRole('checkbox'))
    await user.click(within(rows[1]!).getByRole('checkbox'))
    const bar = screen.getByRole('toolbar', { name: 'Bulk actions' })
    expect(bar).toHaveTextContent('2 selected')
    await user.click(within(bar).getByRole('button', { name: 'Move to channel…' }))
    const dialog = screen.getByRole('dialog', { name: 'Move 2 installs to a channel' })
    await user.selectOptions(within(dialog).getByLabelText('Channel'), 'beta')
    await user.click(within(dialog).getByRole('button', { name: 'Apply' }))
    await screen.findByText('Updated 2 installs.')
    expect(product().installs.filter((i) => i.assigned_channel === 'beta').length).toBeGreaterThanOrEqual(2)
  })

  it('filters by platform from the URL', async () => {
    renderApp('/p/acme-desktop/installs?platform=windows-x64', { roles: ['hangar:viewer'] })
    await waitFor(() => expect(screen.getAllByTestId('install-row')).toHaveLength(3))
    expect(screen.queryByRole('checkbox')).toBeNull() // viewers can't bulk edit
  })

  it('shows facts and saves a pin on the install page', async () => {
    const id = product().installs[2]!.install_id
    const { user } = renderApp(`/p/acme-thermostat/installs/${encodeURIComponent(id)}`, { roles: ['hangar:publisher'] })
    const facts = await screen.findByTestId('facts')
    expect(facts).toHaveTextContent('hw')
    expect(facts).toHaveTextContent('acme-tb2')
    await user.selectOptions(screen.getByLabelText('Pin to version'), await screen.findByRole('option', { name: '0.1.0' }))
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await screen.findByText('Saved.')
    expect(product().installs[2]!.pinned_version).toBe('0.1.0')
  })

  it('rotating the install key shows it once', async () => {
    const { user } = renderApp('/admin/settings', { roles: ['hangar:admin'] })
    const section = await screen.findByRole('region', { name: 'Acme Thermostat' })
    expect(within(section).getByText(/Install IDs are not secrets/)).toBeInTheDocument()
    await user.click(within(section).getByRole('button', { name: 'Create key' }))
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Create key' }))
    const key = await screen.findByTestId('install-key-value')
    expect(key.textContent).toMatch(/^hgi_[0-9a-f]{48}/)
    await user.click(screen.getByRole('button', { name: 'I’ve stored it' }))
    expect(screen.queryByTestId('install-key-value')).toBeNull()
    expect(within(section).getByTestId('install-key-acme-thermostat')).toHaveTextContent('Required')
  })
})
