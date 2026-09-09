[CmdletBinding()]
param(
    [Parameter(Position = 0)]
    [ValidateSet("init", "up", "status", "down", "reset")]
    [string]$Command = "status",
    [switch]$ConfirmReset
)

$ErrorActionPreference = "Stop"

$ProjectRoot = Split-Path -Parent $PSScriptRoot
$Day2EnvPath = Join-Path $ProjectRoot "day2.env"
$ComposePath = Join-Path $ProjectRoot "docker-compose.yml"
$DevComposePath = Join-Path $ProjectRoot "docker-compose.dev.yml"
$GoogleServicesPath = Join-Path $ProjectRoot "android\app\google-services.json"
$FirebaseAdminPath = Join-Path $ProjectRoot "fcm_credentials.json"
$CertDirectory = Join-Path $ProjectRoot "certs"
$CaCertificatePath = Join-Path $CertDirectory "vidi_ca.crt"
$CaKeyPath = Join-Path $CertDirectory "vidi_ca.key"
$Day2DataVolume = "vidi-day2-postgres-data"
$OpenSslImage = "python:3.12-slim"

function New-HexSecret {
    param([int]$ByteCount = 32)

    $buffer = New-Object byte[] $ByteCount
    $generator = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    try {
        $generator.GetBytes($buffer)
    } finally {
        $generator.Dispose()
    }
    return ([System.BitConverter]::ToString($buffer)).Replace("-", "").ToLowerInvariant()
}

function Read-EnvFile {
    $script:EnvLines = [System.Collections.Generic.List[string]]::new()
    $script:ChangedEnvNames = [System.Collections.Generic.List[string]]::new()
    $fileExists = Test-Path -LiteralPath $Day2EnvPath
    if ($fileExists) {
        foreach ($line in Get-Content -LiteralPath $Day2EnvPath) {
            $script:EnvLines.Add($line)
        }
    } else {
        $script:EnvLines.Add("# Local-only Day 2 settings. Do not commit this file.")
        $script:ChangedEnvNames.Add("<new file>")
    }

    $script:EnvIndexes = @{}
    for ($index = 0; $index -lt $script:EnvLines.Count; $index++) {
        if ($script:EnvLines[$index] -cmatch "^\s*([A-Za-z_][A-Za-z0-9_]*)=") {
            $name = $Matches[1]
            if ($script:EnvIndexes.ContainsKey($name)) {
                throw "day2.env contains a duplicate $name entry."
            }
            $script:EnvIndexes[$name] = $index
        }
    }
    $script:EnvChanged = !$fileExists
}

function Get-EnvValue {
    param([string]$Name)

    if (!$script:EnvIndexes.ContainsKey($Name)) {
        return ""
    }

    $line = $script:EnvLines[$script:EnvIndexes[$Name]]
    $value = $line.Substring($line.IndexOf("=") + 1).Trim()
    if ($value.StartsWith("#")) {
        return ""
    }
    return $value
}

function Set-MissingEnvValue {
    param(
        [string]$Name,
        [string]$Value
    )

    if (![string]::IsNullOrWhiteSpace((Get-EnvValue $Name))) {
        return
    }

    $replacement = "$Name=$Value"
    if ($script:EnvIndexes.ContainsKey($Name)) {
        if ($script:EnvLines[$script:EnvIndexes[$Name]] -eq $replacement) {
            return
        }
        $script:EnvLines[$script:EnvIndexes[$Name]] = $replacement
    } else {
        $script:EnvIndexes[$Name] = $script:EnvLines.Count
        $script:EnvLines.Add($replacement)
    }
    $script:EnvChanged = $true
    $script:ChangedEnvNames.Add($Name)
}

function Assert-LocalEnvValue {
    param(
        [string]$Name,
        [string]$Expected
    )

    $actual = Get-EnvValue $Name
    if ([string]::IsNullOrWhiteSpace($actual)) {
        Set-MissingEnvValue $Name $Expected
        return
    }
    if ($actual -cne $Expected) {
        throw "day2.env contains an incompatible $Name value; use the local Day 2 setting."
    }
}

