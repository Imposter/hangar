# Backend notes

## What is implemented

Everything in [the spec](spec.md) that the backend owns:

- **Client API (§7, §13.4).**
  - Channel manifests with platform selection (`platform_required` / `no_artifact`),
    `current=` → 204, ETag/304 and optional presigned redirects.
  - Install manifests: auto-register, install key, `req.*` facts, and resolution in the
    order pin → assigned → requested → default. A downgrade is flagged.
  - Install reports.
  - Artifact downloads: Range, HEAD, If-None-Match, 410 for yanked.
  - Releases, notes (`text/markdown`) and `/v1/keys`.
  - CORS on all of it, and a per-IP rate limit.
- **Publisher API (§8, §13.5).**
  - Products, platforms, channels, releases, artifacts, publish, yank and channel moves.
  - Staged rollouts, history, installs (list with filters, detail, patch, bulk, delete),
    install keys and the audit log.
- **Auth.**
  - OIDC code flow with PKCE (BFF), with server-side sessions in the database.
  - CSRF header.
  - JWT bearer validation: typ/alg/iss/aud/exp/nbf, with a rate-limited JWKS refetch.
  - Optional RFC 7662 introspection.
  - Roles from a configurable claim path, plus scopes.
  - Dev mode.
- **Storage.** fs and S3 (endpoint, path-style, multipart, presign) behind one `Store`.
  Uploads stream and hash as they go, and are content-addressed.
- **Database.** SQLite (pure Go, modernc) or PostgreSQL, migrated with gormigrate.
- **Manifests.** Signed with Ed25519 over RFC 8785 JCS. Retired keys stay published.
- **Operations.** `/healthz`, `/readyz` (database and storage), and OpenTelemetry metrics
  served as Prometheus `/metrics` (optionally on `metrics_listen`). There is optional OTLP
  export of metrics and traces (`telemetry`, as in Gatehouse), with server, database,
  storage and OIDC-client spans. Also `X-Request-ID` and slog JSON logs.
- **CLI.**
  - `hangar serve`, `hangar migrate`, `hangar version`.
  - `hangar keygen --out key.pem`.
  - `hangar publish` (a token or client credentials; create, upload, publish, put on
    channels). It can be rerun after a failure.
- Chunked uploads (spec section 8.1) are in `internal/server/chunked.go` and
  `internal/db/uploads.go`. The fs store stages parts in `storage.staging_dir`. S3 uses
  native multipart uploads (`storage.Multipart`). `hangar publish` uploads in parts above
  `single_put_max`, and adapts the part size to about 20 s per part.

The choices the spec leaves open are in [decisions.md](decisions.md).

## Deviations from the spec

- None in paths, fields or status codes that I know of. The additions (`/api/v1/info`,
  `GET /products/{p}`, the publisher download, the multipart upload endpoint, logout's
  JSON answer) are listed in decisions.md.
- The S3 test (`internal/storage`, `TestS3`) was **not run locally**: the Docker daemon
  (Rancher Desktop) wasn't running. CI runs it against Silo through the
  `HANGAR_TEST_S3_*` variables.
- The race detector wasn't run locally (no C compiler on this machine). CI runs `go test
  -race`.
- S3 multipart uses `feature/s3/manager`. It is deprecated, but it still works with the
  pinned aws-sdk-go-v2. Its replacement needs a newer Go than 1.25.

## Run it locally

```yaml
# hangar.yaml
listen: "127.0.0.1:8080"          # dev mode needs a loopback address
public_url: "http://127.0.0.1:8080"
log: {format: text}
auth:
  dev_user: {sub: dev, name: Developer, roles: [admin]}
# storage and database default to ./data/objects and ./data/hangar.db
```

```sh
go run ./cmd/hangar keygen --out signing.pem   # optional; add signing.key_file to sign manifests
go run ./cmd/hangar serve --config hangar.yaml
curl -X POST -H 'Authorization: Bearer dev' -H 'Content-Type: application/json' \
  -d '{"slug":"demo"}' http://127.0.0.1:8080/api/v1/products
go run ./cmd/hangar publish --server http://127.0.0.1:8080 --token dev \
  --product demo --version 1.0.0 --notes "First" --artifact ./app.bin --channel stable
curl http://127.0.0.1:8080/v1/demo/stable/manifest.json
```

Open http://127.0.0.1:8080/ for the UI (build it first with `npm ci && npm run build` in
`ui/`, or run Vite's dev server against this port).

## Tests

`go test ./...` covers:

- semver;
- JCS (the RFC 8785 vectors) and signatures;
- the claim path;
- roles and scopes;
- the JWT validator (RS256, ES256, a bad alg, typ or aud, and the JWKS refetch limit);
- the database rules: drafts, the downgrade guard, yank fallback, paging, resolution
  order, rollout bucketing stability, staged rollouts;
- config (env overrides, `*_file`, validation, dev-mode loopback refusal);
- the fs store;
- range parsing.

There are also httptest integration tests:

- the full publish flow;
- the install flow (rollouts, pins, reports, bulk, install keys);
- the OIDC session flow against a fake provider;
- dev mode.

Optional tests:

- Postgres runs with `HANGAR_TEST_POSTGRES_DSN`.
- S3 runs with `HANGAR_TEST_S3_ENDPOINT`, `HANGAR_TEST_S3_ACCESS_KEY` and
  `HANGAR_TEST_S3_SECRET_KEY` (and optionally `HANGAR_TEST_S3_BUCKET` and
  `HANGAR_TEST_S3_REGION`).
