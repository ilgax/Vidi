#!/usr/bin/env bash
set -Eeuo pipefail
umask 077

require() {
    local name=$1
    [ -n "${!name:-}" ] || { printf 'missing environment variable: %s\n' "$name" >&2; exit 1; }
}

for command in aws curl jq; do
    command -v "$command" >/dev/null 2>&1 || { printf 'missing command: %s\n' "$command" >&2; exit 1; }
done

require CLOUDFLARE_ACCOUNT_ID
require CLOUDFLARE_API_TOKEN
require R2_BUCKET_NAME
require R2_ENDPOINT
require R2_CONFIG_ACCESS_KEY_ID
require R2_CONFIG_SECRET_ACCESS_KEY

[[ "$R2_BUCKET_NAME" =~ ^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$ ]] || {
    printf 'invalid R2 bucket name\n' >&2
    exit 1
}

prefix=${BACKUP_R2_PREFIX:-prod}
[[ "$prefix" =~ ^[A-Za-z0-9._/-]+$ ]] || { printf 'invalid BACKUP_R2_PREFIX\n' >&2; exit 1; }
prefix=${prefix#/}
prefix=${prefix%/}

work=$(mktemp -d "${TMPDIR:-/tmp}/vidi-r2-policy.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT

jq --null-input --arg rolling "$prefix/rolling/" --arg monthly "$prefix/monthly/" '{
  rules: [
    {id:"vidi-rolling-lock-30d",enabled:true,prefix:$rolling,condition:{type:"Age",maxAgeSeconds:2592000}},
    {id:"vidi-monthly-lock-366d",enabled:true,prefix:$monthly,condition:{type:"Age",maxAgeSeconds:31622400}}
  ]
}' > "$work/locks.json"

lock_url="https://api.cloudflare.com/client/v4/accounts/${CLOUDFLARE_ACCOUNT_ID}/r2/buckets/${R2_BUCKET_NAME}/lock"
curl --fail-with-body --silent --show-error \
    --request PUT "$lock_url" \
    --header "Authorization: Bearer ${CLOUDFLARE_API_TOKEN}" \
    --header 'Content-Type: application/json' \
    --data-binary "@$work/locks.json" > "$work/lock-response.json"
jq --exit-status '.success == true' "$work/lock-response.json" >/dev/null

jq --null-input --arg rolling "$prefix/rolling/" --arg monthly "$prefix/monthly/" --arg all "$prefix/" '{
  Rules: [
    {ID:"vidi-rolling-expire-31d",Status:"Enabled",Filter:{Prefix:$rolling},Expiration:{Days:31}},
    {ID:"vidi-monthly-expire-370d",Status:"Enabled",Filter:{Prefix:$monthly},Expiration:{Days:370}},
    {ID:"vidi-abort-incomplete-1d",Status:"Enabled",Filter:{Prefix:$all},AbortIncompleteMultipartUpload:{DaysAfterInitiation:1}}
  ]
}' > "$work/lifecycle.json"

export AWS_ACCESS_KEY_ID=$R2_CONFIG_ACCESS_KEY_ID
export AWS_SECRET_ACCESS_KEY=$R2_CONFIG_SECRET_ACCESS_KEY
export AWS_DEFAULT_REGION=auto
aws --endpoint-url "$R2_ENDPOINT" s3api put-bucket-lifecycle-configuration \
    --bucket "$R2_BUCKET_NAME" \
    --lifecycle-configuration "file://$work/lifecycle.json"

curl --fail-with-body --silent --show-error \
    --header "Authorization: Bearer ${CLOUDFLARE_API_TOKEN}" \
    "$lock_url" > "$work/verified-locks.json"
jq --exit-status \
    '.success == true and (.result.rules | any(.id == "vidi-rolling-lock-30d")) and (.result.rules | any(.id == "vidi-monthly-lock-366d"))' \
    "$work/verified-locks.json" >/dev/null
aws --endpoint-url "$R2_ENDPOINT" s3api get-bucket-lifecycle-configuration \
    --bucket "$R2_BUCKET_NAME" > "$work/verified-lifecycle.json"
jq --exit-status \
    '(.Rules | any(.ID == "vidi-rolling-expire-31d")) and (.Rules | any(.ID == "vidi-monthly-expire-370d")) and (.Rules | any(.ID == "vidi-abort-incomplete-1d"))' \
    "$work/verified-lifecycle.json" >/dev/null

printf 'R2 backup locks and lifecycle verified for %s/%s\n' "$R2_BUCKET_NAME" "$prefix"
