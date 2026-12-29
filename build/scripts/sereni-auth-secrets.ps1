# ========================================================================
#        SERENI-AUTH SECRETS (app login for the Developer section)
# ========================================================================
#
# Fills in the secrets of the sereni-auth stack in .env (services/sereni-auth
# in docker-compose.all.yaml) when they are empty. A value already set is
# kept: the database and Keycloak passwords are fixed when their volume is
# first created, so changing them later breaks the stack.
#
# Values are 64 hex characters, safe inside DATABASE_URL. They are never
# printed. EMAIL_API_KEY (serenibase and email-service), STORAGE_API_KEY
# (serenibase and the storage service) and FILE_LINK_SECRET (serenibase) are
# filled in the same way. Used by setup.ps1, setup.bat and setup-y.bat.
#
# Usage: build\scripts\sereni-auth-secrets.ps1 [-EnvPath .env]
# ========================================================================

param(
    [string]$EnvPath = ".env"
)

$SecretKeys = @(
    "SERENI_AUTH_SERVICE_CREDENTIAL",       # sereni-base -> sereni-auth (SERVICE_CREDENTIALS=primary:<this>)
    "SERENI_AUTH_KEYCLOAK_CLIENT_SECRET",   # sereni-auth -> Keycloak admin client
    "SERENI_AUTH_KEYCLOAK_ADMIN_PASSWORD",  # Keycloak console (admin user)
    "SERENI_AUTH_DB_ROOT_PASSWORD",         # sereni-auth-postgres superuser
    "SERENI_AUTH_DB_PASSWORD",              # sereni_auth database
    "SERENI_AUTH_KEYCLOAK_DB_PASSWORD",     # keycloak database
    "EMAIL_API_KEY",                        # sereni-base -> email-service
    "STORAGE_API_KEY",                      # sereni-base -> storage service
    "FILE_LINK_SECRET"                      # signs the file links of sereni-base
)

function New-HexSecret {
    $bytes = New-Object byte[] 32
    $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
    return (($bytes | ForEach-Object { $_.ToString("x2") }) -join "")
}

if (-not (Test-Path $EnvPath)) {
    Write-Host "[ERROR] $EnvPath not found" -ForegroundColor Red
    exit 1
}

$content = [System.IO.File]::ReadAllText((Resolve-Path $EnvPath))
$generated = 0
foreach ($key in $SecretKeys) {
    $pattern = "(?m)^$key=(.*?)\r?$"
    $m = [regex]::Match($content, $pattern)
    if ($m.Success -and -not [string]::IsNullOrWhiteSpace($m.Groups[1].Value)) {
        continue
    }
    $line = "$key=$(New-HexSecret)"
    if ($m.Success) {
        $content = [regex]::Replace($content, "(?m)^$key=.*?(?=\r?$)", $line)
    } else {
        $content = $content.TrimEnd() + "`n$line`n"
    }
    $generated++
}

if ($generated -gt 0) {
    $utf8NoBom = New-Object System.Text.UTF8Encoding($false)
    [System.IO.File]::WriteAllText((Resolve-Path $EnvPath), $content, $utf8NoBom)
    Write-Host "[OK] Secrets: generated $generated secret(s) in $EnvPath" -ForegroundColor Green
} else {
    Write-Host "[OK] Secrets already set in $EnvPath (kept)" -ForegroundColor Green
}
