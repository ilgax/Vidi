# Vidi Secret Generator (PowerShell)
# ----------------------------------
# Usage: 
#   .\scripts\generate_secrets.ps1        (Print only)
#   .\scripts\generate_secrets.ps1 -g     (Fill MISSING values in .env — safe, idempotent)
#   .\scripts\generate_secrets.ps1 -f     (FORCE rotate ALL secrets — invalidates every session/credential)
#
# Default (no flag) only prints. The safe update mode is -g (fill gaps only).
# -f is destructive: it overwrites every secret, breaking all active JWTs,
# DB logins, and device credentials. Use it only during an intentional rotation.

param(
    [switch]$g,   # fill missing only
    [switch]$f    # force rotate all
)

if ($g -and $f) {
    Write-Host "Error: -g and -f are mutually exclusive." -ForegroundColor Red
    exit 1
}

function Get-RandomHex {
    param([int]$bytes = 16)
    $buffer = New-Object byte[] $bytes
    [System.Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($buffer)
    return [System.BitConverter]::ToString($buffer).Replace("-", "").ToLower()
}

$secrets = @{
    "SECRET_KEY"          = Get-RandomHex 32
    "POSTGRES_PASSWORD"   = Get-RandomHex 16
    "NANOMDM_POSTGRES_PASSWORD" = Get-RandomHex 16
    "NANOMDM_READER_PASSWORD" = Get-RandomHex 16
    "DNS_API_KEY"         = Get-RandomHex 16
    "DNS_PROXY_AUTH_KEY"  = Get-RandomHex 32
    "NANOMDM_API_KEY"     = Get-RandomHex 16
    "NANOMDM_WEBHOOK_KEY" = Get-RandomHex 16
    "DEV_PASSWORD"        = Get-RandomHex 16
    # SECRET_KEY_K1 is intentionally left empty — only set manually during key rotation.
}

if ($g -or $f) {
    $envPath = Join-Path (Get-Item $PSScriptRoot).Parent.FullName ".env"
    $examplePath = Join-Path (Get-Item $PSScriptRoot).Parent.FullName "docs\.env.example"

    if (!(Test-Path $envPath)) {
        if (Test-Path $examplePath) {
            Write-Host "Creating .env from docs/.env.example..." -ForegroundColor Gray
            Copy-Item $examplePath $envPath
        } else {
            Write-Host "Error: .env or docs/.env.example not found." -ForegroundColor Red
            return
        }
    }

    $content = Get-Content $envPath
    foreach ($key in $secrets.Keys) {
        if ($g) {
            # Fill-only: skip if the key already has a non-empty value.
            $existing = ($content | Where-Object { $_ -match "^$key=" })
            if ($existing -and $existing[0] -replace "^$key=", "" -match "\S") {
                continue
            }
        }
        $val = $secrets[$key]
        # Replace the entire line starting with the key to remove existing comments/markers
        $content = $content -replace "^$key=.*", "$key=$val"
    }
    
    Set-Content -Path $envPath -Value $content
    if ($f) {
        Write-Host "Successfully ROTATED secrets in $envPath - all existing sessions/credentials are now invalid!" -ForegroundColor Green
    } else {
        Write-Host "Filled missing secrets in $envPath. Existing values were left untouched." -ForegroundColor Green
    }
} else {
    Write-Host "`n--- Generated Vidi Secrets ---" -ForegroundColor Green
    foreach ($key in $secrets.Keys) {
        Write-Host "$key=$($secrets[$key])"
    }
    Write-Host "----------------------------`n"
    Write-Host "Run with '-g' to fill missing values safely, or '-f' to force-rotate ALL secrets."
}
