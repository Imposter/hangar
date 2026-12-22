// SPDX-License-Identifier: MIT
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { App, makeQueryClient } from './App'
import './styles/tokens.css'
import './styles/app.css'

async function start() {
  // `npm run dev:mock` (Vite mode "mock") serves the API from an in-browser mock built
  // from docs/spec.md. The mock is never part of a production build.
  if (import.meta.env.MODE === 'mock') {
    const { startMock } = await import('../mock/browser')
    await startMock()
  }
  const client = makeQueryClient()
  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      <App client={client} />
    </StrictMode>,
  )
}

void start()