function Initialize-Environment {
    Read-EnvFile

    $secretNames = @(
        "POSTGRES_PASSWORD",
        "NANOMDM_POSTGRES_PASSWORD",
        "NANOMDM_READER_PASSWORD",
        "SECRET_KEY",
        "DEV_PASSWORD",
        "DNS_API_KEY",
        "DNS_PROXY_AUTH_KEY",
        "INTERNAL_API_KEY",
        "NANOMDM_WEBHOOK_KEY",
        "NANOMDM_API_KEY"
    )
    foreach ($name in $secretNames) {
        Set-MissingEnvValue $name (New-HexSecret)
    }

    $complianceEntropy = New-Object byte[] 32
    [System.Security.Cryptography.RandomNumberGenerator]::Fill($complianceEntropy)
    $complianceKey = [Convert]::ToBase64String($complianceEntropy)
    Set-MissingEnvValue "IOS_COMPLIANCE_KEYS" ('{"v1":"' + $complianceKey + '"}')
    Set-MissingEnvValue "IOS_COMPLIANCE_ACTIVE_KEY" "v1"

    $localValues = [ordered]@{
        POSTGRES_DB = "vidi"
        POSTGRES_USER = "vidi"
        NANOMDM_POSTGRES_DB = "nanomdm"
        NANOMDM_POSTGRES_USER = "nanomdm"
        NANOMDM_READER_USER = "vidi_core_nanomdm"
        CORE_API_URL = "http://core:8002"
        BACKEND_URL = "http://core:8002"
        DNS_PLUGIN_URL = "http://dns:8053"
        DNS_DOMAIN = "localhost:8000"
        DNS_UPSTREAM = "https://1.1.1.1/dns-query"
        LISTEN_ADDR = ":8053"
        PORT = "8002"
        EXPECTED_COUNTRY = "TR"
        SCHOOL_TIMEZONE = "Europe/Istanbul"
        RP_ID = "localhost"
        RP_NAME = "Vidi"
        RP_ORIGIN = "http://localhost:5173"
        CORS_ORIGINS = "http://localhost:5173,http://127.0.0.1:5173"
        WS_ALLOWED_ORIGINS = "http://localhost:5173,http://127.0.0.1:5173"
        MDM_SERVER_URL = "http://localhost:8000"
        NANOMDM_API_URL = "http://mdm:9000"
        FCM_CREDENTIALS_PATH = "/app/secrets/fcm_credentials.json"
        SENTRY_ENVIRONMENT = "development"
        CA_CERT_PATH = "/app/certs/vidi_ca.crt"
        CA_KEY_PATH = "/app/certs/vidi_ca.key"
        DAY2_ENV_FILE = "./day2.env"
    }
    foreach ($entry in $localValues.GetEnumerator()) {
        Assert-LocalEnvValue $entry.Key $entry.Value
    }

    if (![string]::IsNullOrWhiteSpace((Get-EnvValue "FCM_CREDENTIALS_JSON"))) {
        throw "day2.env must use the mounted Firebase Admin file, not FCM_CREDENTIALS_JSON."
    }

    $databaseUser = [Uri]::EscapeDataString((Get-EnvValue "POSTGRES_USER"))
    $databasePassword = [Uri]::EscapeDataString((Get-EnvValue "POSTGRES_PASSWORD"))
    $databaseName = [Uri]::EscapeDataString((Get-EnvValue "POSTGRES_DB"))
    $databaseUrl = "postgresql+asyncpg://${databaseUser}:${databasePassword}@postgres:5432/${databaseName}"
    Assert-LocalEnvValue "DATABASE_URL" $databaseUrl

    foreach ($name in $secretNames) {
        $value = Get-EnvValue $name
        if ([string]::IsNullOrWhiteSpace($value) -or $value.Length -lt 16) {
            throw "day2.env contains a missing or invalid $name value."
        }
    }

    if ($script:EnvChanged) {
        Write-Verbose "Updated day2.env entries: $($script:ChangedEnvNames -join ', ')"
        $utf8 = New-Object System.Text.UTF8Encoding($false)
        [System.IO.File]::WriteAllLines($Day2EnvPath, $script:EnvLines, $utf8)
        Write-Host "Filled missing local Day 2 settings in day2.env."
    } else {
        Write-Host "Local Day 2 environment settings are already present."
    }
}

