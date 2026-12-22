# Hangar: specification

Hangar is a self-hosted update server for any software: device firmware, desktop and
mobile apps, server builds, plugins, data packs. Publishers sign in with any OpenID
Connect provider and upload releases with release notes. Clients (a microcontroller, a
desktop app, a phone app, a script) fetch a small manifest and the file over plain HTTPS. Files are stored in any
S3-compatible bucket (AWS S3, Silo, MinIO, Garage, Cloudflare R2, Ceph RGW) or on the
local disk.

It is generic: it knows nothing about any particular product, platform or file format.
A deployment defines products; each product has channels, releases, platforms and
installs (the running copies that check for updates). Words like "firmware", "device"
or "app" appear in this document only in examples.

This document is the contract between the server, the web UI and the clients. Version
`v1`. Everything under `/v1/` stays backward compatible: fields may be added, never
removed or changed in meaning.

## 1. Goals and non-goals

Goals:

- One static Go binary with the React web UI embedded, like Gatehouse. SQLite by default,
  PostgreSQL optional.
- Publishing is gated by OIDC: a browser session for people, bearer access tokens for CI.
  Any standards-compliant provider works; Gatehouse is the worked example.
- The client API is tiny, cacheable and needs no auth, so it works from anything with an
  HTTPS stack, down to a microcontroller with no OAuth client.
- Files can be large (up to GBs) and are streamed, never held whole in memory.
- Release notes in Markdown, shown in the web UI and returned to clients.
- Staged channels (for example `beta`, then `stable`), promotion between them, and
  withdrawing ("yanking") a bad release.

Non-goals for v1:

- Analytics beyond install records and update reports (section 13).
- Delta updates.
- Signing the files themselves. Hangar stores and serves what it is given, and verifies the
  SHA-256. Code signing (MCUboot, Authenticode, Apple notarisation, APK signing) is the
  publisher's and client's business; an optional manifest signature (section 6) covers
  clients that don't trust TLS alone.
- Platform-specific feed formats in v1 (Sparkle appcast, electron-updater `latest.yml`,
  Squirrel `RELEASES`, Omaha). The data model is built so they can be added later as
  read-only feed adapters over the same releases (section 15).

## 2. Concepts

| Concept | Meaning |
|---|---|
| Product | Anything that takes updates, for example `acme-thermostat` or `acme-desktop`. Slug `[a-z0-9][a-z0-9-]{0,62}`. Has a display name, a description and its channels. |
| Channel | A named stream within a product, for example `stable` or `beta`. Slug, same rules. Each channel points at **at most one current release**. Products get `stable` and `beta` when created; more can be added. |
| Release | One version of a product: semver `version` (`1.2.3`, `1.2.3-beta.1`; build metadata `+...` kept but ignored for ordering), notes (Markdown), optional `requires` (see below) and one or more artifacts. Immutable once **published**, except notes and the yank flag. |
| Platform | A target a product ships for: a slug, same rules, for example `esp32s3`, `windows-x64`, `macos-arm64`, `linux-amd64`, `android`, or `any` for platform-independent files. Defined per product; every product starts with `any`. |
| Artifact | A file in a release: `name` (for example `app-1.2.3-setup.exe`), `platform`, `role` (`installable` or `extra`), `size`, `sha256` (hex), `content_type`, storage key. A release has **at most one `installable` artifact per platform**; that is the file a client on that platform installs. `extra` artifacts (debug symbols, map files, checksums) are kept for people and listed but never offered as the update. |
| Install | A running copy of a product that checks for updates and has an ID (section 13). |
| Publication | A release becoming current on a channel. Kept as history: who, when, from which previous release. |

`requires` is an object of free string keys and values, for example
`{"hw": ">=B", "os": ">=14.0", "min_from": "1.4.0"}`. Hangar stores it, shows it and
returns it; it never interprets it, except that clients may send their facts as
`req.<key>=<value>` query parameters, which are recorded on the install (section 13) and
ignored otherwise. Each client checks `requires` itself.

