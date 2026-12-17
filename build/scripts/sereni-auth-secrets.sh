#!/usr/bin/env bash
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
# filled in the same way. Used by setup.sh.
#
# Usage: build/scripts/sereni-auth-secrets.sh [.env]
# ========================================================================
set -eu

ENV_FILE="${1:-.env}"

SECRET_KEYS="
SERENI_AUTH_SERVICE_CREDENTIAL
SERENI_AUTH_KEYCLOAK_CLIENT_SECRET
SERENI_AUTH_KEYCLOAK_ADMIN_PASSWORD
SERENI_AUTH_DB_ROOT_PASSWORD
SERENI_AUTH_DB_PASSWORD
SERENI_AUTH_KEYCLOAK_DB_PASSWORD
EMAIL_API_KEY
STORAGE_API_KEY
FILE_LINK_SECRET
"

new_hex_secret() {
    if command -v openssl >/dev/null 2>&1; then
        openssl rand -hex 32
    else
        head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n'
        echo
    fi
}

if [ ! -f "$ENV_FILE" ]; then
    echo "[ERROR] $ENV_FILE not found" >&2
    exit 1
fi

generated=0
for key in $SECRET_KEYS; do
    current=$(grep -E "^${key}=" "$ENV_FILE" 2>/dev/null | tail -n 1 | cut -d'=' -f2- | tr -d '\r' || true)
    if [ -n "$current" ]; then
        continue
    fi
    value=$(new_hex_secret)
    if grep -qE "^${key}=" "$ENV_FILE"; then
        tmp="${ENV_FILE}.tmp.$$"
        # hex only: no characters that need escaping
        sed "s|^${key}=.*|${key}=${value}|" "$ENV_FILE" > "$tmp" && mv "$tmp" "$ENV_FILE"
    else
        printf '%s=%s\n' "$key" "$value" >> "$ENV_FILE"
    fi
    generated=$((generated + 1))
done

if [ "$generated" -gt 0 ]; then
    echo "[OK] Secrets: generated $generated secret(s) in $ENV_FILE"
else
    echo "[OK] Secrets already set in $ENV_FILE (kept)"
fi
