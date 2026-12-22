# UI notes on the spec

Places where docs/spec.md is silent or loose about something the UI needs. The UI does
not invent endpoints; `src/api/normalize.ts` accepts the obvious variants of each shape,
so these are requests to pin down, not blockers.

## Shapes the UI relies on

- **`GET /api/v1/me`**: the CSRF token as `csrf_token` (`csrf` also accepted). `roles[]`
  may be the bare levels (`viewer`, `publisher`, `admin`) or the configured names; the UI
  takes whatever follows the last `:`. The backend sends cumulative levels, which is the
  easiest to gate on.
- **Sign-in provider name**: read from `GET /api/v1/info` (`provider_name`), with the
  401 body's `provider_name` as a fallback. Neither is in §5/§8 yet; worth adding to
  the spec, since §9 asks for "Sign in with <provider name>".
- **`POST /auth/logout`**: `fetch` can't follow a redirect to the provider's
  `end_session_endpoint`, so the UI sends `Accept: application/json` and expects
  `{"redirect": "<url>"}`, then navigates there. The backend does this; the spec should say so.
- **Lists**: `{items, next_cursor}`; a bare array is accepted too.
- **Channel**: `current: {version, published_at, published_by} | null`, `rollout_percent`,
  `previous_version`, and `adoption: {total, current}` for the adoption bar (§13.6 asks for
  the bar but §13.5 only lists per-version and per-channel counts, which can't give
  "installs on the current release" per channel).
- **Product**: `stats: {total, seen_24h, by_version, by_channel, by_platform}`,
  `install_key: bool`, `platforms[]`.
- **Release history**: `{channel, version, previous_version, at, by, action}`; actions
  `fallback` and `cleared` get their own wording.
- **Artifact**: `download_url` (publisher-API download) lets people fetch files of drafts
  and yanked releases; the public `/v1/artifacts/...` link is used only once published.
- **Install**: `update_pending` from the server wins over the UI's own rule (behind the
  effective release by semver, or differing from a valid pin).

## Behaviour notes

- **Yank fallback display**: the yank response is the release, so after a yank the UI
  re-reads the channels it touched and shows where each landed (or that it is empty).
  A 409 `rollout_needs_base` gets an explanation and a retry with `promote_rolling: true`. A
  `fallbacks: [{channel, version|null}]` field in the yank response would save a request.
- **Downgrades**: the UI predicts them by semver and asks for an acknowledgement before
  sending `allow_downgrade: true`. If the server answers 409 with a code or message
  containing "downgrade" anyway, the same warning appears with the server's message.
- **Upload conflicts**: the UI refuses to start a second installable file for the same
  platform (409 on the server); it can't know about a concurrent upload from elsewhere,
  so the server's 409 message is shown if that happens.
- **SHA-256**: Web Crypto has no streaming digest (`crypto.subtle.digest` takes the whole
  buffer), so the worker uses hash-wasm's incremental SHA-256 (pinned). The server's CSP now allows
  `'wasm-unsafe-eval'`; where a CSP blocks WebAssembly, the worker falls back to a plain
  TypeScript SHA-256 (`src/hash/sha256js.ts`), which is slower but fine.
- **SPA routes**: dotted deep links (`/p/acme/releases/1.0.0`) used to 404; fixed in the
  backend (fe6c57c), and the end-to-end check now loads one directly.
- **Channel model (§13.3)**: the UI reads a channel as base plus rolling release:
  below 100 % `current` is rolling and `previous_version` the base; at 100 % `current` is
  the base. A release's `channels` lists only channels where it is `current`, so a base
  under a rollout isn't listed; the yank dialog adds those from the channels list. A
  `base_of: [...]` field on the release would make that explicit.
- **Search on the installs page** sends `q=` on each keystroke; fine for the expected
  fleet sizes, worth a debounce if lists get large.

## Styling and the CSP

- **No inline styles in the build**: Tailwind compiles to one stylesheet, `index.html` has
  no inline script or style, and Vite's module-preload polyfill is off. React `style`
  props (progress bar widths) are set through the CSSOM, which CSP doesn't restrict.
- **Radix's `<style>` tags**: the scroll lock under dialogs and sheets injects a `<style>`
  element. The UI reads `<meta name="hangar-style-nonce" content="…">` and hands it to
  `get-nonce`, which Radix uses, as Gatehouse does with `gh-style-nonce`. The server sends
  `style-src 'self' 'unsafe-inline'` today; to drop `'unsafe-inline'` it would generate a
  nonce per response of `index.html`, inject that meta tag, and send
  `style-src 'self' 'nonce-<n>'` (internal/server/web.go). Nothing in the UI needs changing.
- **Toasts are our own, not Sonner**: Sonner injects its stylesheet as a `<style>` tag at
  runtime, which a nonce-based `style-src` would block. `src/components/Toasts.tsx` follows
  Gatehouse's: an `aria-live` region, at most three, six seconds each, paused on hover.
- **Selects are native** (shadcn's `native-select`): keyboard, screen-reader and mobile
  pickers behave as the platform does, and tests drive them with `selectOptions`.

## Chunked uploads (§8.1)

- **When**: a file bigger than `min(max_upload, single_put_max)` from `/api/v1/info` goes
  up in parts. If the limits weren't loaded yet and the single PUT answers 413
  `use_chunked_upload`, the same file switches to parts.
- **Part size**: the first part is 8 MiB, then each is sized from the smoothed throughput
  to take about 20 s (Traefik reads a body for 60 s, Cloudflare about 100 s), within
  `part_size_min`..`part_size_max`. A part that fails like a timeout (network error, XHR
  timeout at 55 s, 408, 504, 524) is retried at half the size. Retries back off
  exponentially (1 s, 2 s, 4 s …, with jitter) and give up after six attempts.
- **Hashes**: the whole file is hashed first in the worker and declared at creation; each
  part's SHA-256 is sent as `X-Hangar-Part-SHA256`, so a corrupted part is resent alone.
- **Resume**: the upload ID is kept in sessionStorage per product, version and file name.
  After a reload the editor lists the upload as interrupted and asks for the same file;
  the name and size must match, then it carries on from the server's `next_part`. An
  upload the server no longer knows (404) starts over.
- **Pause / Cancel**: pause aborts the part in flight (the server doesn't count a cut-short
  part); resume asks the server where it is. Cancel sends `DELETE .../uploads/{id}`.
