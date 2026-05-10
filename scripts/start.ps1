# Vidi Start Script (Windows PowerShell)
# Usage: .\scripts\start.ps1

Write-Host "Starting Vidi infrastructure..." -ForegroundColor Cyan

# Change to project root to run docker-compose
$ProjectRoot = (Get-Item $PSScriptRoot).Parent.FullName
Set-Location $ProjectRoot

# 1. Start Docker containers
docker compose up -d

if ($LASTEXITCODE -ne 0) {
    Write-Host "Error: Failed to start Docker containers." -ForegroundColor Red
    exit $LASTEXITCODE
}

Write-Host "Waiting for admin service to be healthy..." -ForegroundColor Yellow
$healthy = $false
$retries = 30
while (-not $healthy -and $retries -gt 0) {
    $status = docker inspect --format='{{.State.Health.Status}}' admin
    if ($status -eq "healthy") {
        $healthy = $true
    } else {
        Write-Host "." -NoNewline
        Start-Sleep -Seconds 2
        $retries--
    }
}

if (-not $healthy) {
    Write-Host "`nError: Admin service did not become healthy in time." -ForegroundColor Red
    exit 1
}

Write-Host "`nInfrastructure is up!" -ForegroundColor Green

# 2. Start Vite Dashboard
Write-Host "Starting Vite dashboard..." -ForegroundColor Cyan
Set-Location (Join-Path $ProjectRoot "dashboard")

# Install dependencies if node_modules doesn't exist
if (-not (Test-Path "node_modules")) {
    Write-Host "Installing dashboard dependencies (npm install)..." -ForegroundColor Yellow
    npm install
}

# Run dev server
npm run dev
