// SPDX-License-Identifier: MIT
/// <reference types="vitest/config" />
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { fileURLToPath } from 'node:url'
import type { Plugin } from 'vite'

/** In mock mode, /auth/login "signs in" by clearing the mock's signed-out cookie. */
const mockLogin = (): Plugin => ({
  name: 'hangar-mock-login',
  configureServer(server) {
    server.middlewares.use('/auth/login', (req, res) => {
      const u = new URL(req.url ?? '', 'http://x')
      const back = u.searchParams.get('return_to') ?? '/'
      res.statusCode = 302
      res.setHeader('Set-Cookie', 'hangar_mock=; Path=/; Max-Age=0')
      res.setHeader('Location', back.startsWith('/') && !back.startsWith('//') ? back : '/')
      res.end()
    })
  },
})

// `npm run dev` proxies the API to a running `hangar serve` on :8080.
// `npm run dev:mock` serves an in-browser mock (MSW) built from docs/spec.md instead.
export default defineConfig(({ mode }) => {
  const target = process.env.HANGAR_BACKEND ?? 'http://127.0.0.1:8080'
  const proxy = Object.fromEntries(
    ['/api', '/auth', '/v1', '/healthz', '/readyz'].map((p) => [p, { target, changeOrigin: false }]),
  )
  return {
    plugins: mode === 'mock' ? [react(), tailwindcss(), mockLogin()] : [react(), tailwindcss()],
    resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
    publicDir: mode === 'mock' ? 'mock/public' : false,
    server: { port: 5173, proxy: mode === 'mock' ? undefined : proxy },
    // One ~170 kB (gzip) bundle is fine for an admin UI served from the same binary.
    // No inline scripts or styles are emitted, which the server's CSP requires (as in Gatehouse).
    build: { outDir: 'dist', emptyOutDir: true, sourcemap: false, chunkSizeWarningLimit: 900, assetsInlineLimit: 0, modulePreload: { polyfill: false } },
    worker: { format: 'es' },
    test: {
      environment: 'jsdom',
      globals: true,
      setupFiles: ['./test/setup.ts'],
      include: ['test/**/*.test.{ts,tsx}'],
    },
  }
})
