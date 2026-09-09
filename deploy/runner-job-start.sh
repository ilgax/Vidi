#!/usr/bin/env bash
set -Eeuo pipefail

# Synchronous GitHub pre-job hook. A job cannot pass this gate while cleanup
# holds the exclusive lock. Failure to open/acquire the lock fails the job.
exec 9</var/lib/vidi-runner-maintenance/host.lock
flock --shared 9
