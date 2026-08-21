#!/usr/bin/env bash

# Canonical Android version-code rule shared by release CI and production
# deployment. Android artifacts use the version without the leading v; the
# release-tag helper validates the full vMAJOR.MINOR.PATCH form.

android_version_code_for_version() {
  local version=${1:?version is required}
  if [[ ! "$version" =~ ^([0-9]+)\.([0-9]+)\.([0-9]+)$ ]]; then
    return 64
  fi

  local major=$((10#${BASH_REMATCH[1]}))
  local minor=$((10#${BASH_REMATCH[2]}))
  local patch=$((10#${BASH_REMATCH[3]}))
  local version_code=$((major * 1000 + minor * 100 + patch))

  # Android versionCode is a signed positive integer. Reject arithmetic
  # overflow or a zero result instead of guessing at a code for an invalid
  # release.
  if (( version_code <= 0 )); then
    return 64
  fi

  printf '%d\n' "$version_code"
}

android_version_code_for_release() {
  local release=${1:?release is required}
  if [[ ! "$release" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    return 64
  fi
  android_version_code_for_version "${release#v}"
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  set -Eeuo pipefail
  release=${1:?usage: android-version-code.sh vMAJOR.MINOR.PATCH}
  if ! android_version_code_for_release "$release"; then
    echo "Release must be a v-prefixed MAJOR.MINOR.PATCH tag, got: $release" >&2
    exit 64
  fi
fi
