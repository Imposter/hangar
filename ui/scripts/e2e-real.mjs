// SPDX-License-Identifier: MIT
//
// Smoke test of the built UI against a real `hangar serve` (dev sign-in on loopback).
//   go run ./cmd/hangar serve --config <a config with auth.dev_user and web.dir: ui/dist>
//   node scripts/e2e-real.mjs [http://127.0.0.1:8080]
// Walks: sign in, create a product and a platform, create a release with requires,
// upload a file and a 200 MB one in parts, publish onto beta, promote to stable at 10 %, fake an install check-in,
// move it to a channel in bulk, roll a second release over beta's base, then yank that
// base (409 rollout_needs_base, then promote_rolling). Fails on any console error or 5xx.
import { chromium } from 'playwright'
import { writeFile, mkdtemp } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

const base = process.argv[2] ?? 'http://127.0.0.1:8080'
const slug = `e2e-${Date.now().toString(36)}`
const problems = []
const step = (s) => console.log(`• ${s}`)

const browser = await chromium.launch({ channel: process.env.PW_CHANNEL ?? 'chrome' }).catch(() => chromium.launch())
const page = await (await browser.newContext()).newPage()
// Expected: 401s from /api/v1/me before signing in, and the yank's 409 rollout_needs_base.
page.on('console', (m) => m.type() === 'error' && !/status of (401|409)/.test(m.text()) && problems.push(`console: ${m.text()}`))
page.on('response', (r) => r.status() >= 500 && problems.push(`${r.status()} ${r.url()}`))
const expectText = (t, timeout = 10000) =>
  page
    .getByText(t, { exact: false })
    .first()
    .waitFor({ timeout })
    .catch(async (e) => {
      const shot = join(tmpdir(), 'hangar-e2e-failure.png')
      await page.screenshot({ path: shot, fullPage: true })
      console.error(`"${t}" not found on ${page.url()}; screenshot: ${shot}`)
      throw e
    })

