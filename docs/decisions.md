# Backend decisions

Choices made where [the spec](spec.md) is silent or loose. Each one is what the code does.

## Auth

- **Claim path syntax** (`auth.roles_claim`): dot-separated keys; a key with dots or a URL
  in it goes in `["..."]`, e.g. `resource_access["https://updates.example.com"].roles`. The
  value may be an array of strings or one space- or comma-separated string.
- **Where session roles come from**: the ID token first (Gatehouse puts realm roles in its
  `roles` claim), then userinfo, then the access token if it is a JWT for the same `sub`.
  The first source that has the claim wins.
- **Roles and scopes**: only roles grant a level (viewer < publisher < admin). The roles
  come from the roles claim, from `auth.service_clients` for client-credentials tokens
  (`sub` == `client_id`, configured by client ID in Hangar), or from
  `auth.allow_any_user`, which makes anyone signed in a viewer and nothing more. Scopes
  only narrow a level. With `hangar.read` or `hangar.publish` on the token, `hangar.read`
  caps at viewer and `hangar.publish` leaves the level as it is. A scope never grants
  anything on its own, so any client that can get a token for Hangar's audience can't
  publish just by asking for `hangar.publish`.
- **`public_url`** is required unless `listen` is loopback, where it defaults to
  `http://<listen>`. Every absolute URL is built from it, never from `Host`, because
  manifests are cached publicly.
- **Dev mode** also refuses any request whose `Host` isn't localhost or a loopback IP
  (403 `dev_mode_host`). That blocks DNS rebinding and port forwards to the loopback
  listener.
- **`GET /api/v1/me`**: `roles` holds the levels the user has, cumulatively (`["viewer",
  "publisher"]`), `role` is the highest, and `claimed_roles` is what the token said. It also
  returns `csrf_token` and `via` (`session` or `bearer`).
- **CSRF**: session requests other than GET/HEAD need the `X-Hangar-CSRF` header. Bearer
  requests don't. Logout takes the header or a same-origin `Origin`.
- **Logout**: with `Accept: application/json` it answers `{"redirect": "<end_session url>"}`,
  because `fetch` can't follow the redirect; otherwise it answers 303.
- **The 401 body**: `{"error":"unauthorized","message","provider_name","login_url"}`.
- **Cookies** get `Secure` only when `public_url` is https, so dev mode works on http.
- **Dev mode** (`auth.dev_user`): refused at load unless `listen` is loopback. The browser
  gets a real session from `/auth/login`; `Authorization: Bearer dev` also works.

## API additions

- **`GET /api/v1/info`** (no auth): name, version, auth mode, `provider_name`, `login_url`,
  `max_upload`, `signing_kids`. The UI needs it for "Sign in with <provider>".
- **`GET /api/v1/products/{p}`**: one product with its channels, platforms and stats.
- **`GET /api/v1/products/{p}/releases/{v}/artifacts/{name}`**: publishers can download
  draft and yanked files. The public `/v1/artifacts/...` URL serves published releases only.
- **`POST .../artifacts/{name}/form`**: a multipart upload for browsers (fields `platform`,
  `role`, `sha256`, `size`, then `file`).
- Lists answer `{items, next_cursor}`. Paging goes by id, newest first (default 50, max 200).

## Data rules

- **Reserved slugs**: product slugs `artifacts`, `keys`, `api`, `auth`; channel slugs
  `releases`, `installs`. Without these, the `/v1/{product}/...` paths would be ambiguous.
- **Channel state** is a base (the last release that reached 100 %) plus, during a staged
  rollout, a rolling release and its percent. Every base is recorded (`channel_bases`).
  - A release put on mid-rollout replaces the rolling one. The base stays.
  - Putting the base back on ends the rollout.
  - A base can't be staged back down (409 `fully_rolled_out`).
- **Yank** (spec §8 and §13.3):
  - If the yanked release is the rolling one, the rollout stops.
  - If it is the base under a rollout, the base becomes the most recent earlier base that
    is still published. If there is none, the yank is refused (409 `rollout_needs_base`)
    unless `promote_rolling: true` sends the rolling release to 100 %.
  - If it is the base with nothing rolling, the channel falls back to the most recent
    earlier base, or is cleared.
  - Moves are recorded as `fallback` or `cleared`. The yank response is the release.
- **Setting a channel to its current release** only changes the rollout percent.
- **`requires`** can change only while the release is a draft. Notes can change at any time.
- **Uploads** stream to `uploads/<random>`, hashing as they go. If the size or SHA-256
  doesn't match, the temporary object is deleted and the answer is 422. Otherwise the
  object moves to `artifacts/<sha256>` (an fs rename, or an S3 server-side copy). An object
  with that key already there is reused, so a mismatch never deletes a shared object. I
  added `Copy` to the `Store` interface for this. Deleting a draft or product removes
  objects that nothing else refers to.
- **Install check-in events** are stored only when something changed (the version,
  channel, platform or facts), so a polling install doesn't fill its 100-event history.
- **Unknown installs, auto-register off**: the install manifest answers the plain channel
  manifest (the requested channel, else the default) and stores nothing. A report answers
  202 with `{"stored": false}`.
- **Install manifest and `current=`**: unpinned, `current` equal to or newer than the
  effective release gives 204. Pinned, only equality gives 204, and a pin below `current`
  gives the manifest with `"downgrade": true`.
- **A platform left out** on the install manifest falls back to the platform the install
  reported last.
