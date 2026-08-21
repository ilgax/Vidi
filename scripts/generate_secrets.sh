#!/bin/bash
# Vidi Secret Generator (Bash)
# ------------------------------
# Usage:
#   ./scripts/generate_secrets.sh        (Print only)
#   ./scripts/generate_secrets.sh -g     (Fill MISSING values in .env — safe, idempotent)
#   ./scripts/generate_secrets.sh -f     (FORCE rotate ALL secrets — invalidates every session/credential)
#
# Default (no flag) only prints. The safe update mode is -g (fill gaps only).
# -f is destructive: it overwrites every secret, breaking all active JWTs,
# DB logins, and device credentials. Use it only during an intentional rotation.

force_update=false
fill_missing=false
while getopts "gf" opt; do
  case $opt in
    g) fill_missing=true ;;
    f) force_update=true ;;
    *) echo "Usage: $0 [-g] [-f]"; exit 1 ;;
  esac
done

if [ "$force_update" = true ] && [ "$fill_missing" = true ]; then
  echo "Error: -g and -f are mutually exclusive." >&2
  exit 1
fi

generate_secret() {
    openssl rand -hex "$1"
}

declare -A secrets
secrets["SECRET_KEY"]=$(generate_secret 32)
secrets["POSTGRES_PASSWORD"]=$(generate_secret 16)
secrets["NANOMDM_POSTGRES_PASSWORD"]=$(generate_secret 16)
secrets["NANOMDM_READER_PASSWORD"]=$(generate_secret 16)
secrets["DNS_API_KEY"]=$(generate_secret 16)
secrets["DNS_PROXY_AUTH_KEY"]=$(generate_secret 32)
secrets["NANOMDM_API_KEY"]=$(generate_secret 16)
secrets["NANOMDM_WEBHOOK_KEY"]=$(generate_secret 16)
# SECRET_KEY_K1 is intentionally left empty — only set manually during key rotation.

if [ "$force_update" = true ] || [ "$fill_missing" = true ]; then
    SCRIPT_DIR="$( cd "$( dirname "${BASH_SOURCE[0]}" )" && pwd )"
    ENV_PATH="$SCRIPT_DIR/../.env"
    EXAMPLE_PATH="$SCRIPT_DIR/../docs/.env.example"

    if [ ! -f "$ENV_PATH" ]; then
        if [ -f "$EXAMPLE_PATH" ]; then
            echo "Creating .env from docs/.env.example..."
            cp "$EXAMPLE_PATH" "$ENV_PATH"
        else
            echo "Error: .env or docs/.env.example not found."
            exit 1
        fi
    fi

    for key in "${!secrets[@]}"; do
        if [ "$fill_missing" = true ]; then
            # Fill-only: skip if the key already has a non-empty value.
            if grep -q "^[[:space:]]*$key=.*[^[:space:]]" "$ENV_PATH"; then
                continue
            fi
        fi
        val=${secrets[$key]}
        # Replace the entire line starting with the key to remove comments/markers
        sed -i "s/^$key=.*/$key=$val/" "$ENV_PATH"
    done

    if [ "$force_update" = true ]; then
        echo -e "\033[0;32mSuccessfully ROTATED secrets in .env — all existing sessions/credentials are now invalid!\033[0m"
    else
        echo -e "\033[0;32mFilled missing secrets in .env. Existing values were left untouched.\033[0m"
    fi
else
    echo -e "\n\033[0;32m--- Generated Vidi Secrets ---\033[0m"
    for key in "${!secrets[@]}"; do
        echo "$key=${secrets[$key]}"
    done
    echo "----------------------------"
    echo -e "Run with '-g' to fill missing values safely, or '-f' to force-rotate ALL secrets.\n"
fi