Release states: `draft` (artifacts can still be added or removed, invisible to clients),
`published` (frozen, can be put on channels), `yanked` (removed from every channel; a
yanked release is never served by the manifest, and its artifact downloads return 410).

## 3. Architecture

```
            browser (React UI, same origin)      CI (curl / GitHub Actions)
                   |  session cookie                 |  Bearer access token
                   v                                 v
   +------------------- hangar (Go) -------------------------------+
   |  /auth/*  OIDC code flow + PKCE (confidential client, BFF)    |
   |  /api/v1/* publisher API  (session or bearer)                 |
   |  /v1/*     client API      (public, cacheable)                |
   |  storage: s3 | fs          db: sqlite | postgres               |
   +---------------------------------------------------------------+
                   |                          |
             S3-compatible bucket        OIDC provider (Gatehouse)
```

- `cmd/hangar`: the binary. `hangar serve`, `hangar migrate`, `hangar version`.
- `internal/...`: config, db (gorm + gormigrate, as in Gatehouse), storage, auth, api,
  manifest, web (embeds `ui/dist`).
- `ui/`: React + TypeScript + Vite. Built into `ui/dist` and embedded with `embed.FS`.
- Config: a YAML file (`hangar.example.yaml`) plus `HANGAR_*` environment overrides.
  Secrets can come from files (`*_file` keys).

## 4. Storage

Interface (Go):

```go
type Store interface {
    Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
    Open(ctx context.Context, key string, rng *Range) (io.ReadCloser, ObjectInfo, error)
    Stat(ctx context.Context, key string) (ObjectInfo, error)
    Delete(ctx context.Context, key string) error
    PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) // ErrUnsupported for fs
}
```

Backends:

- `s3`: aws-sdk-go-v2. Config: `endpoint` (empty for AWS), `region`, `bucket`, `prefix`,
  `access_key_id`, `secret_access_key` (or `_file`), `use_path_style` (true for Silo,
  MinIO and most self-hosted servers), `insecure_skip_verify` (dev only). Multipart
  upload for large objects. Tested against a local S3-compatible container in CI.
- `fs`: a directory. Writes go to a temp file and are renamed into place.

Keys: `<prefix>artifacts/<sha256>`. Content-addressed, so the same image uploaded twice
is stored once. An object is deleted only when no artifact row references it.

