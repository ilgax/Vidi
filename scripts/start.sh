#!/bin/bash
# Vidi Start Script (deprecated)
# ===============================
# DEPRECATED: development workflow moved to `scripts/dev.ps1` (PowerShell) and
# production deployments use `deploy/production/deploy.sh` — both operate the
# full stack via docker compose with pinned image tags.
#
# This script is retained only for legacy local convenience. It runs `docker
# compose up` WITHOUT `.deploy/image-tag.env`, so it silently falls back to
# `VIDI_IMAGE_TAG=latest` (mutable/insecure). Do not use it for production.
#
# Usage: ./scripts/start.sh

set -e

# Change to project root
SCRIPT_DIR="$( cd "$( dirname "${BASH_SOURCE[0]}" )" && pwd )"
cd "$SCRIPT_DIR/.."

echo -e "\033[0;33mWARNING: start.sh is DEPRECATED.\033[0m"
echo -e "\033[0;33m  - Development:   ./scripts/dev.ps1\033[0m"
echo -e "\033[0;33m  - Production:    deploy/production/deploy.sh (pull+taged)\033[0m"
echo -e "\033[0;33mThis script does NOT pin image tags and may deploy mutable images.\033[0m"

echo -e "\033[0;36mStarting Vidi infrastructure...\033[0m"

# 1. Start Docker containers
docker compose up -d --quiet-pull

echo -ne "\033[0;33mWaiting for admin service to be healthy...\033[0m"
healthy=false
for i in {1..30}; do
    status=$(docker inspect --format='{{.State.Health.Status}}' admin)
    if [ "$status" == "healthy" ]; then
        healthy=true
        break
    fi
    echo -n "."
    sleep 2
done

if [ "$healthy" = false ]; then
    echo -e "\n\033[0;31mError: Admin service did not become healthy in time.\033[0m"
    exit 1
fi

echo -e "\n\033[0;32mInfrastructure is up!\033[0m"

# 2. Start Vite Dashboard
echo -e "\033[0;36mStarting Vite dashboard...\033[0m"
cd dashboard

if [ ! -d "node_modules" ]; then
    echo -e "\033[0;33mInstalling dashboard dependencies (npm install)...\033[0m"
    npm install
fi

# Run dev server
npm run dev
