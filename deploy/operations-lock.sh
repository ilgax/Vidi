#!/usr/bin/env bash
# Source after changing to the production runtime directory. An executor may
# pass its open lock descriptor; verify the inode before sharing that lock.
mkdir -p .deploy
if [[ -n ${VIDI_OPERATIONS_LOCK_FD:-} ]]; then
  if [[ ! "$VIDI_OPERATIONS_LOCK_FD" =~ ^[0-9]+$ ]] ||
     [[ ! /proc/$$/fd/$VIDI_OPERATIONS_LOCK_FD -ef .deploy/operations.lock ]]; then
    echo "Invalid inherited operations lock" >&2
    exit 64
  fi
  if ! flock -n "$VIDI_OPERATIONS_LOCK_FD"; then
    echo "Operations lock unavailable" >&2
    exit 75
  fi
else
  exec {VIDI_OPERATIONS_LOCK_FD}>>.deploy/operations.lock
  if ! flock -n "$VIDI_OPERATIONS_LOCK_FD"; then
    echo "Another production operation is running" >&2
    exit 75
  fi
  export VIDI_OPERATIONS_LOCK_FD
fi
