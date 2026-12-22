// SPDX-License-Identifier: MIT
import { render } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { App, makeQueryClient } from '../src/App'
import { db } from '../mock/db'

export function renderApp(path: string, opts: { roles?: string[] } = {}) {
  if (opts.roles) db.current.me.roles = opts.roles
  const client = makeQueryClient()
  client.setDefaultOptions({ queries: { ...client.getDefaultOptions().queries, retry: false } })
  const user = userEvent.setup()
  const utils = render(<App initialPath={path} client={client} />)
  return { user, client, ...utils }
}

export const product = (slug = 'acme-thermostat') => db.current.products.find((p) => p.slug === slug)!
