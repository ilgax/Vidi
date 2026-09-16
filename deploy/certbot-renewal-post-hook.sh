#!/usr/bin/env bash
set -Eeuo pipefail

state_file=/run/vidi-certbot-proxy-was-running
if [[ ! -e "$state_file" ]]; then
  exit 0
fi

if ! docker start proxy >/dev/null; then
  echo "Failed to restore Vidi proxy after Certbot renewal" >&2
  exit 1
fi
rm -f "$state_file"
