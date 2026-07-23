#!/bin/bash
# Vidi Secret Generator (Bash)
# ------------------------------
# Usage:
#   ./scripts/generate_secrets.sh        (Print only)
#   ./scripts/generate_secrets.sh -f     (Update .env automatically)

force_update=false
while getopts "f" opt; do
  case $opt in
    f) force_update=true ;;
    *) echo "Usage: $0 [-f]"; exit 1 ;;
  esac
done

generate_secret() {
    openssl rand -hex "$1"
}

declare -A secrets
secrets["SECRET_KEY"]=$(generate_secret 32)
secrets["POSTGRES_PASSWORD"]=$(generate_secret 16)
secrets["NANOMDM_POSTGRES_PASSWORD"]=$(generate_secret 16)
secrets["NANOMDM_READER_PASSWORD"]=$(generate_secret 16)
secrets["DNS_API_KEY"]=$(generate_secret 16)
secrets["NANOMDM_API_KEY"]=$(generate_secret 16)
secrets["NANOMDM_WEBHOOK_KEY"]=$(generate_secret 16)
# SECRET_KEY_K1 is intentionally left empty — only set manually during key rotation.

if [ "$force_update" = true ]; then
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
        val=${secrets[$key]}
        # Replace the entire line starting with the key to remove comments/markers
        sed -i "s/^$key=.*/$key=$val/" "$ENV_PATH"
    done

    echo -e "\033[0;32mSuccessfully updated .env with new secrets!\033[0m"
else
    echo -e "\n\033[0;32m--- Generated Vidi Secrets ---\033[0m"
    for key in "${!secrets[@]}"; do
        echo "$key=${secrets[$key]}"
    done
    echo "----------------------------"
    echo -e "Run with '-f' to automatically update your .env file.\n"
fi
