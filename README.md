<div align="center">

<img src="ui/src/assets/hangar.svg" width="128" height="128" alt="Hangar icon">

# Hangar

**A self-hosted update server for any software.**<br>
Device firmware, desktop and mobile apps, server builds, plugins, data packs: publish releases
with notes, roll them out in stages, and let anything with HTTPS fetch them.

[![CI](https://github.com/Imposter/hangar/actions/workflows/ci.yml/badge.svg)](https://github.com/Imposter/hangar/actions/workflows/ci.yml)
[![Image](https://img.shields.io/badge/image-ghcr.io%2Fimposter%2Fhangar-1f5c4a?logo=docker&logoColor=white)](https://github.com/Imposter/hangar/pkgs/container/hangar)
[![Go](https://img.shields.io/github/go-mod/go-version/Imposter/hangar?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

[Features](#-features) · [Quick start](#-quick-start) · [Clients](#-how-clients-fetch) · [Roadmap](#-roadmap) · [Publish](#-publish) · [Configure](#-configure) · [Docs](#-documentation)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/product-dark.png">
  <img src="docs/screenshots/product-light.png" width="800" alt="A product in Hangar: its channels, rollout and releases">
</picture>

<sub>A product's channels and releases. The UI follows the system's light or dark mode.</sub>

</div>

---

Hangar is one static Go binary with a React web UI inside it. Publishers sign in with any
OpenID Connect provider ([Gatehouse](https://github.com/Imposter/gatehouse) is the worked
example) and upload releases. Clients fetch a small manifest and the file over a plain HTTP
API, and files are kept in any S3-compatible bucket or in a folder. Hangar knows nothing about
your product, platform or file format: you define products, and each has channels, releases,
platforms and **installs** (the running copies that check for updates).

| For example | Platform | Install ID | After downloading |
|---|---|---|---|
| A **microcontroller** (a thermostat) | `esp32s3` | the factory MAC | the bootloader verifies and swaps the image |
| A **desktop app** | `windows-x64`, `macos-arm64` | a UUID made on first run | installs on the next restart |
| A **server** or container | `linux-amd64` | the machine ID | a small agent or cron job installs it |

## ✨ Features

<table>
<tr>
<td width="50%" valign="top">

### 🚀 Releases

- **Products**, each with **channels** (`stable`, `beta` or your own)
- **Platforms**: one installable file per platform in each release, plus extras (symbols, checksums)
- **Semver** releases with **Markdown notes** and free-form `requires`
- **Promote** between channels, with history and downgrade protection
- **Yank** a bad release: its channels fall back to the previous one
- **Staged rollouts** by percentage: raising it never drops an install that was already in

</td>
<td width="50%" valign="top">

### 📡 Clients and installs

- A small, cacheable **manifest** with `ETag`, `Range` downloads and SHA-256
- **Fleet view**: every install's version, platform, channel, last seen and last result
- Per-install **channel override** and **version pin**, one at a time or in bulk
- A **report endpoint** for update results (ok, failed, rolled back), with history
- An optional **install key** per product
- An optional **Ed25519 manifest signature**

</td>
</tr>
<tr>
<td width="50%" valign="top">

### 🔐 Publishing

- **OpenID Connect** sign-in with PKCE; tokens never reach the browser's JavaScript
- **Bearer tokens** for CI (client credentials)
- **Viewer, publisher and admin** roles from your provider
- An **audit log** of every change
- A **`hangar publish`** command for pipelines

</td>
<td width="50%" valign="top">

### 📦 Small to run

- **One static binary**, or a distroless image for amd64 and arm64
- **SQLite** by default, **PostgreSQL** optional
- **S3-compatible** storage (Silo, AWS, MinIO, R2, ...) or local disk
- **OpenTelemetry** metrics (Prometheus `/metrics`, optional OTLP) and traces, `/healthz` and `/readyz`

</td>
</tr>
</table>

<details>
<summary><b>More screenshots</b></summary>

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/products-dark.png">
  <img src="docs/screenshots/products-light.png" width="800" alt="The list of products">
</picture>

<img src="docs/screenshots/installs-light.png" width="800" alt="The installs of a product: versions, channels and last results">

<img src="docs/screenshots/editor-light.png" width="800" alt="Writing a release: notes with preview and a file per platform">

<img src="docs/screenshots/release-light.png" width="800" alt="A published release with its notes and files">

</details>

## 🏁 Quick start

```sh
git clone https://github.com/Imposter/hangar && cd hangar
docker compose up --build
```

| | |
|---|---|
| Hangar | <http://localhost:8080>, sign in as `demo@example.com` / `correct-horse-hangar-demo` |
| Gatehouse (sign-in) | <http://localhost:8081> |
| Silo console (storage) | <http://localhost:9001>, `hangar-demo-root` / `hangar-demo-root-password` |

[`compose.yaml`](compose.yaml) runs Hangar, Gatehouse and
[Silo](https://github.com/pgsty/silo) (the maintained fork of MinIO), creates the bucket and
seeds the demo user. All its passwords are public and its ports are bound to your machine
only: it is for trying Hangar, not for deploying it. See [Deployment](docs/deploy.md).

Then:

1. Add a product, for example `acme-desktop`. It gets `stable` and `beta` channels and the
   `any` platform. Add the platforms you ship, such as `linux-amd64`.
2. Create a release (`0.1.0`), drop in the file for each platform, write the notes and publish.
3. Put it on `stable`, then fetch what a client would:

   ```sh
   # The channel's manifest (anonymous)
   curl "http://localhost:8080/v1/acme-desktop/stable/manifest.json?platform=linux-amd64"
   # One install's manifest: it now shows up on the product's Installs page
   curl "http://localhost:8080/v1/acme-desktop/installs/pc-001/manifest.json?channel=stable&current=0.0.9&platform=linux-amd64"
   # What the client reports after trying the update
   curl -X POST http://localhost:8080/v1/acme-desktop/installs/pc-001/report \
     -d '{"version":"0.1.0","result":"ok","platform":"linux-amd64"}'
   ```

## 📡 How clients fetch

The client API needs no sign-in, so it works from a microcontroller with a TLS stack as well
as from an app or a script. There are two manifest URLs:

| URL | For |
|---|---|
| `GET /v1/{product}/{channel}/manifest.json?platform=&current=` | Anyone: what is current on a channel. A release still rolling out appears here only at 100 % (by default). |
| `GET /v1/{product}/installs/{install_id}/manifest.json?channel=&current=&platform=` | A client with a stable ID: applies its pin, its channel override and the rollout, and records it in the fleet. |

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

The install manifest adds `install_channel` (the channel in force), `pinned` when the install
is held on a version, and `downgrade` when the pin is older than what it runs.

- `current=<version>` answers `204` when there is nothing newer; `If-None-Match` answers `304`.
- Without `platform=`, you get the `any` file, or the only installable one; otherwise the
  answer lists the platforms to choose from.
- Check `product`, `requires`, `size` and `sha256` before installing, and whatever code
  signature your platform needs. Hangar never interprets `requires`; a client can send its
  facts as `req.<key>=<value>` to have them recorded.
- After each attempt, `POST /v1/{product}/installs/{install_id}/report` with
  `{"version": "0.2.0", "result": "ok|failed|rolled_back", "detail": "...", "platform": "esp32s3"}`.
- If the product has an **install key**, send it as `X-Hangar-Install-Key` on both install
  endpoints. An install ID is not a secret: without a key, anyone can post a report for it.

**A microcontroller** polls the manifest, streams `url` into its spare slot, checks the hash
and reboots. **A desktop app** makes a UUID on first run, checks on start and daily, and
installs on the next restart. **A server** can do it from cron:

```sh
base=https://updates.example.com/v1/acme-server
url="$base/installs/$(cat /etc/machine-id)/manifest.json?platform=linux-amd64&current=$(cat /opt/acme/version)"
code=$(curl -sS -o /tmp/update.json -w '%{http_code}' "$url")
[ "$code" = 200 ] || exit 0        # 204: up to date
curl -sSfL -o /tmp/update "$(jq -r .url /tmp/update.json)"
echo "$(jq -r .sha256 /tmp/update.json)  /tmp/update" | sha256sum -c -
```

The full contract is in [the specification](docs/spec.md).

## 📤 Publish

### From the web UI

Open the product, choose **New release**, give it a version and notes, and drop in a file per
platform (the browser computes each SHA-256). **Publish** freezes it; **Put on channel** (or **Promote**
on the channel strip) makes it current, at any rollout percentage.

### From CI

`hangar publish` gets a token with the client-credentials grant, creates the release, uploads
the files, publishes and puts it on a channel. Run it again after a failure and it continues.
Give the CI client a role in Hangar's config with `auth.service_clients: {hangar-ci: publisher}`.
Its token carries no roles, and scopes alone never grant anything.

```sh
export HANGAR_CLIENT_ID=hangar-ci HANGAR_CLIENT_SECRET=...
hangar publish --server https://updates.example.com --token-url https://auth.example.com/token \
  --product acme-desktop --version 1.2.0 --notes-file CHANGELOG.md --channel beta \
  --artifact app-linux#linux-amd64 --artifact app.exe#windows-x64 --extra symbols.zip
```

`--rollout 10` starts a staged rollout, and `hangar publish --help` lists the rest.

[`examples/github-actions-publish.yml`](examples/github-actions-publish.yml) is a complete
workflow: build for several platforms, get a token, publish them as one release to `beta`. See
[Gatehouse](docs/gatehouse.md) for the CI client.

## ⚙️ Configure

One YAML file, with `HANGAR_*` environment overrides (`auth.client_secret` is
`HANGAR_AUTH_CLIENT_SECRET`) and `*_file` keys for secrets. Start from
[`hangar.example.yaml`](hangar.example.yaml). The compose stack uses
[`examples/hangar.compose.yaml`](examples/hangar.compose.yaml).

```sh
docker run -d --name hangar -p 8080:8080 \
  -v "$PWD/hangar.yaml:/etc/hangar/hangar.yaml:ro" \
  -v hangar-data:/data \
  ghcr.io/imposter/hangar:edge
```

| Tag | Built from |
|---|---|
| `edge` | the latest commit on `main` |
| `sha-<short>` | one commit on `main` |
| `X.Y.Z`, `X.Y`, `latest` | a release tag |

## 📚 Documentation

| Guide | What it covers |
|---|---|
| [Specification](docs/spec.md) | Concepts, the client and publisher APIs, roles, installs and rollouts, configuration |
| [Deployment](docs/deploy.md) | TLS, data and backups, upgrades, metrics, CI and images |
| [Gatehouse](docs/gatehouse.md) | Setting up sign-in, roles and the CI client |
| [Storage](docs/storage.md) | Silo, MinIO, AWS S3, other S3 servers, local disk, bucket permissions |

## 🗺 Roadmap

Read-only **feed adapters** over the same releases, so that existing updaters can use Hangar
directly. None of these exist yet:

- **Sparkle** appcast (`appcast.xml`)
- **electron-updater** (`latest.yml`)
- **Squirrel.Windows** (`RELEASES`)

## 📄 License

Hangar is released under the [MIT License](LICENSE).