function Assert-FirebaseConfiguration {
    if (!(Test-Path -LiteralPath $GoogleServicesPath)) {
        throw "Missing android/app/google-services.json."
    }
    if (!(Test-Path -LiteralPath $FirebaseAdminPath)) {
        throw "Missing fcm_credentials.json."
    }

    try {
        $clientConfig = Get-Content -Raw -LiteralPath $GoogleServicesPath | ConvertFrom-Json
        $adminConfig = Get-Content -Raw -LiteralPath $FirebaseAdminPath | ConvertFrom-Json
    } catch {
        throw "Firebase configuration must contain valid JSON."
    }

    $androidClients = @(
        $clientConfig.client | Where-Object {
            $_.client_info.android_client_info.package_name -eq "dev.ilgax.vidi"
        }
    )
    if ($androidClients.Count -ne 1) {
        throw "google-services.json must contain exactly one dev.ilgax.vidi Android client."
    }
    $androidClient = $androidClients[0]
    $apiKeys = @(
        $androidClient.api_key |
            ForEach-Object { $_.current_key } |
            Where-Object { ![string]::IsNullOrWhiteSpace($_) }
    )
    if (
        [string]::IsNullOrWhiteSpace($clientConfig.project_info.project_id) -or
        [string]::IsNullOrWhiteSpace($clientConfig.project_info.project_number) -or
        [string]::IsNullOrWhiteSpace($androidClient.client_info.mobilesdk_app_id) -or
        $apiKeys.Count -eq 0
    ) {
        throw "google-services.json is missing required Firebase Android app fields."
    }

    if (
        $adminConfig.type -ne "service_account" -or
        [string]::IsNullOrWhiteSpace($adminConfig.project_id) -or
        [string]::IsNullOrWhiteSpace($adminConfig.client_email) -or
        [string]::IsNullOrWhiteSpace($adminConfig.private_key) -or
        [string]::IsNullOrWhiteSpace($adminConfig.token_uri)
    ) {
        throw "fcm_credentials.json is not a complete Firebase service account."
    }
    if ($clientConfig.project_info.project_id -ne $adminConfig.project_id) {
        throw "The Android and Firebase Admin files belong to different Firebase projects."
    }

    $tokenUri = $null
    if (
        ![Uri]::TryCreate(
            [string]$adminConfig.token_uri,
            [UriKind]::Absolute,
            [ref]$tokenUri
        ) -or
        $tokenUri.Scheme -ne "https"
    ) {
        throw "fcm_credentials.json contains an invalid token_uri."
    }

    $privateKey = [string]$adminConfig.private_key
    $keyCheck = $privateKey | & docker run --rm --interactive `
        --network none `
        --read-only `
        --cap-drop ALL `
        --security-opt "no-new-privileges:true" `
        --entrypoint openssl `
        $OpenSslImage pkey -check -noout 2>&1
    if ($LASTEXITCODE -ne 0) {
        throw "fcm_credentials.json contains an invalid private key."
    }
    $null = $keyCheck

    Write-Host "Firebase client and Admin configuration are valid and match."
}

