#!/usr/bin/env bash
# Versioned Relay TLS generations with a single atomic pointer.
#
# The Relay listener loads its pair through <install_dir>/current. A renewal
# creates a new generation directory and switches only the pointer, so a crash
# can never expose a certificate from one generation with a key from another.
set -Eeuo pipefail

relay_tls_install_pair() {
  local generation=$1 fullchain=$2 privkey=$3
  mkdir -p "$generation"
  if [[ ${EUID:-$(id -u)} -eq 0 ]]; then
    install -o 65532 -g 65532 -m 0440 "$fullchain" "$generation/fullchain.pem"
    install -o 65532 -g 65532 -m 0440 "$privkey" "$generation/privkey.pem"
  else
    # Non-root is only used by functional verification; production certbot
    # invocations run as root and always apply the numeric owner contract.
    install -m 0440 "$fullchain" "$generation/fullchain.pem"
    install -m 0440 "$privkey" "$generation/privkey.pem"
  fi
}

# relay_tls_stage <install_dir> <fullchain> <privkey> echoes the new generation
# name. It never changes the active pointer.
relay_tls_stage() {
  local install_dir=$1 fullchain=$2 privkey=$3
  local generations="$install_dir/generations"
  mkdir -p "$generations"
  local generation
  generation="$(date -u +%Y%m%dT%H%M%SZ)-$$-$RANDOM"
  relay_tls_install_pair "$generations/$generation" "$fullchain" "$privkey"
  printf '%s\n' "$generation"
}

# relay_tls_current_target <install_dir> echoes the active generation name, or
# nothing when no valid pointer exists.
relay_tls_current_target() {
  local install_dir=$1 link="$1/current"
  [[ -L "$link" ]] || return 1
  local target
  target="$(readlink "$link")" || return 1
  case "$target" in
    generations/*) ;;
    *) return 1 ;;
  esac
  local name=${target#generations/}
  [[ -n "$name" && -f "$install_dir/$target/fullchain.pem" && -f "$install_dir/$target/privkey.pem" ]] || return 1
  printf '%s\n' "$name"
}

# relay_tls_switch <install_dir> <generation> atomically replaces the pointer.
relay_tls_switch() {
  local install_dir=$1 generation=$2
  local temporary="$install_dir/.current.$$"
  rm -f -- "$temporary"
  ln -s "generations/$generation" "$temporary"
  mv -Tf -- "$temporary" "$install_dir/current"
}

# relay_tls_baseline <install_dir> builds a generation from the flat pair that a
# pre-generation deployment used. It is a no-op when no flat pair exists.
relay_tls_baseline() {
  local install_dir=$1
  [[ -L "$install_dir/current" ]] && return 0
  [[ -f "$install_dir/fullchain.pem" && -f "$install_dir/privkey.pem" ]] || return 0
  local generation
  generation="$(relay_tls_stage "$install_dir" "$install_dir/fullchain.pem" "$install_dir/privkey.pem")"
  relay_tls_switch "$install_dir" "$generation"
}

# relay_tls_prune <install_dir> keeps the active generation and the two newest
# inactive generations; older generations are removed.
relay_tls_prune() {
  local install_dir=$1 generations="$1/generations" active=""
  [[ -d "$generations" ]] || return 0
  active="$(relay_tls_current_target "$install_dir" || true)"
  local kept=0 path name
  while IFS= read -r path; do
    name="${path##*/}"
    if [[ "$name" == "$active" ]]; then
      continue
    fi
    kept=$((kept + 1))
    if ((kept > 2)); then
      rm -rf -- "$path"
    fi
  done < <(ls -1dt "$generations"/* 2>/dev/null || true)
}