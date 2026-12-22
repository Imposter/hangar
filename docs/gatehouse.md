# Signing in with Gatehouse

[← Back to the README](../README.md)

[Gatehouse](https://github.com/Imposter/gatehouse) is the OpenID Connect provider used in
the examples. Any compliant provider works: Hangar needs a confidential client for the web
UI, access tokens for itself with an `aud` of its own, and roles in a claim.

[`examples/gatehouse/gatehouse.yaml`](../examples/gatehouse/gatehouse.yaml) is the whole
setup for the local demo. For a real one, with Gatehouse at `https://auth.example.com` and
Hangar at `https://updates.example.com`:

## 1. Secrets

Run `gatehouse secret` twice, once for the web client and once for CI. Each run prints a
secret and its hash: the hash goes in Gatehouse's config, the secret to the app.

## 2. Gatehouse

Add to `gatehouse.yaml`, alongside your sign-in providers:

```yaml
roles:
  "hangar:admin":
    emails: [you@example.com]          # needs a verified address
    includes: ["hangar:publisher"]
  "hangar:publisher":
    groups: [releasers]               # or emails, domains, assignments
    includes: ["hangar:viewer"]
  "hangar:viewer":
    domains: [example.com]

resources:
  - url: https://updates.example.com   # Hangar's auth.audience
    name: Hangar
    scopes: [hangar.read, hangar.publish]
    access: {any_user: true}

clients:
  - client_id: hangar
    name: Hangar
    secret_hash: sha256:...
    redirect_uris: [https://updates.example.com/auth/callback]
    post_logout_redirect_uris: [https://updates.example.com/]
    resources: [https://updates.example.com]
    access: {any_user: true}
    first_party: true

  - client_id: hangar-ci
    name: Release CI
    grant_types: [client_credentials]
    secret_hash: sha256:...
    scopes: [hangar.read, hangar.publish]
    resources: [https://updates.example.com]
```

Check it with `gatehouse check-config`.

The roles are **realm roles**, so they are in the `roles` claim of both the ID token and the
access token. (Gatehouse also has per-resource roles, which appear only in access tokens,
under `resource_access`.) A client-credentials token carries no roles at all, and a scope
never grants anything in Hangar on its own. CI gets its role from Hangar's
`auth.service_clients`, by client ID: a token counts as the client's own when its `sub`
equals its `client_id`, which is how Gatehouse issues client-credentials tokens.
`hangar.publish` then leaves that role as it is, and `hangar.read` caps it at viewer.

## 3. Hangar

```yaml
public_url: "https://updates.example.com"
auth:
  issuer: "https://auth.example.com"
  client_id: "hangar"
  client_secret_file: /run/secrets/oidc_secret
  audience: "https://updates.example.com"
  scopes: [openid, profile, email, roles]
  roles_claim: "roles"
  roles: {viewer: "hangar:viewer", publisher: "hangar:publisher", admin: "hangar:admin"}
  service_clients: {hangar-ci: publisher}   # CI's client-credentials tokens
```

`issuer` must match Gatehouse's exactly. `audience` must be the resource URL exactly, with
no trailing slash.

## 4. CI

```sh
TOKEN=$(curl -sf -u "hangar-ci:$HANGAR_CI_SECRET" \
  -d grant_type=client_credentials \
  -d resource=https://updates.example.com \
  -d 'scope=hangar.publish' \
  https://auth.example.com/token | jq -r .access_token)
```

The token lasts 10 minutes by default (`tokens.access_ttl`). See
[`examples/github-actions-publish.yml`](../examples/github-actions-publish.yml).

## Local demo

The compose stack uses `http://localhost:8081` as the issuer. Plain http is only allowed for
`localhost`, so the Hangar container shares Gatehouse's network (`network_mode`) and that one
URL works from the browser and from Hangar. `gatehouse-seed`
([`seed.sh`](../examples/gatehouse/seed.sh)) invites `demo@example.com` through Gatehouse's
admin API and sets its password.

The first sign-in shows Gatehouse's consent page, even though the client is `first_party`:
Gatehouse always asks for consent when the redirect URI is on `localhost`. Behind a real
domain it is skipped.
