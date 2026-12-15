#!/bin/sh
# PostgreSQL for OpenBastion. The upstream entrypoint runs as before; once the final server
# listens on TCP, the API Gateway and Video Recorder roles/databases are made or brought up to
# date through the local socket. The superuser password stays inside this container. Healthy
# only once both databases are ready and owned by their designated service roles.
set -eu

ready=/var/run/postgresql/openbastion-roles-ready
rm -f "$ready"

docker-entrypoint.sh "$@" &
pid=$!
trap 'kill -TERM "$pid" 2>/dev/null; wait "$pid"; exit $?' TERM INT

stopped() {
  status=0
  wait "$pid" || status=$?
  echo "postgres-start: PostgreSQL stopped (status $status) before it was ready" >&2
  exit 1
}

tries=0
until pg_isready -q -h 127.0.0.1 -U "$POSTGRES_USER" -d postgres; do
  kill -0 "$pid" 2>/dev/null || stopped
  tries=$((tries + 1))
  if [ "$tries" -ge 600 ]; then
    echo "postgres-start: PostgreSQL did not listen on TCP within ten minutes" >&2
    kill -TERM "$pid" 2>/dev/null
    wait "$pid" || true
    exit 1
  fi
  sleep 1
done

ensure_api_gateway() {
  owner=$(psql --no-password -h /var/run/postgresql -U "$POSTGRES_USER" -d postgres \
    --set=ON_ERROR_STOP=1 --tuples-only --no-align \
    --command="SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = 'api_gateway'") || return 1
  if [ -n "$owner" ] && [ "$owner" != api_gateway ]; then
    echo "postgres-start: the api_gateway database is owned by another role" >&2
    return 1
  fi
  psql --no-password -h /var/run/postgresql -U "$POSTGRES_USER" -d postgres --set=ON_ERROR_STOP=1 --quiet <<'SQL'
\getenv api_gateway_password PG_PASSWORD_API_GATEWAY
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
}

ensure_video_recorder() {
  owner=$(psql --no-password -h /var/run/postgresql -U "$POSTGRES_USER" -d postgres \
    --set=ON_ERROR_STOP=1 --tuples-only --no-align \
    --command="SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = 'video_recorder'") || return 1
  if [ -n "$owner" ] && [ "$owner" != video_recorder ]; then
    echo "postgres-start: the video_recorder database is owned by another role" >&2
    return 1
  fi
  psql --no-password -h /var/run/postgresql -U "$POSTGRES_USER" -d postgres --set=ON_ERROR_STOP=1 --quiet <<'SQL'
\getenv video_password PG_PASSWORD_VIDEO_RECORDER
SELECT format('ALTER ROLE video_recorder LOGIN PASSWORD %L', :'video_password')
WHERE EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'video_recorder')
\gexec
SELECT format('CREATE ROLE video_recorder LOGIN PASSWORD %L', :'video_password')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'video_recorder')
\gexec
SELECT format('CREATE DATABASE video_recorder OWNER video_recorder')
WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = 'video_recorder')
\gexec
REVOKE ALL ON DATABASE video_recorder FROM PUBLIC;
SQL
}

if [ -z "${PG_PASSWORD_API_GATEWAY:-}" ] || ! ensure_api_gateway; then
  echo "postgres-start: the API Gateway role and database could not be made: PostgreSQL stays unhealthy" >&2
  wait "$pid"
  exit 1
fi
echo "postgres-start: the API Gateway role and database are ready"

if [ -n "${PG_PASSWORD_VIDEO_RECORDER:-}" ]; then
  if ! ensure_video_recorder; then
    echo "postgres-start: the Video Recorder's role and database could not be made: PostgreSQL stays unhealthy" >&2
    wait "$pid"
    exit 1
  fi
  echo "postgres-start: the Video Recorder's role and database are ready"
fi
touch "$ready"

# ADR-0189: the pki job renews the server certificate at every `up`, but PostgreSQL reads it only
# at start and on SIGHUP. Reload once the certificate or key has changed and then stayed the same
# for a whole check (60 s), so the server never keeps one that expires, and never reloads a copy
# caught half-written or before pki.sh has handed the key back to PostgreSQL. A reload that cannot
# load the files keeps the previous certificate; owner and mode are part of what is compared, so a
# key handed back later is reloaded then.
fingerprint() {
  { stat -c '%u %g %a' /pki/cert.pem /pki/key.pem; cat /pki/cert.pem /pki/key.pem; } 2>/dev/null | cksum
}
watch_certificate() {
  loaded=$(fingerprint)
  previous=$loaded
  while kill -0 "$pid" 2>/dev/null; do
    sleep 60
    now=$(fingerprint)
    if [ "$now" = "$previous" ] && [ "$now" != "$loaded" ]; then
      if kill -HUP "$pid" 2>/dev/null; then
        echo "postgres-start: the server certificate changed: configuration reloaded"
      fi
      loaded=$now
    fi
    previous=$now
  done
}
watch_certificate &
wait "$pid"
