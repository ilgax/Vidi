# Vidi Secret Generator (PowerShell)
# ----------------------------------
# Usage: 
#   .\scripts\generate_secrets.ps1        (Print only)
#   .\scripts\generate_secrets.ps1 -f     (Update .env automatically)

param([switch]$f)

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
    "NANOMDM_API_KEY"     = Get-RandomHex 16
    "NANOMDM_WEBHOOK_KEY" = Get-RandomHex 16
    "DEV_PASSWORD"        = Get-RandomHex 16
    # SECRET_KEY_K1 is intentionally left empty — only set manually during key rotation.
}

if ($f) {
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
        $val = $secrets[$key]
        # Replace the entire line starting with the key to remove existing comments/markers
        $content = $content -replace "^$key=.*", "$key=$val"
    }
    
    Set-Content -Path $envPath -Value $content
    Write-Host "Successfully updated $envPath with new secrets!" -ForegroundColor Green
} else {
    Write-Host "`n--- Generated Vidi Secrets ---" -ForegroundColor Green
    foreach ($key in $secrets.Keys) {
        Write-Host "$key=$($secrets[$key])"
    }
    Write-Host "----------------------------`n"
    Write-Host "Run with '-f' to automatically update your .env file."
}
