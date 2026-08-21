#!/usr/bin/env bash
# Load and validate the immutable image tag recorded by production deploy.sh.
# This file is sourced by operational scripts; it deliberately does not use
# the caller's VIDI_IMAGE_TAG as a fallback.

load_deployed_image_tag() {
    local tag_file="${VIDI_DEPLOYMENT_ENV_FILE:-.deploy/image-tag.env}"
    local tag_count
    local image_tag

    if [[ ! -r "$tag_file" ]]; then
        echo "Missing deployed image tag file: $tag_file" >&2
        return 66
    fi

    tag_count="$(grep -Ec '^VIDI_IMAGE_TAG=' "$tag_file" || true)"
    if [[ "$tag_count" != "1" ]]; then
        echo "Deployed image tag file must contain exactly one VIDI_IMAGE_TAG: $tag_file" >&2
        return 64
    fi

    image_tag="$(sed -n 's/^VIDI_IMAGE_TAG=//p' "$tag_file")"
    if [[ -z "$image_tag" || "$image_tag" == "latest" ||
        ! "$image_tag" =~ ^[0-9A-Za-z][0-9A-Za-z._-]*$ ]]; then
        echo "Invalid or mutable deployed image tag in $tag_file" >&2
        return 64
    fi

    export VIDI_DEPLOYMENT_ENV_FILE="$tag_file"
    export VIDI_IMAGE_TAG="$image_tag"
}
