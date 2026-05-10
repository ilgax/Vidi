#!/bin/bash
# Vidi Start Script (Unix/Bash)
# Usage: ./scripts/start.sh

set -e

# Change to project root
SCRIPT_DIR="$( cd "$( dirname "${BASH_SOURCE[0]}" )" && pwd )"
cd "$SCRIPT_DIR/.."

echo -e "\033[0;36mStarting Vidi infrastructure...\033[0m"

# 1. Start Docker containers
docker compose up -d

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
