#!/usr/bin/env bash
set -Eeuo pipefail

state_file=/run/vidi-certbot-proxy-was-running
rm -f "$state_file"

if [[ "$(docker inspect --format '{{.State.Running}}' proxy 2>/dev/null || true)" == "true" ]]; then
  umask 077
  : >"$state_file"
  docker stop --time 30 proxy >/dev/null
fi
