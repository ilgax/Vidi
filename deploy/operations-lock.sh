#!/usr/bin/env bash
# Source after changing to the production runtime directory. An executor may
# pass its open lock descriptor; verify the inode before sharing that lock.
mkdir -p .deploy
vidi_inherited_operations_lock=false
if [[ -n ${VIDI_OPERATIONS_LOCK_FD:-} ]]; then
  vidi_inherited_operations_lock=true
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

# The file survives reboot, unlike flock. Only the admitted maintenance process
# may run deployment/backup steps until ordered service recovery has completed.
if [[ -e .deploy/maintenance-owner || -L .deploy/maintenance-owner ]]; then
  if [[ -L .deploy/maintenance-owner || ! -f .deploy/maintenance-owner ]] ||
     [[ $(stat -c %s .deploy/maintenance-owner) -gt 33 ]]; then
    echo 'Invalid maintenance owner record' >&2
    exit 65
  fi
  vidi_maintenance_owner=$(<.deploy/maintenance-owner)
  if [[ ! $vidi_maintenance_owner =~ ^[a-f0-9]{32}$ ]] ||
     [[ $vidi_inherited_operations_lock != true ]] ||
     [[ ${VIDI_MAINTENANCE_ID:-} != "$vidi_maintenance_owner" ]]; then
    echo 'Host maintenance requires recovery before another operation' >&2
    exit 75
  fi
fi
