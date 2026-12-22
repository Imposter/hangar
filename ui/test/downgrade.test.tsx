// SPDX-License-Identifier: MIT
import { screen, within } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { describe, expect, it } from 'vitest'
import { product, renderApp } from './render'
import { server } from './setup'

describe('putting a release on a channel', () => {
  it('warns about a downgrade and sends allow_downgrade only after it is acknowledged', async () => {
    const bodies: unknown[] = []
    server.events.on('request:start', async ({ request }) => {
      if (request.method === 'PUT' && request.url.includes('/channels/')) bodies.push(await request.clone().json())
    })
    const { user } = renderApp('/p/acme-thermostat', { roles: ['hangar:publisher'] })
    const stable = await screen.findByTestId('channel-stable')
    await user.click(within(stable).getByRole('button', { name: /Change/ }))
    const dialog = screen.getByRole('dialog', { name: 'Change Stable' })
    await user.selectOptions(within(dialog).getByLabelText('Release'), await within(dialog).findByRole('option', { name: '0.1.0' }))

    const warning = within(dialog).getByTestId('downgrade-warning')
    expect(warning).toHaveTextContent('This is a downgrade')
    expect(warning).toHaveTextContent('0.2.0')
    const submit = within(dialog).getByRole('button', { name: 'Downgrade stable' })
    expect(submit).toBeDisabled()
    await user.click(within(warning).getByLabelText(/Allow the downgrade/))
    await user.click(submit)

    expect(await screen.findByText('stable now serves 0.1.0.')).toBeInTheDocument()
    expect(bodies).toEqual([{ version: '0.1.0', allow_downgrade: true }])
    expect(product().channels.find((c) => c.slug === 'stable')!.current).toBe('0.1.0')
  })

  it('shows the warning when the server refuses a downgrade the UI didn’t predict', async () => {
    let calls = 0
    server.use(
      http.put('*/api/v1/products/:p/channels/:c/release', async ({ request }) => {
        calls++
        const b = (await request.json()) as { allow_downgrade?: boolean }
        if (!b.allow_downgrade)
          return HttpResponse.json({ error: 'downgrade', message: 'Older than what installs run.' }, { status: 409 })
        return HttpResponse.json({ slug: 'beta' })
      }),
    )
    const { user } = renderApp('/p/acme-thermostat/releases/0.3.0-beta.2', { roles: ['hangar:publisher'] })
    await user.click(await screen.findByRole('button', { name: 'Put on channel…' }))
    const dialog = screen.getByRole('dialog')
    await user.selectOptions(within(dialog).getByLabelText('Channel'), 'stable')
    // stable serves 0.2.0, so the UI sees an upgrade and shows no warning yet.
    expect(within(dialog).queryByTestId('downgrade-warning')).toBeNull()
    await user.click(within(dialog).getByRole('button', { name: 'Put on stable' }))
    const warning = await within(dialog).findByTestId('downgrade-warning')
    expect(warning).toHaveTextContent('Older than what installs run.')
    await user.click(within(warning).getByLabelText(/Allow the downgrade/))
    await user.click(within(dialog).getByRole('button', { name: 'Downgrade stable' }))
    await screen.findByText('0.3.0-beta.2 is now current on stable.')
    expect(calls).toBe(2)
  })

  it('offers a staged rollout percentage', async () => {
    const bodies: unknown[] = []
    server.events.on('request:start', async ({ request }) => {
      if (request.method === 'PUT') bodies.push(await request.clone().json())
    })
    const { user } = renderApp('/p/acme-thermostat', { roles: ['hangar:publisher'] })
    const beta = await screen.findByTestId('channel-beta')
    await user.click(within(beta).getByRole('button', { name: /Promote/ }))
    const dialog = screen.getByRole('dialog', { name: 'Promote 0.3.0-beta.2' })
    expect(within(dialog).getByLabelText('Channel')).toHaveValue('stable')
    await user.selectOptions(within(dialog).getByLabelText('Rollout'), '10')
    await user.click(within(dialog).getByRole('button', { name: 'Put on stable' }))
    await screen.findByText('0.3.0-beta.2 is now current on stable.')
    expect(bodies).toEqual([{ version: '0.3.0-beta.2', rollout_percent: 10 }])
  })
})
