#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT"

ENV_FILE="${ENV_FILE:-$ROOT/.env}"
BIN_DIR="$ROOT/bin"
BIN="$BIN_DIR/mgl-mail-server"

if [[ ! -f "$ENV_FILE" ]]; then
  echo "error: missing $ENV_FILE" >&2
  echo "copy .env.example to .env and fill in production values first" >&2
  exit 1
fi

set -a
# shellcheck disable=SC1090
source "$ENV_FILE"
set +a

export APP_ENV=production
export LISTEN_ADDR="${LISTEN_ADDR:-100.64.0.8:8085}"
export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
export CGO_ENABLED="${CGO_ENABLED:-0}"

if [[ -z "${DATABASE_URL:-}" ]]; then
  echo "error: DATABASE_URL is required" >&2
  exit 1
fi
if [[ -z "${MGL_MAIL_CRED_KEYS:-}" ]]; then
  echo "error: MGL_MAIL_CRED_KEYS is required" >&2
  exit 1
fi
if [[ "${MGL_MAIL_CRED_KEYS}" == *"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="* ]]; then
  echo "error: replace the placeholder MGL_MAIL_CRED_KEYS before production start" >&2
  exit 1
fi
if [[ "${ALLOW_PRIVATE_MAIL_HOSTS:-false}" == "true" ]]; then
  echo "error: ALLOW_PRIVATE_MAIL_HOSTS must be false in production" >&2
  exit 1
fi
if [[ "${MGL_ID_ENABLED:-true}" == "true" ]]; then
  if [[ -z "${MGL_ID_CLIENT_SECRET:-}" || "${MGL_ID_CLIENT_SECRET}" == "replace-with-client-secret" ]]; then
    echo "error: set a real MGL_ID_CLIENT_SECRET before production start" >&2
    exit 1
  fi
fi

mkdir -p "$BIN_DIR"

echo "building $BIN ..."
go build -trimpath -ldflags="-s -w" -o "$BIN" ./cmd/server

echo "starting mgl-mail production server"
echo "  APP_ENV=$APP_ENV"
echo "  LISTEN_ADDR=$LISTEN_ADDR"
echo "  CORS_ORIGINS=${CORS_ORIGINS:-}"
echo

exec "$BIN"