function Assert-DevelopmentCa {
    $mount = "${CertDirectory}:/certs:ro"
    $dockerArguments = @(
        "run", "--rm",
        "--network", "none",
        "--read-only",
        "--cap-drop", "ALL",
        "--cap-add", "DAC_READ_SEARCH",
        "--security-opt", "no-new-privileges:true",
        "--volume", $mount,
        $OpenSslImage
    )

    & docker @dockerArguments openssl x509 `
        -in /certs/vidi_ca.crt -noout *> $null
    if ($LASTEXITCODE -ne 0) {
        throw "Development CA certificate is invalid."
    }
    & docker @dockerArguments openssl pkey `
        -in /certs/vidi_ca.key -check -noout *> $null
    if ($LASTEXITCODE -ne 0) {
        throw "Development CA private key is invalid."
    }

    $certificatePublicKey = (
        & docker @dockerArguments openssl x509 `
            -in /certs/vidi_ca.crt -pubkey -noout 2>$null
    ) -join "`n"
    if ($LASTEXITCODE -ne 0) {
        throw "Unable to read the development CA certificate public key."
    }
    $privatePublicKey = (
        & docker @dockerArguments openssl pkey `
            -in /certs/vidi_ca.key -pubout 2>$null
    ) -join "`n"
    if ($LASTEXITCODE -ne 0) {
        throw "Unable to read the development CA private-key public component."
    }
    if ($certificatePublicKey.Trim() -cne $privatePublicKey.Trim()) {
        throw "Development CA certificate and private key do not match."
    }
}

function Initialize-DevelopmentCa {
    $certificateExists = Test-Path -LiteralPath $CaCertificatePath
    $keyExists = Test-Path -LiteralPath $CaKeyPath

    if ($certificateExists -xor $keyExists) {
        throw "Development CA is incomplete; keep or remove both certs/vidi_ca.crt and certs/vidi_ca.key."
    }
    if ($certificateExists) {
        Assert-DevelopmentCa
        Write-Host "Development CA certificate and key are valid."
        return
    }

    New-Item -ItemType Directory -Force -Path $CertDirectory | Out-Null
    $mount = "${CertDirectory}:/out"
    & docker run --rm `
        --network none `
        --user "0:0" `
        --cap-drop ALL `
        --cap-add DAC_OVERRIDE `
        --security-opt "no-new-privileges:true" `
        --volume $mount `
        $OpenSslImage sh -ec @'
set -eu
umask 077
openssl req -x509 -newkey rsa:3072 -nodes -sha256 -days 3650 \
  -subj "/CN=Vidi Development CA" \
  -keyout /out/vidi_ca.key \
  -out /out/vidi_ca.crt >/dev/null 2>&1
'@
    if ($LASTEXITCODE -ne 0) {
        throw "Failed to generate the development CA."
    }
    Assert-DevelopmentCa
    Write-Host "Generated and validated the local development CA."
}

function Invoke-Day2Compose {
    param([string[]]$Arguments)

    $dockerArguments = @(
        "compose",
        "--env-file", $Day2EnvPath,
        "--project-name", "vidi-day2",
        "-f", $ComposePath,
        "-f", $DevComposePath
    ) + $Arguments
    $previousProfiles = [Environment]::GetEnvironmentVariable(
        "COMPOSE_PROFILES",
        [EnvironmentVariableTarget]::Process
    )
    $previousDay2EnvFile = [Environment]::GetEnvironmentVariable(
        "DAY2_ENV_FILE",
        [EnvironmentVariableTarget]::Process
    )
    try {
        Remove-Item Env:COMPOSE_PROFILES -ErrorAction SilentlyContinue
        $env:DAY2_ENV_FILE = $Day2EnvPath
        & docker @dockerArguments
        if ($LASTEXITCODE -ne 0) {
            throw "Docker Compose command failed."
        }
    } finally {
        if ($null -eq $previousProfiles) {
            Remove-Item Env:COMPOSE_PROFILES -ErrorAction SilentlyContinue
        } else {
            $env:COMPOSE_PROFILES = $previousProfiles
        }
        if ($null -eq $previousDay2EnvFile) {
            Remove-Item Env:DAY2_ENV_FILE -ErrorAction SilentlyContinue
        } else {
            $env:DAY2_ENV_FILE = $previousDay2EnvFile
        }
    }
}

function Assert-ComposeVersion {
    $versionText = (& docker compose version --short 2>$null).Trim()
    $match = [regex]::Match($versionText, "(\d+)\.(\d+)\.(\d+)")
    if (!$match.Success) {
        throw "Unable to determine the Docker Compose version."
    }
    $installed = [Version]::Parse(
        "$($match.Groups[1].Value).$($match.Groups[2].Value).$($match.Groups[3].Value)"
    )
    $minimum = [Version]::Parse("2.24.4")
    if ($installed -lt $minimum) {
        throw "Docker Compose 2.24.4 or newer is required for the isolated Day 2 model."
    }
}

function Initialize-Day2 {
    if (!(Get-Command docker -ErrorAction SilentlyContinue)) {
        throw "Docker is not available on PATH."
    }
    & docker info --format "{{.ServerVersion}}" | Out-Null
    if ($LASTEXITCODE -ne 0) {
        throw "Docker Desktop is not running."
    }

    Assert-ComposeVersion
    Initialize-Environment
    Assert-FirebaseConfiguration
    Initialize-DevelopmentCa
}

function Get-Day2DataVolume {
    $volumeJson = & docker volume inspect $Day2DataVolume 2>$null
    if ($LASTEXITCODE -ne 0) {
        return $null
    }

    try {
        $volumeInfo = @(($volumeJson -join [Environment]::NewLine) | ConvertFrom-Json)[0]
    } catch {
        throw "Docker returned invalid metadata for $Day2DataVolume."
    }
    if (
        $volumeInfo.Name -ne $Day2DataVolume -or
        $null -eq $volumeInfo.Labels -or
        $volumeInfo.Labels."com.docker.compose.project" -ne "vidi-day2" -or
        $volumeInfo.Labels."com.docker.compose.volume" -ne "postgres_data"
    ) {
        throw "Refusing to remove $Day2DataVolume because its Compose ownership labels do not match."
    }
    return $volumeInfo
}

Push-Location $ProjectRoot
try {
    switch ($Command) {
        "init" {
            Initialize-Day2
        }
        "up" {
            Initialize-Day2
            Invoke-Day2Compose @(
                "up", "--detach", "--build", "--wait",
                "postgres", "mdm-init", "mdm", "admin", "core", "dns",
                "dev-gateway", "dashboard-dev"
            )
            Write-Host "Dashboard: http://localhost:5173"
            Write-Host "Android API: http://10.0.2.2:8000"
        }
        "status" {
            Invoke-Day2Compose @("ps")
        }
        "down" {
            Invoke-Day2Compose @("down", "--remove-orphans")
        }
        "reset" {
            if (!$ConfirmReset) {
                throw "Reset requires -ConfirmReset and removes only $Day2DataVolume."
            }
            Invoke-Day2Compose @("down", "--remove-orphans")
            $volumeInfo = Get-Day2DataVolume
            if ($null -ne $volumeInfo) {
                & docker volume rm $Day2DataVolume
                if ($LASTEXITCODE -ne 0) {
                    throw "Failed to remove $Day2DataVolume."
                }
                Write-Host "Removed only the isolated Day 2 database volume."
            } else {
                Write-Host "The isolated Day 2 database volume is already absent."
            }
        }
    }
} finally {
    Pop-Location
}
