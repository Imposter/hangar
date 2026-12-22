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
proxy should pass `Range` requests through.

## Large uploads and proxies

An artifact can be up to `limits.max_upload` (2 GiB by default; at most 5 GiB with S3).
One request carries at most `limits.single_put_max` (95 MiB by default). Larger files go
up in parts ([chunked uploads](spec.md#81-chunked-uploads)), and `hangar publish` switches
to parts by itself. A part is 1 MiB (5 MiB with S3) to `limits.part_size_max` (32 MiB by
default), and the uploader picks its size. `hangar publish` starts at 8 MiB and sizes each
part from the measured speed so it takes about 20 seconds. If a part fails, it resumes from
the last part the server has.

Because parts adapt to the link, **no proxy timeout needs changing** as long as one part
fits inside the proxy's request timeout. Your proxy needs these settings:

- **Body size.** Allow at least `single_put_max` plus 1 MiB per request, which covers a form
  upload's overhead. For nginx: `client_max_body_size 100m;` (the default is 1m). Caddy and
  Traefik set no body limit by default.
- **Cloudflare** rejects request bodies over 100 MB (on the Free and Pro plans), so keep
  `single_put_max` and `part_size_max` under 95 MiB, as the defaults are. It also drops
  a request with no answer after about 100 seconds.
- **Traefik v3** has an entrypoint `respondingTimeouts.readTimeout` of 60 s by default, and
  it covers the whole request body. At about 20 s per part, that leaves room. For bigger
  parts on fast links, raise it on the entrypoint (`0` turns it off):

  ```yaml
  entryPoints:
    websecure:
      address: ":443"
      transport:
        respondingTimeouts:
          readTimeout: 10m
  ```

- **nginx** buffers request bodies to disk by default. `proxy_request_buffering off;`
  streams them to Hangar instead. `proxy_read_timeout` (60 s) and `client_body_timeout`
  (60 s between reads) are fine at the default part sizes.

Hangar sets its own deadlines per request. An ordinary request gets two minutes, and an
upload gets an hour. A download moves its deadline on with every write, so a large
artifact streams for as long as the client keeps reading.

**Disk space.** With the fs store, parts are written to `storage.staging_dir`, which is
`staging` next to the objects folder (`/data/staging` in the container). The finished
file is renamed into the store, so keep both folders on one filesystem. Hangar won't start
an upload unless the staging disk has the file's size plus 256 MiB free. Otherwise it
answers 507. With S3, parts go straight into an S3 multipart upload and use no local disk.
Don't point `staging_dir` at `/tmp`, which is a small tmpfs in the container. Uploads
left unfinished are dropped `limits.upload_ttl` (24 h) after their last part, along with
their parts.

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
