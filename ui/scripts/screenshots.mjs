// SPDX-License-Identifier: MIT
//
// Screenshots of the main pages, light and dark, against the in-browser mock.
// Start `npm run dev:mock -- --port 5174` first, then `npm run screenshots`.
// Writes ../docs/screenshots/<page>-<scheme>.png.
import { chromium } from 'playwright'
import { mkdir } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const base = process.env.HANGAR_UI ?? 'http://localhost:5174'
const out = fileURLToPath(new URL('../../docs/screenshots/', import.meta.url))
const only = process.argv[2]

const pages = [
  { name: 'products', path: '/', wait: 'text=Acme Thermostat' },
  { name: 'product', path: '/p/acme-thermostat', wait: 'h2 >> text=Releases' },
  { name: 'release', path: '/p/acme-thermostat/releases/0.3.0-beta.2', wait: 'h2 >> text=Release notes' },
  { name: 'release-desktop', path: '/p/acme-desktop/releases/2.4.1', wait: 'h2 >> text=Release notes' },
  { name: 'editor', path: '/p/acme-thermostat/releases/0.4.0/edit', wait: 'text=Drop files here' },
  { name: 'installs', path: '/p/acme-thermostat/installs', wait: 'text=Kitchen' },
  { name: 'audit', path: '/admin/audit', wait: 'td >> text=release.yank' },
  { name: 'signin', path: '/sign-in', signedOut: true, wait: 'text=Sign in with Gatehouse' },
  { name: 'product-phone', path: '/p/acme-thermostat', wait: 'h2 >> text=Releases', phone: true },
]

await mkdir(out, { recursive: true })
// Uses an installed Chrome when Playwright's own browser isn't downloaded.
const browser = await chromium.launch({ channel: process.env.PW_CHANNEL ?? 'chrome' }).catch(() => chromium.launch())
for (const scheme of ['light', 'dark']) {
  for (const p of pages) {
    if (only && !p.name.startsWith(only)) continue
    const ctx = await browser.newContext({
      colorScheme: scheme,
      viewport: p.phone ? { width: 390, height: 844 } : { width: 1280, height: 860 },
      deviceScaleFactor: p.phone ? 2 : 1,
    })
    if (p.signedOut) await ctx.addCookies([{ name: 'hangar_mock', value: 'out', url: base }])
    const page = await ctx.newPage()
    await page.goto(base + p.path)
    await page.waitForSelector(p.wait, { timeout: 15000 })
    await page.waitForTimeout(400)
    // Only the page pane scrolls (the sidebar fills the viewport), so a full-page shot of
    // a long page means growing the viewport to the pane's content first.
    if (!p.phone && p.name !== 'signin') {
      const extra = await page.evaluate(() => {
        const pane = document.getElementById('hg-pane')
        return pane ? pane.scrollHeight - pane.clientHeight : 0
      })
      if (extra > 0) {
        await page.setViewportSize({ width: 1280, height: 860 + extra })
        await page.waitForTimeout(200)
      }
    }
    await page.screenshot({ path: `${out}${p.name}-${scheme}.png` })
    console.log(`${p.name}-${scheme}.png`)
    await ctx.close()
  }
}
await browser.close()
