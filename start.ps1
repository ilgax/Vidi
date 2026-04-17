# Vidi Start Script (Windows PowerShell)

Write-Host "Starting Vidi infrastructure..." -ForegroundColor Cyan

# 1. Start Docker containers (Postgres, Backend, DNS, NanoMDM)
docker compose up -d

if ($LASTEXITCODE -ne 0) {
    Write-Host "Error: Failed to start Docker containers." -ForegroundColor Red
    exit $LASTEXITCODE
}

Write-Host "Waiting for backend to be healthy..." -ForegroundColor Yellow
$healthy = $false
$retries = 30
while (-not $healthy -and $retries -gt 0) {
    $status = docker inspect --format='{{.State.Health.Status}}' vidi-backend
    if ($status -eq "healthy") {
        $healthy = $true
    } else {
        Write-Host "." -NoNewline
        Start-Sleep -Seconds 2
        $retries--
    }
}

if (-not $healthy) {
    Write-Host "`nError: Backend did not become healthy in time." -ForegroundColor Red
    exit 1
}

Write-Host "`nInfrastructure is up!" -ForegroundColor Green

# 2. Start Vite Dashboard
Write-Host "Starting Vite dashboard..." -ForegroundColor Cyan
Set-Location dashboard

# Install dependencies if node_modules doesn't exist
if (-not (Test-Path "node_modules")) {
    Write-Host "Installing dashboard dependencies (npm install)..." -ForegroundColor Yellow
    npm install
}

# Run dev server
npm run dev