try {
  step('sign in')
  await page.goto(base + '/')
  await page.getByRole('link', { name: /Sign in with/ }).click()
  await page.getByRole('heading', { level: 1, name: 'Products' }).waitFor()

  step('create product')
  await page.goto(base + '/admin/settings?new=1')
  const dlg = page.getByRole('dialog')
  await dlg.getByLabel('Name').fill(`E2E ${slug}`)
  await dlg.getByLabel('Slug').fill(slug)
  await dlg.getByRole('button', { name: 'Create product' }).click()
  const section = page.getByRole('region', { name: `E2E ${slug}` })
  await section.waitFor()

  step('add platform')
  await section.getByRole('button', { name: 'Add platform' }).click()
  await page.locator('#ap-slug').fill('linux-amd64')
  await page.getByRole('dialog').getByRole('button', { name: 'Add platform' }).click()
  await section.getByText('linux-amd64').waitFor()

  step('new release with requires')
  await page.goto(`${base}/p/${slug}/releases/new`)
  await page.getByLabel('Version').fill('1.0.0')
  await page.getByRole('button', { name: 'Add requirement' }).click()
  await page.getByLabel('Requirement 1 key').fill('os')
  await page.getByLabel('Requirement 1 value').fill('>=1')
  await page.getByLabel('Release notes').fill('## First\n\n- hello')
  await page.getByRole('button', { name: 'Create draft' }).click()
  await page.getByRole('heading', { name: /Edit draft/ }).waitFor()

  step('upload (hash worker + XHR PUT)')
  const dir = await mkdtemp(join(tmpdir(), 'hangar-e2e-'))
  const upload = async (version, size) => {
    const f = join(dir, `app-linux-amd64-${version}.tar.gz`)
    await writeFile(f, Buffer.alloc(size, 7))
    await page.getByTestId('file-input').setInputFiles(f)
    await page.getByRole('button', { name: 'Upload file', exact: true }).click()
    await expectText('Uploaded', 20000).catch(async (e) => {
      console.error('upload state:', (await page.getByTestId('upload-item').first().innerText()).replace(/\n/g, ' | '))
      throw e
    })
    await page.getByTestId('platform-linux-amd64').waitFor()
  }
  await upload('1.0.0', 3 * 1024 * 1024 + 17)

  step('200 MB extra file, over single_put_max, in parts (chunked upload)')
  {
    const f = join(dir, 'app-linux-amd64-1.0.0-debug-symbols.bin')
    const big = Buffer.alloc(200 * 1000 * 1000)
    for (let i = 0; i < big.length; i += 4096) big[i] = i & 0xff
    await writeFile(f, big)
    await page.getByTestId('file-input').setInputFiles(f)
    const item = page.getByTestId('upload-item').filter({ hasText: 'debug-symbols' })
    await item.getByRole('button', { name: 'Extra', exact: true }).click()
    await page.getByRole('button', { name: 'Upload file', exact: true }).click()
    await item.getByText('in parts').waitFor({ timeout: 60000 })
    await item.getByText('Uploaded', { exact: true }).waitFor({ timeout: 180000 }).catch(async (e) => {
      console.error('upload state:', (await item.innerText()).replace(/\n/g, ' | '))
      throw e
    })
    await page.getByText('app-linux-amd64-1.0.0-debug-symbols.bin').first().waitFor()
  }

  step('publish onto beta')
  await page.getByRole('button', { name: 'Publish…' }).click()
  await page.getByLabel('After publishing').selectOption('beta')
  await page.getByRole('button', { name: 'Publish and put on beta' }).click()
  await page.getByRole('heading', { level: 1, name: '1.0.0' }).waitFor()
  await expectText('os >=1')

  step('promote to stable at 10 %')
  await page.goto(`${base}/p/${slug}`)
  await page.getByTestId('channel-beta').getByRole('button', { name: /Promote/ }).click()
  await page.getByRole('dialog').getByLabel('Rollout').selectOption('10')
  await page.getByRole('dialog').getByRole('button', { name: /^Put on stable/ }).click()
  await page.getByTestId('rollout-stable').getByText('10%').waitFor()

  step('fake an install check-in')
  const r = await fetch(`${base}/v1/${slug}/installs/e2e-1/manifest.json?channel=beta&current=0.9.0&platform=linux-amd64&req.os=7`)
  if (r.status !== 200) problems.push(`install manifest answered ${r.status}`)

  step('installs page, bulk move')
  await page.goto(`${base}/p/${slug}/installs`)
  await page.getByTestId('install-row').first().waitFor()
  await page.getByRole('checkbox', { name: /Select e2e-1/ }).check()
  await page.getByRole('button', { name: 'Move to channel…' }).click()
  await page.getByLabel('Channel').last().selectOption('stable')
  await page.getByRole('button', { name: 'Apply' }).click()
  await expectText('Updated 1 install')
  await page.getByRole('link', { name: 'e2e-1' }).click()
  await page.getByTestId('facts').getByText('7').waitFor()

  step('second release, rolling over beta’s base at 10 %')
  await page.goto(`${base}/p/${slug}/releases/new`)
  await page.getByLabel('Version').fill('1.1.0')
  await page.getByRole('button', { name: 'Create draft' }).click()
  await page.getByRole('heading', { name: /Edit draft/ }).waitFor()
  await upload('1.1.0', 1024 * 1024 + 3)
  await page.getByRole('button', { name: 'Publish…' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Publish', exact: true }).click()
  await page.getByRole('heading', { level: 1, name: '1.1.0' }).waitFor()
  await page.goto(`${base}/p/${slug}`)
  await page.getByTestId('channel-beta').getByRole('button', { name: /Change/ }).click()
  await page.getByRole('dialog').getByLabel('Release').selectOption('1.1.0')
  await page.getByRole('dialog').getByLabel('Rollout').selectOption('10')
  await page.getByRole('dialog').getByRole('button', { name: /^Put on beta/ }).click()
  await page.getByTestId('channel-summary-beta').getByText('base 1.0.0, rolling 1.1.0 at 10 %').waitFor()
  await page.getByTestId('channel-summary-stable').getByText('no base, rolling 1.0.0 at 10 %').waitFor()

  step('yank the only base under a rollout, then roll the new one out instead')
  await page.goto(`${base}/p/${slug}/releases/1.0.0`) // a dotted deep link (SPA fallback)
  await page.getByRole('button', { name: 'Yank' }).click()
  await page.getByLabel('Reason (required)').fill('e2e check')
  await page.getByRole('button', { name: 'Continue' }).click()
  await page.getByRole('button', { name: 'Yank 1.0.0' }).click()
  await page.getByTestId('rollout-needs-base').waitFor()
  await page.getByRole('button', { name: 'Roll the new release out to everyone instead' }).click()
  await page.getByTestId('yank-fallbacks').waitFor()
  await expectText('is now empty') // stable: 1.0.0 was rolling there with no base
  await expectText('now serves 1.1.0') // beta: 1.1.0 went to 100 % and is the base

  step('audit log')
  await page.goto(`${base}/admin/audit`)
  await page.locator('td', { hasText: 'release.yank' }).first().waitFor()
} catch (e) {
  const shot = join(tmpdir(), 'hangar-e2e-failure.png')
  await page.screenshot({ path: shot, fullPage: true }).catch(() => {})
  console.error(`Failed on ${page.url()}; screenshot: ${shot}`)
  console.error(String(e?.message ?? e).split('\n')[0])
  await browser.close()
  process.exit(1)
}

await browser.close()
if (problems.length) {
  console.error('Problems:\n' + problems.join('\n'))
  process.exit(1)
}
console.log('OK')
