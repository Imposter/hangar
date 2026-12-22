// SPDX-License-Identifier: MIT
import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { product, renderApp } from './render'

describe('yank', () => {
  it('needs a reason, confirms in-page, then shows where each channel fell back to', async () => {
    const confirmSpy = (window.confirm = (() => {
      throw new Error('window.confirm must not be used')
    }) as typeof window.confirm)
    const { user } = renderApp('/p/acme-thermostat/releases/0.3.0-beta.2', { roles: ['hangar:publisher'] })
    await user.click(await screen.findByRole('button', { name: 'Yank' }))

    let dialog = screen.getByRole('dialog', { name: 'Yank 0.3.0-beta.2' })
    await user.click(within(dialog).getByRole('button', { name: 'Continue' }))
    expect(within(dialog).getByText(/at least 3 characters/)).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Reason (required)'), 'Drains the battery overnight')
    await user.click(within(dialog).getByRole('button', { name: 'Continue' }))

    // The confirmation is an alert dialog: a click outside doesn't dismiss it.
    dialog = screen.getByRole('alertdialog', { name: 'Yank 0.3.0-beta.2?' })
    expect(within(dialog).getByText(/removed from beta/)).toBeInTheDocument()
    expect(product().releases.find((r) => r.version === '0.3.0-beta.2')!.state).toBe('published')
    await user.click(within(dialog).getByRole('button', { name: 'Yank 0.3.0-beta.2' }))

    const done = await screen.findByRole('dialog', { name: '0.3.0-beta.2 was yanked' })
    // It was rolling on beta at 25 %, so the rollout ends and beta serves its base.
    const list = within(done).getByTestId('yank-fallbacks')
    expect(list).toHaveTextContent('beta')
    expect(list).toHaveTextContent('now serves 0.2.0')
    expect(product().channels.find((c) => c.slug === 'beta')).toMatchObject({ current: '0.2.0', previous: null, rollout_percent: 100 })
    const r = product().releases.find((x) => x.version === '0.3.0-beta.2')!
    expect(r.state).toBe('yanked')
    expect(r.yank_reason).toBe('Drains the battery overnight')
    await user.click(within(done).getByRole('button', { name: 'Done' }))
    expect(await screen.findByText(/Reason: Drains the battery overnight/)).toBeInTheDocument()
    expect(confirmSpy).toBeDefined()
  })

  it('says when a channel becomes empty, and moves a base under a rollout back', async () => {
    const p = product()
    // stable has no earlier base; beta's base 0.2.0 has 0.1.0 before it.
    p.channels.find((c) => c.slug === 'stable')!.bases = ['0.2.0']
    p.channels.find((c) => c.slug === 'beta')!.bases = ['0.1.0', '0.2.0']
    const { user } = renderApp('/p/acme-thermostat/releases/0.2.0', { roles: ['hangar:publisher'] })
    await user.click(await screen.findByRole('button', { name: 'Yank' }))
    await user.type(screen.getByLabelText('Reason (required)'), 'Bad build')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    // 0.2.0 is current only on stable, but it is also beta's base, so beta is affected.
    expect(screen.getByText(/removed from stable, beta/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Yank 0.2.0' }))
    const list = await screen.findByTestId('yank-fallbacks')
    expect(list).toHaveTextContent('stable')
    expect(list).toHaveTextContent('is now empty')
    expect(list).toHaveTextContent('now serves base 0.1.0, rolling 0.3.0-beta.2 at 25 %')
  })

  it('explains rollout_needs_base and can roll the new release out to everyone instead', async () => {
    const p = product()
    // beta rolls 0.3.0-beta.2 over 0.2.0, with no earlier base.
    p.channels.find((c) => c.slug === 'beta')!.bases = ['0.2.0']
    const { user } = renderApp('/p/acme-thermostat/releases/0.2.0', { roles: ['hangar:publisher'] })
    await user.click(await screen.findByRole('button', { name: 'Yank' }))
    await user.type(screen.getByLabelText('Reason (required)'), 'Bad build')
    await user.click(screen.getByRole('button', { name: 'Continue' }))
    await user.click(screen.getByRole('button', { name: 'Yank 0.2.0' }))

    const why = await screen.findByTestId('rollout-needs-base')
    expect(why).toHaveTextContent('0.2.0 is the only base under a rollout (0.3.0-beta.2 on beta at 25 %)')
    expect(product().releases.find((r) => r.version === '0.2.0')!.state).toBe('published') // refused, nothing changed

    await user.click(screen.getByRole('button', { name: 'Roll the new release out to everyone instead' }))
    const list = await screen.findByTestId('yank-fallbacks')
    expect(list).toHaveTextContent('now serves 0.3.0-beta.2')
    expect(product().channels.find((c) => c.slug === 'beta')).toMatchObject({ current: '0.3.0-beta.2', previous: null, rollout_percent: 100 })
    expect(product().releases.find((r) => r.version === '0.2.0')!.state).toBe('yanked')
  })
})
