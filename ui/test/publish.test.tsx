// SPDX-License-Identifier: MIT
import { createHash } from 'node:crypto'
import { screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { product, renderApp } from './render'

const fileOf = (name: string, text: string) => new File([text], name, { type: 'application/octet-stream' })

describe('new release → upload → publish (against the mock)', () => {
  it('creates a draft with requires, uploads with platform/role and SHA-256, then publishes after confirming', async () => {
    const { user } = renderApp('/p/acme-thermostat/releases/new', { roles: ['hangar:publisher'] })
    await user.type(await screen.findByLabelText('Version'), '0.5.0')
    await user.click(screen.getByRole('button', { name: /Add requirement/ }))
    await user.type(screen.getByLabelText('Requirement 1 key'), 'hw')
    await user.type(screen.getByLabelText('Requirement 1 value'), '>=B')
    await user.type(screen.getByLabelText('Release notes'), '## Hello')
    expect(within(screen.getByTestId('notes-preview')).getByRole('heading', { name: 'Hello' })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Create draft' }))

    expect(await screen.findByRole('heading', { name: /Edit draft 0\.5\.0/ })).toBeInTheDocument()
    const r = product().releases.find((x) => x.version === '0.5.0')!
    expect(r.requires).toEqual({ hw: '>=B' })

    // Publishing is blocked until there is an installable file.
    const content = 'pretend this is a build'
    await user.upload(screen.getByTestId('file-input'), fileOf('thermostat-esp32s3-0.5.0.bin', content))
    const item = await screen.findByTestId('upload-item')
    // The platform was guessed from the name; the role defaults to installable.
    expect(within(item).getByLabelText(/Platform for/)).toHaveValue('esp32s3')
    expect(within(item).getByRole('button', { name: 'Installable' })).toHaveAttribute('aria-pressed', 'true')
    await user.click(screen.getByRole('button', { name: 'Upload file' }))
    await waitFor(() => expect(within(item).getByText('Uploaded')).toBeInTheDocument())

    // The mock rejects a wrong X-Hangar-SHA256 with 422, so this also proves the digest.
    const a = r.artifacts[0]!
    expect(a).toMatchObject({ name: 'thermostat-esp32s3-0.5.0.bin', platform: 'esp32s3', role: 'installable' })
    expect(a.sha256).toBe(createHash('sha256').update(content).digest('hex'))
    expect(await screen.findByTestId('platform-esp32s3')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Publish…' }))
    const dialog = await screen.findByRole('dialog', { name: 'Publish 0.5.0?' })
    expect(r.state).toBe('draft') // nothing happens before confirming
    await user.selectOptions(within(dialog).getByLabelText('After publishing'), 'beta')
    await user.click(within(dialog).getByRole('button', { name: 'Publish and put on beta' }))

    expect(await screen.findByRole('heading', { level: 1, name: '0.5.0' })).toBeInTheDocument()
    expect(r.state).toBe('published')
    expect(product().channels.find((c) => c.slug === 'beta')!.current).toBe('0.5.0')
    expect(screen.getByText('hw >=B')).toBeInTheDocument()
  })

  it('refuses a second installable file for the same platform before uploading', async () => {
    const { user } = renderApp('/p/acme-thermostat/releases/0.4.0/edit', { roles: ['hangar:publisher'] })
    const input = await screen.findByTestId('file-input')
    await user.upload(input, [fileOf('a.bin', 'a'), fileOf('b.bin', 'b')])
    const items = await screen.findAllByTestId('upload-item')
    // The second one defaults to extra, since esp32s3 already has an installable.
    await user.selectOptions(within(items[0]!).getByLabelText(/Platform for/), 'esp32s3')
    await user.selectOptions(within(items[1]!).getByLabelText(/Platform for/), 'esp32s3')
    await user.click(within(items[1]!).getByRole('button', { name: 'Installable' }))
    expect(within(items[1]!).getByRole('alert')).toHaveTextContent('already has an installable file')
    expect(screen.getByRole('button', { name: 'Upload 2 files' })).toBeDisabled()
    await user.click(within(items[1]!).getByRole('button', { name: 'Extra' }))
    expect(screen.getByRole('button', { name: 'Upload 2 files' })).toBeEnabled()
  })

  it('shows the server’s {error, message} when publishing fails', async () => {
    const { user } = renderApp('/p/acme-thermostat/releases/0.4.0/edit', { roles: ['hangar:publisher'] })
    await user.click(await screen.findByRole('button', { name: 'Publish…' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByRole('button', { name: 'Publish' })).toBeDisabled()
    expect(within(dialog).getByText(/at least one installable file/)).toBeInTheDocument()
  })
})
