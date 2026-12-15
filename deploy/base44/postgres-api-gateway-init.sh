#!/bin/sh
# Base44 development-only role bootstrap. Production uses postgres-start.sh.
set -eu
if [ -z "$POSTGRES_PASSWORD" ] || [ -z "$PG_PASSWORD_API_GATEWAY" ]; then
  echo "postgres-api-gateway-init: required development credentials are missing" >&2
  exit 1
fi
export PGPASSWORD="$POSTGRES_PASSWORD"
until pg_isready -h postgres -U openbastion -d postgres >/dev/null 2>&1; do
  sleep 1
done
owner=$(psql -h postgres -U openbastion -d postgres -v ON_ERROR_STOP=1 -Atc \
  "SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = 'api_gateway'")
if [ -n "$owner" ] && [ "$owner" != api_gateway ]; then
  echo "postgres-api-gateway-init: api_gateway database is owned by another role" >&2
  exit 1
fi
psql -h postgres -U openbastion -d postgres -v ON_ERROR_STOP=1 \
  --set=api_gateway_password="$PG_PASSWORD_API_GATEWAY" --quiet <<'SQL'
SELECT format('ALTER ROLE api_gateway LOGIN PASSWORD %L', :'api_gateway_password')
WHERE EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'api_gateway')
\gexec
SELECT format('CREATE ROLE api_gateway LOGIN PASSWORD %L', :'api_gateway_password')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'api_gateway')
\gexec
SELECT format('CREATE DATABASE api_gateway OWNER api_gateway')
WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = 'api_gateway')
\gexec
REVOKE ALL ON DATABASE api_gateway FROM PUBLIC;
SQL
