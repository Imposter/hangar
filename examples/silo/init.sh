#!/bin/sh
# Creates the `hangar` bucket and an access key that may only use that bucket. Safe to run
# again. The keys are public: demo only.
set -eu

i=0
until mcli alias set local http://silo:9000 hangar-demo-root hangar-demo-root-password >/dev/null 2>&1 &&
  mcli ls local >/dev/null 2>&1; do
  i=$((i + 1))
  [ "$i" -lt 60 ] || { echo "Silo did not answer" >&2; exit 1; }
  sleep 1
done

mcli mb --ignore-existing local/hangar

cat >/tmp/policy.json <<'JSON'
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
JSON

mcli admin user add local hangar-demo-key hangar-demo-secret-key
mcli admin policy create local hangar-bucket /tmp/policy.json
# attach fails if the policy is already attached (a second run).
mcli admin policy attach local hangar-bucket --user hangar-demo-key ||
  mcli admin user info local hangar-demo-key | grep -q hangar-bucket
echo "bucket hangar ready"