- **Stored IPs**: the /24 (IPv4) or /48 (IPv6) unless `installs.store_full_ip`.
- **Channel adoption** (`adoption: {total, current}`) counts installs whose effective
  channel is the channel and whose version is the current release. For speed, the
  effective channel in SQL is `COALESCE(assigned, requested, default)`. It skips the
  "unknown channel name" rule that the resolver applies.

## Serving

- **The client API** (`/v1/...`) is routed by hand, since ServeMux patterns for
  `/v1/artifacts/{sha}/{name}` and `/v1/{product}/releases/{version}` conflict. The metrics
  label is still the pattern text.
- **Ranges**: one range is supported. Several ranges, another unit or a malformed header
  get the whole file (RFC 9110 allows that). A range outside the file gets 416. `If-Range`
  is compared with the ETag (`"<sha256>"`).
- **Anonymous manifests** are `public, max-age=<manifest.cache_max_age>`. Install manifests
  are `private, no-cache`. Both have an ETag (the first 16 bytes of the body's SHA-256),
  so 304 works.
- **The UI** is the embedded `ui/dist` (`ui/embed.go`). When it hasn't been built, a
  placeholder page is served instead, so `go build` works without Node. `web.dir`
  overrides it. Any other GET gets `index.html` (dotted paths like `/p/x/releases/1.0.0` too), except under `/api`, `/v1`, `/auth`, `/healthz`, `/readyz`, `/metrics` and missing `/assets/*` files, which 404. `assets/*` is
  cached as immutable. The CSP allows `'wasm-unsafe-eval'`, which the UI's SHA-256 worker
  needs.

## Telemetry

- **OpenTelemetry, as in Gatehouse.** Metrics are OTel instruments (`internal/metrics`). The
  meter provider (`internal/telemetry`) always has a Prometheus reader on a registry of its
  own, which serves `/metrics`. It also has an OTLP reader when `telemetry.otlp.endpoint`
  is set. Traces need `telemetry.traces.enabled`. The `telemetry` keys (and so the
  `HANGAR_TELEMETRY_*` variables) mirror Gatehouse's: `service_name`,
  `resource_attributes`, `otlp.{endpoint, protocol, headers, headers_file, insecure,
  timeout}`, `metrics.{enabled, export_interval}` and `traces.{enabled, sample_ratio,
  db_statements}`. Hangar keeps its own top-level `metrics_listen`.
- **Spans** come from a small middleware of Hangar's own, not contrib `otelhttp`, for the
  reason Gatehouse gives: otelhttp records the client address, the user agent and the raw
  path, and Hangar's paths hold install IDs. Server spans are named `<METHOD> <route
  pattern>` and carry only the method, the route, the scheme and the status. An incoming
  `traceparent` is continued but sampled by `sample_ratio`. There are also client spans
  for each database statement (no values; SQL text only with `db_statements`), each
  storage operation (no keys) and each request to the OIDC provider (host only).
- **Metric names are unchanged**: `hangar_http_requests_total{route,code}`,
  `hangar_http_request_duration_seconds{route}`,
  `hangar_manifest_requests_total{product,channel,kind,code}`,
  `hangar_artifact_bytes_served_total`, `hangar_uploads_total{result}`,
  `hangar_upload_bytes_total`, `hangar_install_reports_total{result}`,
  `hangar_rate_limited_total{limit}` and `hangar_build_info{version}`.
- **Renamed or gone:**
  - The duration histogram's buckets are now 5 ms to 10 s.
  - The Go runtime metrics come from the contrib runtime instrumentation, under OTel
    names (`go_memory_used_bytes`, `go_goroutine_count`, ...) instead of client_golang's
    `go_*` set.
  - The `process_*` metrics are gone.
  - The exporter adds a `target_info` series with the resource attributes.
- **Versions:** OTel v1.46 / exporters v0.68 / contrib runtime v0.71, the newest that
  build with Go 1.25. Gatehouse is on Go 1.27 with v1.48.

## Chunked uploads

- **Parts go in order.** Part n is accepted only when the server has parts 1 to n-1. This
  means the SHA-256 can be computed as the bytes arrive, and its state
  (`encoding.BinaryMarshaler`) can be saved with each part. A resume after a restart needs
  no re-read of what is staged. Uploads run in parallel by sending several files, not
  several parts of one.
- **Part sizes are chosen by the client, within bounds.** Proxies cap request time
  (Traefik 60 s, Cloudflare about 100 s), and the right part size depends on the link. A
  fixed size would be too large on a slow link and wasteful on a fast one. The server's
  only constraints are its minimum (S3's 5 MiB) and its maximum.
- **A part counts only once it is whole.** The fs store truncates the staging file back
  to `received_bytes` before writing. S3 overwrites the same part number. A part whose
  answer was lost gets 409 `part_received` on retry, with the server's position, so the
  client carries on from there.
- **One request per upload at a time.** A per-process lock (TryLock, answered with 409
  `part_in_progress`) prevents two writes at once. A conditional `next_part` update in
  the database keeps the count right, even with more than one replica.
- **The finish is the same as a single upload's.** `storage.Finalize` dedupes by SHA-256
  and moves or copies the object into `artifacts/<sha>`. `db.PutArtifact` then records it,
  with the same checks and the same `artifact.put` audit entry.
- **Staging lives under the data folder, never `/tmp`.** `/tmp` is a tmpfs in the
  container, and a rename from staging into the store needs one filesystem.
