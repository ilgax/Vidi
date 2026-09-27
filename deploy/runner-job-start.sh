#!/usr/bin/env bash
set -Eeuo pipefail

# The V2 governor reads a secret-free policy. Missing policy or runtime fails
# the job closed, including on a shared host pressured by unrelated workloads.
exec python3 /usr/local/lib/vidi/runner-maintenance-v2.py admit