Uploads are streamed through the server: it hashes while writing, then checks size and
SHA-256 against what the client declared (if it declared them). A mismatch deletes the
object and returns 422. The largest artifact is `limits.max_upload` (default 2 GiB). One
request carries at most `limits.single_put_max` (default 95 MiB, under the 100 MB request
limit of Cloudflare's Free and Pro plans). Anything larger goes up in parts (§8.1).

## 5. Authentication and authorization (publishers)

Hangar is an OIDC relying party for the web UI and an OAuth resource server for the API.

**Browser.** Authorization code flow with PKCE (S256), Hangar as a confidential client
(the backend-for-frontend pattern: tokens never reach JavaScript).
- `GET /auth/login?return_to=/...` redirects to the provider.
- `GET /auth/callback` exchanges the code, validates the ID token, and creates a server-side
  session. The cookie `hangar_session` is HttpOnly, Secure, SameSite=Lax, and lasts 12 h by
  default.
- `POST /auth/logout` ends the session and, if the provider supports it, redirects to its
  `end_session_endpoint`.
- `GET /api/v1/me` returns `{sub, name, email, roles[]}`, or 401.
- State-changing requests with a session cookie must carry the header
  `X-Hangar-CSRF: <token from /api/v1/me>`.

**Bearer.** `Authorization: Bearer <access token>`, for CI and scripts. A JWT access token
is validated as Gatehouse's resource-server guide requires (any compliant issuer works):
- `typ` is `at+jwt` (configurable, since some providers send `JWT`);
- the `alg` is on an asymmetric allowlist;
- the signature checks out against the JWKS from discovery, refetched when the `kid` is
  unknown, rate-limited;
- `iss` matches exactly;
- `aud` contains the configured `audience`;
- `exp` and `nbf` hold, with 30 s leeway.

Opaque tokens can be checked by RFC 7662 introspection instead, when `introspection` is
configured.

**Roles.** Taken from a configurable claim path, by default `roles`. The path can point
inside `resource_access` for Gatehouse client roles, or at `groups`.

| Role | Can |
|---|---|
| `hangar:viewer` | read everything in the publisher API (drafts, history, all channels) |
| `hangar:publisher` | create releases, upload artifacts, publish, edit notes, promote, yank |
| `hangar:admin` | everything, plus products and channels |

The role names are configurable. With `auth.allow_any_user: true` every signed-in user is a
viewer. Clients that act as themselves (client credentials, so no roles claim) get a role
from `auth.service_clients` by client ID. A bearer token may also carry the scopes
`hangar.read` and `hangar.publish`. Scopes only narrow what the role allows (`hangar.read`
caps it at viewer) and never grant anything on their own.

Every state change writes an audit row: who (`sub` and `name`), what, when, and the
before and after state. The audit log is shown in the UI.

## 6. Manifest

The client-facing document. JSON, UTF-8, `Content-Type: application/json`.

```json
{
  "product": "acme-thermostat",
  "channel": "stable",
  "platform": "esp32s3",
  "version": "0.2.0",
  "url": "https://updates.example.com/v1/artifacts/7faeac58…/thermostat-0.2.0.bin",
  "name": "thermostat-0.2.0.bin",
  "content_type": "application/octet-stream",
  "size": 1512731,
  "sha256": "7faeac58…8d106ac",
  "requires": {"hw": ">=B"},
  "released_at": "2026-12-22T15:04:05Z",
  "notes_url": "https://updates.example.com/v1/acme-thermostat/releases/0.2.0/notes",
  "notes": "Short plain-text summary (first 280 chars of the notes, Markdown stripped)",
  "sig": "base64url(ed25519 signature)",
  "kid": "2026-12"
}
```

Rules:

- `product`, `channel`, `platform`, `version`, `url`, `name`, `size` and `sha256` are always
  present. `requires`, `notes`, `notes_url`, `sig` and `kid` are omitted when not applicable.
- The artifact is the release's `installable` artifact for the requested platform. With no
  `platform=` parameter: the `any` artifact, or the only installable one if the release has
  exactly one; otherwise `400 {"error":"platform_required","platforms":[...]}`. A release
  with no artifact for the requested platform answers `404 {"error":"no_artifact"}`.
- `url` is **absolute and on the same host** as the manifest by default. Constrained
  clients (microcontrollers, locked-down apps) often trust one CA for one host. `manifest.redirect_downloads: true` makes `url`
  a short-lived presigned S3 URL instead, for deployments whose clients can follow it.
- `sig` is optional, present when `signing.key_file` (Ed25519) is configured. It signs the
  manifest's canonical form: the JSON object without `sig` and `kid`, keys sorted,
  no insignificant whitespace (RFC 8785 JCS). Public keys are at `/v1/keys`.
- An empty channel answers `404` with `{"error":"no_release"}`.

## 7. Client API (public)

No auth. Rate-limited per IP (configurable). CORS `*` for GET.

### 7.1 `GET /v1/{product}/{channel}/manifest.json`

Returns the current release on the channel. Responses carry `ETag` (a hash of the
manifest) and `Cache-Control: public, max-age=60` (configurable). The endpoint honours
`If-None-Match` and answers `304`.

Optional query parameters, which let a client ask "is there something newer for me":

- `current=<version>`: if the channel's release is not newer than `current` by semver, the
  answer is `204 No Content`.
- `platform=<slug>`: which artifact to offer (section 6).

### 7.2 `GET /v1/artifacts/{sha256}/{name}`

Streams the artifact. It supports `Range` (a single range, `206`), `HEAD`, `ETag`
(`"<sha256>"`) and `Content-Length`, plus `Accept-Ranges: bytes`. The content type is the
artifact's own, by default `application/octet-stream`.

- `410` if every release holding this artifact is yanked.
- `404` if the artifact is unknown, or is only in drafts.

### 7.3 `GET /v1/{product}/releases` and `GET /v1/{product}/releases/{version}`

Published, non-yanked releases, newest first. The list holds `version`, `released_at`,
`channels[]` (where each release is current) and `notes` (the full Markdown), plus the
same artifact fields as the manifest. `.../{version}/notes` returns `text/markdown`.

These are for clients that show a changelog before installing.

### 7.4 Installs

See section 13 for install-aware manifests and reports.

### 7.5 `GET /v1/keys`

Returns `{"keys":[{"kid":"...","alg":"Ed25519","x":"base64url public key"}]}`.

## 8. Publisher API

Base `/api/v1`, JSON. Auth is a session plus the CSRF header, or a bearer token. Errors are
`{"error":"<code>","message":"<human text>"}` with a matching status: 400 bad input,
401 not signed in, 403 role missing, 404, 409 conflict, 413 too large, 422 checksum
mismatch.

| Method and path | Role | Does |
|---|---|---|
| `GET /me` | any | Who am I, roles, CSRF token |
| `GET /products` | viewer | List |
| `POST /products` | admin | `{slug, name, description}`. Creates `stable` and `beta` |
| `PATCH /products/{p}` | admin | Name, description |
| `DELETE /products/{p}` | admin | Only if it has no published releases |
| `GET /products/{p}/platforms` | viewer | List |
| `POST /products/{p}/platforms` | admin | `{slug, name}` |
| `DELETE /products/{p}/platforms/{pl}` | admin | Only if no artifact uses it |
| `GET /products/{p}/channels` | viewer | Channels with their current release |
| `POST /products/{p}/channels` | admin | `{slug, name}` |
| `DELETE /products/{p}/channels/{c}` | admin | Only if empty |
| `GET /products/{p}/releases?state=&limit=&cursor=` | viewer | All states |
| `POST /products/{p}/releases` | publisher | `{version, notes, requires}`. Creates a draft. 409 if the version exists |
| `GET /products/{p}/releases/{v}` | viewer | With its artifacts, channels and history |
| `PATCH /products/{p}/releases/{v}` | publisher | `notes` (any state); `requires` (draft only) |
| `DELETE /products/{p}/releases/{v}` | publisher | Draft only |
| `PUT /products/{p}/releases/{v}/artifacts/{name}` | publisher | Raw body upload. Headers: `Content-Length`, `X-Hangar-Platform` (default `any`, must exist on the product); optional `X-Hangar-Role` (`installable` default, or `extra`), `Content-Type` and `X-Hangar-SHA256`. Draft only. Replaces an artifact of the same name. 409 if another installable artifact exists for that platform |
| `POST /products/{p}/releases/{v}/artifacts/{name}/form` | publisher | The same, as a `multipart/form-data` file field `file`, for the browser |
| `DELETE /products/{p}/releases/{v}/artifacts/{name}` | publisher | Draft only |
| `POST /products/{p}/releases/{v}/publish` | publisher | Draft to published. Needs at least one `installable` artifact |
| `POST /products/{p}/releases/{v}/yank` | publisher | `{reason, promote_rolling?}`. Removes it from every channel, as in 13.3: a yanked rolling release ends the rollout; a yanked base falls back to the channel's most recent earlier base that is still published (or, with nothing rolling and no such base, empties the channel). If the yanked release is the base under a rollout and there is no earlier base, the yank is refused with 409 `rollout_needs_base` unless `promote_rolling: true` sends the rolling release to 100 % |
| `PUT /products/{p}/channels/{c}/release` | publisher | `{version}`. Make it current. Version must be published, not yanked. Moving to an older version requires `{"allow_downgrade": true}` |
| `GET /products/{p}/channels/{c}/history` | viewer | Publications, newest first |
| `GET /audit?limit=&cursor=` | admin | Audit log |

### 8.1 Chunked uploads

A file larger than one request may carry (`single_put_max`), or one sent over a slow or
unreliable link, goes up in parts. A single PUT (or form upload) larger than
`min(max_upload, single_put_max)` is refused with 413 `use_chunked_upload`. The limits are
in `GET /api/v1/info`: `max_upload`, `single_put_max`, `part_size_min` and
`part_size_max`.

The routes need the publisher role, and the CSRF header with a session, like the other
uploads. They work only while the release is a draft. Base:
`/api/v1/products/{p}/releases/{v}/uploads`.

| Method and path | Does |
|---|---|
| `POST .../uploads` | Body `{name, platform, role, size, sha256?, content_type?}`. The rules are those of the single PUT: the name, platform, role and draft checks, and 409 `platform_taken`. `size` (≥ 1 byte) is at most `max_upload` (413 `too_large`). 507 `insufficient_storage` if the staging disk lacks `size` plus a margin. Returns 201 with the upload: `{id, name, platform, role, size, sha256, content_type, part_size, part_size_min, part_size_max, received_bytes: 0, next_part: 1, expires_at}` (`part_size` is `part_size_max`, the suggested ceiling) |
| `PUT .../uploads/{id}/parts/{n}` | Raw body with `Content-Length`; optional `X-Hangar-Part-SHA256` (hex) for the part. See the rules below. Returns `{received_bytes, next_part, complete}`, where `complete` means every byte is in |
| `GET .../uploads/{id}` | The upload as above, with `received_bytes` and `next_part`, to resume after a dropped connection or a server restart |
| `POST .../uploads/{id}/complete` | Checks that `received_bytes == size`, else 409 `incomplete`. Then it checks the SHA-256 computed across the parts against `sha256` if one was declared. On a mismatch it discards the upload and returns 422 `checksum_mismatch`. Otherwise it creates the artifact, audited, and answers exactly as the single PUT does (201, or 200 when it replaced one of the same name) |
| `DELETE .../uploads/{id}` | Abandons it and removes the staged data. 204 |

**Parts.**
- Parts are numbered from 1 and sent **in order**, one at a time.
- `n` must be `next_part`. If `n` is lower, the part is already in (its response was
  lost) and the answer is 409 `part_received` with `{received_bytes, next_part}`, so carry
  on from `next_part`. If `n` is higher, the answer is 409 `part_out_of_order` with the
  same fields.
- A second request for a part that is still arriving gets 409 `part_in_progress`.
- A part may be any size from `part_size_min` to `part_size_max`, and the size may change
  from one part to the next. Only the last part (the one that brings `received_bytes` to
  `size`) may be smaller than `part_size_min`. A part that is too big, too small or past
  `size` gets 400 `bad_part_size`.
- `part_size_min` is 5 MiB with S3 storage (S3's multipart minimum) and 1 MiB otherwise.
  `part_size_max` is `limits.part_size_max` (default 32 MiB, at most 95 MiB).
- A part whose body is cut short, or whose `X-Hangar-Part-SHA256` doesn't match (422
  `part_checksum_mismatch`), is not counted. Send it again with the same `n`.
- At most 10,000 parts.
- A part without `Content-Length` gets 411 `length_required`. A part whose body is cut short
  gets 400 `part_incomplete` (if the answer still reaches the client). Any request to an
  expired upload gets 410 `expired`.

**Choosing a part size.** Each part is one HTTP request, and reverse proxies limit how long
reading a request body may take: Traefik's default `readTimeout` is 60 s, and Cloudflare
cuts a request at about 100 s. Clients should aim for parts that take about 20 to 30 s
on their uplink, whatever its speed. `hangar publish` starts at 8 MiB and sizes each next
part from the measured throughput, for about 20 s a part, within the bounds.

**Server side.**
- The SHA-256 is computed incrementally. The hash state is saved after every part, so a
  resume works after a restart.
- With S3 storage, the parts go straight into an S3 multipart upload. Otherwise they are
  appended to a file in `storage.staging_dir` (default `<data dir>/staging`, never a
  tmpfs).
- No part is held in memory.
- An upload expires `limits.upload_ttl` (default 24 h) after its last part. Expired uploads
  are swept, with their staged data or S3 multipart upload. Deleting the release or the
  product removes its uploads.

**CI example.** These are the steps to document in the README:
1. Fetch a token with the client-credentials grant from Gatehouse.
2. `POST` a release.
3. `PUT` the artifact.
4. `POST` publish.
5. `PUT` the `beta` channel's release.

Ship a tiny `hangar publish` subcommand that does steps 2 to 5, with flags or environment
variables for the token.

## 9. Web UI

React + TypeScript + Vite; router; no heavy UI kit (CSS modules or plain CSS with tokens).
Light and dark themes follow the system. It follows the same visual approach as Gatehouse:
clean, calm and readable.

Pages:
- **Sign in:** the "Sign in with <provider name>" button.
- **Products:** a list with each channel's current version.
- **Product page:** a channel strip at the top (each channel: current version, published
  when, by whom; "Promote" and "Change" actions), a releases table (version, state,
  date, channels, size) and a "New release" button.
- **New and edit release:**
  - fields for version and `requires` (key/value rows);
  - a Markdown notes editor with a live preview;
  - a drag-and-drop artifact upload with a platform picker and installable/extra toggle
    per file, a progress bar, which computes the SHA-256 in the
    browser (Web Crypto, streaming via a worker) and sends it as `X-Hangar-SHA256`;
  - a list of artifacts, each with size and SHA-256 and a copy button;
  - a Publish button with a confirmation step.
- **Release page:**
  - the rendered notes (sanitised Markdown);
  - artifacts, with download links;
  - the channels it is on;
  - its history;
  - a "Yank" button that needs a reason;
  - "Put on channel…", with a downgrade warning.
- **Audit log (admins):** a filterable table.
- **Settings (admins):** products and channels.

Empty and error states are designed, not left blank. It works at phone width.

## 10. Configuration (example)

```yaml
listen: ":8080"
public_url: "https://updates.example.com"
database: {driver: sqlite, dsn: "file:/data/hangar.db?_pragma=busy_timeout(5000)"}
storage:
  driver: s3
  s3:
    endpoint: "https://silo.example.com"
    region: "us-east-1"
    bucket: "hangar"
    prefix: ""
    access_key_id_file: /run/secrets/s3_key
    secret_access_key_file: /run/secrets/s3_secret
    use_path_style: true
auth:
  issuer: "https://auth.example.com"
  client_id: "hangar"
  client_secret_file: /run/secrets/oidc_secret
  audience: "https://updates.example.com"
  roles_claim: "roles"
  roles: {viewer: "hangar:viewer", publisher: "hangar:publisher", admin: "hangar:admin"}
  allow_any_user: false
manifest: {cache_max_age: 60, redirect_downloads: false}
signing: {key_file: /run/secrets/manifest_ed25519.pem, kid: "2026-12"}
limits: {max_upload: 64MiB, client_rps_per_ip: 5}
```

## 11. Operations

- `GET /healthz` (liveness) and `GET /readyz` (db + storage reachable).
- Metrics are OpenTelemetry instruments, served in the Prometheus format at `/metrics` (on
  an optional separate `metrics_listen`) and optionally pushed over OTLP with traces
  (`telemetry`, the same keys as Gatehouse). They count requests by route and status,
  manifest hits by product and channel, bytes served, and uploads.
- Structured logs (slog, JSON). Request IDs go in the logs and the `X-Request-ID` header.
- Docker image `ghcr.io/imposter/hangar` (distroless, non-root).
- `compose.yaml`: Hangar, Gatehouse as the OIDC provider, and an S3-compatible store (Silo;
  MinIO's image as a documented alternative), with a seeded bucket and a Gatehouse client
  config in `examples/`.
- GitHub Actions: lint, test (with a real S3-compatible container), build, and push the
  image on tags.

## 12. Security notes

- The client API is read-only (apart from install reports) and public. Never put secrets in notes or in artifact names.
- Uploads are hashed server-side. Clients must check `sha256`, and should also
  verify whatever code signature their platform requires.
- Notes are sanitised Markdown (no raw HTML) in the UI and returned as text to clients.
- A session cookie needs CSRF protection on every state change.
- Downgrade protection is the client's job (Hangar refuses accidental channel downgrades).
- Rate limits apply to the client API and to authentication failures.

## 13. Installs, channel assignment and staged rollouts

An **install** is any running copy of a product that identifies itself: a device, a
desktop or phone app installation, a server, a container. This section **supersedes the
analytics non-goal** in section 1 as far as installs go.

### 13.1 Install records

An install is identified by `(product, install_id)`. `install_id` is chosen by the client
and must be stable: `[A-Za-z0-9._:-]{1,128}`. Examples: a device's factory MAC, a UUID
an app generates on first run, a machine ID. Hangar stores:

- `install_id`, `product`, `platform` (last reported), `name` (admin-editable, optional),
  `tags[]` (admin-editable);
- `requested_channel` (what the install last asked for), `assigned_channel` (admin
  override, nullable), `pinned_version` (admin hold, nullable);
- `version` (last reported), `facts` (the last reported `req.*` parameters, e.g.
  `{"hw":"B"}`);
- `first_seen`, `last_seen`, `last_ip` (truncated to /24 or /48 unless
  `installs.store_full_ip`);
- `last_result` (`ok | failed | rolled_back | none`), `last_result_version`,
  `last_result_at`.

An install is created on first contact if the product's `auto_register` is true (the
default). Otherwise unknown installs get the plain channel manifest and are not stored.

**Install key (optional).** When a product has an install key (generated in the UI and
stored only as a hash), install endpoints require `X-Hangar-Install-Key: <key>`. Without
the header they answer 401 and nothing is stored. An install ID is not a secret: without
a key, anyone can read an install's manifest (public anyway) or post a report for it. The
UI says so.

### 13.2 Effective release for an install

The release is chosen in this order:

1. `pinned_version`, if set: that release, provided it is published and not yanked.
   Otherwise fall through and flag the install "pin invalid".
2. The channel: `assigned_channel` if set, otherwise `requested_channel`, otherwise the
   product's `default_channel` (`stable`).
3. That channel's current release, subject to its rollout (13.3).

The artifact is then chosen for the install's platform as in section 6.

### 13.3 Staged rollouts

Putting a release on a channel (`PUT .../channels/{c}/release`) takes an optional
`rollout_percent`, 1–100, default 100. A channel is a **base** (the last release that
reached 100 % on it) plus, during a rollout, one **rolling** release with a percent. An
install is in the rollout if `fnv1a64(install_id + "/" + version) mod 10000 < percent * 100`.
Installs outside it get the base. Raising the percent never drops an install that was
already in, and at 100 % the rolling release becomes the base.

- Putting a new release on while another is rolling replaces the rolling one. The base
  stays, so a release that never reached 100 % never becomes what everyone else gets.
- Putting the base back on ends the rollout. A base can't be staged back below 100 %
  (409 `fully_rolled_out`); put another release on instead.
- Yanking the rolling release ends the rollout, and everyone gets the base.
- Yanking the base during a rollout makes the most recent earlier base that is still
  published the base. With none, the yank is refused (409 `rollout_needs_base`) unless the
  publisher passes `promote_rolling: true`, which sends the rolling release to 100 %.
  Clients are never left with nothing because of a yank.
- Yanking the base with nothing rolling falls back to the most recent earlier base that is
  still published, or empties the channel.

Anonymous clients (the channel manifest of section 7.1) get the new release only at 100 %,
unless `rollouts.anonymous_follow_new` is set.

API: `PATCH /api/v1/products/{p}/channels/{c}/rollout` with `{"percent": N}`, publisher
role. The UI's channel strip shows the percent and a slider with steps 1, 5, 10, 25, 50
and 100.

### 13.4 Install API (public, optional key)

`GET /v1/{product}/installs/{install_id}/manifest.json?channel=<requested>&current=<version>&platform=<slug>&req.<k>=<v>`

- Upserts the install: last_seen, version from `current`, platform, facts,
  requested_channel.
- Returns the effective release's manifest: section 6's body plus `"install_channel"` (the
  channel actually used) and `"pinned": true` when held.
- ETag/`If-None-Match` and `current=` → 204 as in section 7.1. A pinned install whose
  `current` differs from the pin gets the pin even if it is older. That is an intentional
  downgrade, marked `"downgrade": true`.

`POST /v1/{product}/installs/{install_id}/report`

- Body: `{"version":"0.2.0","result":"ok|failed|rolled_back","detail":"short text","platform":"esp32s3"}`.
- Returns 202. Stores last_result and appends to the install history, keeping the last 100
  per install.

Both endpoints are rate-limited per install and per IP.

### 13.5 Publisher API additions

| Method and path | Role | Does |
|---|---|---|
| `GET /products/{p}/installs?channel=&version=&platform=&tag=&seen_within=&q=&limit=&cursor=` | viewer | List, with the effective channel and release computed |
| `GET /products/{p}/installs/{id}` | viewer | Detail plus history |
| `PATCH /products/{p}/installs/{id}` | publisher | `{name, tags, assigned_channel (null clears), pinned_version (null clears)}` |
| `POST /products/{p}/installs/bulk` | publisher | `{ids[], set: {assigned_channel?, pinned_version?, add_tags?, remove_tags?}}` |
| `DELETE /products/{p}/installs/{id}` | admin | Forget it (it re-registers on next contact) |
| `POST /products/{p}/install-key` | admin | Rotate; returns the key once |
| `DELETE /products/{p}/install-key` | admin | Remove the requirement |
| `PATCH /products/{p}/channels/{c}/rollout` | publisher | `{percent}` |

The product summary gains counts: installs total, seen in the last 24 h, per version, per
channel and per platform. Every change is audited.

### 13.6 UI additions

- **Installs page** per product:
  - a table with name or ID, platform, effective channel (marked when overridden),
    version (with an "update pending" badge when behind), last seen (relative), last
    result and tags;
  - filters;
  - multi-select bulk actions: move to channel, pin to version, clear override, tag.
- **Install page:** its fields, the editable override and pin, its facts, and its
  check-in and report history.
- **Product page:** an adoption bar per channel (installs on the current release), the
  rollout slider, and per-platform counts.

### 13.7 Clients

A client with an install ID uses the install manifest URL and reports after every update
attempt. A user-facing channel choice (a setting in an app, or a phone app configuring a
device) sets `channel=`, the *requested* channel. An admin assignment overrides it, and
the manifest's `install_channel` tells the client which is in force so its UI can say so.

## 14. Client integration notes (non-normative)

**A constrained device (example: a Zephyr + MCUboot device).**
- Manifest URL: `https://<host>/v1/<product>/<channel>/manifest.json`.
- Check `product` against itself, `version` greater than its own, and `requires.hw` against
  its hardware revision.
- Stream `url` to the secondary slot, check `size` and `sha256`, then mark for test and
  reboot. MCUboot verifies the signature, and the app confirms the image after a healthy
  boot.
- Trust the update host's root CA only.

**A phone app pushing over Bluetooth.**
- Fetch the manifest and the release notes, and show them.
- Download `url`, check `sha256`, then send the image to the device over its BLE update
  transport (for Zephyr: MCUmgr/SMP image upload, test, reset).
- Afterwards, read the device's version to confirm.

**A desktop app.** Generate a UUID on first run as the install ID. Check the install
manifest with `platform=windows-x64` (or similar) on start and daily. Download, verify the
`sha256` and the platform code signature, install on the next restart, then report.

**A server or container.** Use the machine ID or the hostname as the install ID, and
`platform=linux-amd64`. A small agent or cron job can poll and report.

## 15. Feed adapters (future)

Read-only adapters can expose the same releases in formats existing updaters understand,
for example:

- `GET /v1/{product}/{channel}/appcast.xml` for Sparkle;
- `.../latest.yml` for electron-updater;
- `.../RELEASES` for Squirrel.Windows.

They are not part of v1, but the data model (platforms, installable artifacts, notes,
`requires`) is chosen so that they need no schema change.
