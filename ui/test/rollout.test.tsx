// SPDX-License-Identifier: MIT
import { fireEvent, screen, within } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { describe, expect, it } from 'vitest'
import { product, renderApp } from './render'
import { server } from './setup'

describe('channels as a base plus a rolling release', () => {
  it('shows base, rolling release and percent', async () => {
    renderApp('/p/acme-thermostat', { roles: ['hangar:viewer'] })
    const beta = await screen.findByTestId('channel-beta')
    expect(within(beta).getByTestId('channel-summary-beta')).toHaveTextContent('base 0.2.0, rolling 0.3.0-beta.2 at 25 %')
    // Nothing rolls on stable: just its base.
    const stable = screen.getByTestId('channel-stable')
    expect(within(stable).queryByTestId('channel-summary-stable')).not.toBeInTheDocument()
    expect(within(stable).getByTestId('rollout-stable')).toHaveTextContent('100% · fully rolled out')
  })

  it('turns the slider off for a fully rolled-out release, and raises a rolling one to become the base', async () => {
    const { user } = renderApp('/p/acme-thermostat', { roles: ['hangar:publisher'] })
    const stable = await screen.findByTestId('channel-stable')
    expect(within(stable).getByRole('slider', { name: 'Rollout of 0.2.0 on stable' })).toHaveAttribute('aria-disabled', 'true')
    expect(within(stable).getByText(/reached everyone, so it is the base/)).toBeInTheDocument()

    const beta = screen.getByTestId('channel-beta')
    const slider = within(beta).getByRole('slider', { name: 'Rollout of 0.3.0-beta.2 on beta' })
    expect(slider).not.toHaveAttribute('aria-disabled')
    fireEvent.keyDown(slider, { key: 'End' }) // the last step: 100 %
    expect(within(beta).getByText(/becomes the base/)).toBeInTheDocument()
    await user.click(within(beta).getByRole('button', { name: 'Set to 100%' }))
    expect(await within(beta).findByText(/fully rolled out/)).toBeInTheDocument()
    expect(product().channels.find((c) => c.slug === 'beta')).toMatchObject({ current: '0.3.0-beta.2', previous: null, rollout_percent: 100 })
  })

  it('explains a fully_rolled_out refusal', async () => {
    server.use(
      http.patch('*/channels/beta/rollout', () =>
        HttpResponse.json({ error: 'fully_rolled_out', message: '0.3.0-beta.2 is fully rolled out on beta.' }, { status: 409 }),
      ),
    )
    const { user } = renderApp('/p/acme-thermostat', { roles: ['hangar:publisher'] })
    const beta = await screen.findByTestId('channel-beta')
    const slider = within(beta).getByRole('slider', { name: /Rollout/ })
    fireEvent.keyDown(slider, { key: 'ArrowLeft' }) // one step down from 25 %: 10 %
    await user.click(within(beta).getByRole('button', { name: 'Set to 10%' }))
    const alert = await within(beta).findByTestId('fully-rolled-out-beta')
    expect(alert).toHaveTextContent('0.3.0-beta.2 is already fully rolled out.')
  })

  it('won’t stage the base back down from the dialog', async () => {
    const { user } = renderApp('/p/acme-thermostat', { roles: ['hangar:publisher'] })
    const stable = await screen.findByTestId('channel-stable')
    await user.click(within(stable).getByRole('button', { name: /Change/ }))
    const dialog = screen.getByRole('dialog', { name: 'Change Stable' })
    await user.selectOptions(within(dialog).getByLabelText('Rollout'), '10')
    expect(within(dialog).getByTestId('fully-rolled-out')).toHaveTextContent('0.2.0 is already fully rolled out on stable.')
    expect(within(dialog).getByRole('button', { name: 'Put on stable' })).toBeDisabled()
  })

  it('the mock refuses to stage a base back down, like the server', async () => {
    const r = await fetch('/api/v1/products/acme-thermostat/channels/stable/rollout', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json', 'X-Hangar-CSRF': 'mock-csrf-token' },
      body: JSON.stringify({ percent: 10 }),
    })
    expect(r.status).toBe(409)
    expect((await r.json()).error).toBe('fully_rolled_out')
  })
})

describe('development sign-in on a foreign host', () => {
  it('says plainly why the server refused', async () => {
    server.use(
      http.get('*/api/v1/me', () =>
        HttpResponse.json(
          { error: 'dev_mode_host', message: 'development sign-in only answers requests for localhost, 127.0.0.1 or [::1]' },
          { status: 403 },
        ),
      ),
    )
    renderApp('/')
    expect(await screen.findByText('Development mode answers only on localhost')).toBeInTheDocument()
    expect(screen.getByText(/only answers on localhost, 127\.0\.0\.1 or \[::1\]/)).toBeInTheDocument()
  })
})
