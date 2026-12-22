# Hangar web UI

React 19 + TypeScript + Vite, TanStack Query for data, React Router. Components are
shadcn/ui (Radix primitives, Tailwind CSS v4, lucide icons), styled like Gatehouse's
console with Hangar's own colours: the `--hg-*` tokens in `src/styles/index.css`, light and
dark from `prefers-color-scheme`. `src/components/ui/` holds the shadcn components;
`src/components/kit.tsx` the app's building blocks (PageHeader, Panel, Button, Badge, Field,
Notice, EmptyState). Built into `ui/dist`, which the Go server embeds and serves from the
same origin.

```sh
npm ci
npm run dev:mock   # in-browser mock of the API (MSW), seeded data, no backend needed
npm run dev        # proxies /api, /auth and /v1 to a running `hangar serve` on :8080
npm test           # Vitest + Testing Library, against the same mock
npm run lint
npm run build      # → dist/
```

In the mock, switch roles from the browser console:
`localStorage.setItem('hangar.mock.roles', 'hangar:viewer'); location.reload()`.
"Sign out" works, and "Sign in" signs you back in.

Screenshots for the README: start `npm run dev:mock -- --port 5174`, then
`npm run screenshots` (Playwright, using an installed Chrome) writes
`../docs/screenshots/`.

`node scripts/e2e-real.mjs [http://127.0.0.1:8080]` walks the main flows in Chrome against
a real `hangar serve` running with `auth.dev_user` and `web.dir: ui/dist` (build first):
sign in, product, platform, draft with requirements, upload, publish, promote at 10 %, an
install check-in, a bulk move and a yank. It creates a product each run, so point it at a
throwaway database.

Layout: `src/api` (typed client, XHR upload, normalisers), `src/hash` (incremental SHA-256
in a Web Worker), `src/pages`, `src/components`, `mock/` (MSW handlers built from
docs/spec.md), `test/`. Open questions about the spec are in [NOTES.md](NOTES.md).
