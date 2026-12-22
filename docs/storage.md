# Storage

[← Back to the README](../README.md)

Hangar keeps release images in one S3-compatible bucket, or in a folder on the local disk.
Objects are content-addressed (`<prefix>artifacts/<sha256>`), so the same image uploaded
twice is stored once. The database holds everything else: back up both.

Settings are under `storage` in the [config](../hangar.example.yaml). Secrets can be given
inline or, better, as files (the `*_file` keys).

| Key | |
|---|---|
| `driver` | `s3` or `fs` |
| `s3.endpoint` | The server's URL. Empty for AWS. |
| `s3.region` | AWS region. Most self-hosted servers accept `us-east-1`. |
| `s3.bucket` | An existing bucket. Hangar doesn't create it. |
| `s3.prefix` | Optional key prefix, to share a bucket (`hangar/`). |
| `s3.access_key_id`, `s3.secret_access_key` | Or `access_key_id_file`, `secret_access_key_file`. |
| `s3.use_path_style` | `true` for Silo, MinIO and most self-hosted servers. |
| `s3.insecure_skip_verify` | Accept any TLS certificate. Development only. |

The key Hangar uses needs only this, on its one bucket (AWS IAM syntax, which Silo and
MinIO also read):

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["s3:GetBucketLocation", "s3:ListBucket", "s3:ListBucketMultipartUploads"],
      "Resource": ["arn:aws:s3:::hangar"]
    },
    {
      "Effect": "Allow",
      "Action": [
        "s3:GetObject", "s3:PutObject", "s3:DeleteObject",
        "s3:AbortMultipartUpload", "s3:ListMultipartUploadParts"
      ],
      "Resource": ["arn:aws:s3:::hangar/*"]
    }
  ]
}
```

## Silo

[Silo](https://github.com/pgsty/silo) (by PGSTY, AGPL-3.0) is a maintained fork of MinIO's
server, kept going after MinIO stopped its community releases. Its image is
[`pgsty/silo`](https://hub.docker.com/r/pgsty/silo). It keeps MinIO's `MINIO_*` variables,
S3 API, ports and on-disk format, and ships the `mcli` client (MinIO's `mc`). Other GitHub
repositories named "silo" are unrelated or personal forks.

```sh
docker run -d --name silo -p 9000:9000 -p 9001:9001 \
  -e MINIO_ROOT_USER=admin -e MINIO_ROOT_PASSWORD='a-long-password' \
  -v silo-data:/data \
  pgsty/silo:RELEASE.2026-12-16T00-00-00Z server /data --console-address :9001

# A bucket, and a key for Hangar that can use only that bucket (the policy above).
docker cp hangar-policy.json silo:/tmp/policy.json
docker exec silo mcli alias set local http://127.0.0.1:9000 admin 'a-long-password'
docker exec silo mcli mb local/hangar
docker exec silo mcli admin user add local HANGAR_KEY 'HANGAR_SECRET'
docker exec silo mcli admin policy create local hangar-bucket /tmp/policy.json
docker exec silo mcli admin policy attach local hangar-bucket --user HANGAR_KEY
```

```yaml
storage:
  driver: s3
  s3:
    endpoint: "https://silo.example.com"
    region: "us-east-1"
    bucket: "hangar"
    access_key_id_file: /run/secrets/s3_key
    secret_access_key_file: /run/secrets/s3_secret
    use_path_style: true
```

[`compose.yaml`](../compose.yaml) does all of this for the local demo, with
[`examples/silo/init.sh`](../examples/silo/init.sh).

## MinIO

An existing MinIO server works with the same settings and the same `mc` commands as Silo
(`mc` in place of `mcli`). For new installs, note that MinIO no longer publishes community
releases.

## AWS S3

```yaml
storage:
  driver: s3
  s3:
    endpoint: ""              # AWS
    region: "eu-west-1"
    bucket: "my-hangar-bucket"
    access_key_id_file: /run/secrets/s3_key
    secret_access_key_file: /run/secrets/s3_secret
    use_path_style: false
```

Create the bucket with public access blocked, and an IAM user with the policy above (with
your bucket's name). Hangar serves downloads itself, so the bucket never needs to be public.

## Other S3-compatible servers

Cloudflare R2 (`endpoint: https://<account>.r2.cloudflarestorage.com`, `region: auto`),
Garage, Ceph RGW and SeaweedFS should work with their endpoint and `use_path_style: true`.
CI tests against Silo only.

## Downloads through the bucket

By default Hangar streams images to clients itself, so a client needs to trust only one
host. With `manifest.redirect_downloads: true` the manifest's `url` is a short-lived
presigned URL to the bucket instead. The bucket's endpoint must then be reachable by
clients, over TLS they trust, and clients must follow long URLs.

## Local disk

```yaml
storage:
  driver: fs
  fs:
    dir: /data/artifacts
```

Good for one small server. Writes go to a temporary file and are renamed into place.
There are no presigned URLs, so `redirect_downloads` doesn't apply.
