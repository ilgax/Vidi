#!/usr/bin/env bash
set -Eeuo pipefail

exec backupctl create "$@"
