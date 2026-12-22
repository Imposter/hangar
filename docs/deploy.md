# Deployment

[← Back to the README](../README.md)

Hangar is one process. It needs a database (a SQLite file, or PostgreSQL), somewhere for
images ([storage](storage.md)) and an OpenID Connect provider ([Gatehouse](gatehouse.md)).

## Container

The image is `ghcr.io/imposter/hangar` (distroless, non-root user 65532). It reads
`/etc/hangar/hangar.yaml`, serves port 8080 and keeps its data in `/data`.

```yaml
services:
  hangar:
    image: ghcr.io/imposter/hangar:latest
    restart: unless-stopped
    ports: ["127.0.0.1:8080:8080"]   # behind a TLS reverse proxy
    volumes:
      - ./hangar.yaml:/etc/hangar/hangar.yaml:ro
      - ./secrets:/run/secrets:ro
      - hangar-data:/data
    read_only: true
    tmpfs: [/tmp]
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
volumes:
  hangar-data:
```

A bind-mounted data folder must be writable by user 65532.

Start from [`hangar.example.yaml`](../hangar.example.yaml). `database.dsn` should be in
`/data`. Every key can also be set as `HANGAR_<PATH>`, for example
`HANGAR_STORAGE_S3_BUCKET`, and secrets can be read from files (`*_file`).

## Binary

```sh
cd ui && npm ci && npm run build && cd ..     # the UI is embedded from ui/dist
CGO_ENABLED=0 go build -o hangar ./cmd/hangar
./hangar serve --config hangar.yaml
```

## TLS

Hangar speaks plain HTTP. Put a reverse proxy in front, set `public_url` to the public
https URL and list the proxy in `trusted_proxies` (for rate limits and audit). With Caddy:

```
updates.example.com {
	reverse_proxy 127.0.0.1:8080
}
```

Some clients trust a single CA (a microcontroller, say), so check that the proxy's certificate chains to it. The
proxy must allow request bodies as large as `limits.max_upload` (64 MiB by default), and
should pass `Range` requests through.

## Health and metrics

- `GET /healthz`: the process is up.
- `GET /readyz`: the database and storage are reachable.
- `GET /metrics`: Prometheus text format, from OpenTelemetry instruments. Set
  `metrics_listen` to serve it on its own address, or block the path at the proxy.
- OTLP: set `telemetry.otlp.endpoint` to push metrics to a collector, and
  `telemetry.traces.enabled: true` for traces. The keys are the same as Gatehouse's, and
  Hangar continues a Gatehouse trace through `traceparent`. See
  [`hangar.example.yaml`](../hangar.example.yaml).

## Backups and upgrades

Back up the database and the bucket (or the storage folder) together, and the manifest
signing key if you use one. Images are content-addressed, so copying the bucket after the
database never leaves a release pointing at a missing file, as long as nothing was deleted
in between.

To upgrade, replace the image and restart. The database schema is migrated on start
(`hangar migrate` does only that). Take a backup first.

## CI and images

[`.github/workflows/ci.yml`](../.github/workflows/ci.yml) runs on every push and pull
request:

| Job | Does |
|---|---|
| `go` | gofmt, vet and tests (race detector), with a real Silo server for the S3 tests |
| `ui` | `npm ci`, lint, test, build |
| `image` | builds linux/amd64 and linux/arm64; publishes `edge` and `sha-<short>` from `main`, and `X.Y.Z`, `X.Y`, `latest` from a `vX.Y.Z` tag. Pull requests only build. |

The S3 tests run when these are set, and are skipped otherwise:

| Variable | CI value |
|---|---|
| `HANGAR_TEST_S3_ENDPOINT` | `http://localhost:9000` |
| `HANGAR_TEST_S3_BUCKET` | `hangar-test` |
| `HANGAR_TEST_S3_ACCESS_KEY` | the server's access key |
| `HANGAR_TEST_S3_SECRET_KEY` | the server's secret key |

To run them locally, start the compose stack's storage (`docker compose up -d silo silo-init`)
and set the variables to `http://localhost:9000`, `hangar`, `hangar-demo-key` and
`hangar-demo-secret-key`.

A release is a tag: `git tag v0.1.0 && git push origin v0.1.0`.
