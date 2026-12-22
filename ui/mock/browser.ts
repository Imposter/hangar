// SPDX-License-Identifier: MIT
//
// `npm run dev:mock`: the API runs in the browser (MSW service worker) on seeded data.
// Roles can be switched for trying the role-aware UI: in the console, run
//   localStorage.setItem('hangar.mock.roles', 'hangar:viewer'); location.reload()
// Signing out sets a cookie; the dev server's /auth/login clears it (vite.config.ts).
import { setupWorker } from 'msw/browser'
import { db } from './db'
import { handlers } from './handlers'

export async function startMock() {
  const roles = localStorage.getItem('hangar.mock.roles')
  if (roles) db.current.me.roles = roles.split(',').map((r) => r.trim())
  db.current.signedIn = !document.cookie.split(';').some((c) => c.trim() === 'hangar_mock=out')
  await setupWorker(...handlers).start({ onUnhandledRequest: 'bypass', quiet: true })
}
