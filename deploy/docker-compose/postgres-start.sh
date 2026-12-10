#!/bin/sh
# PostgreSQL for OpenBastion (ADR-0188). The upstream entrypoint runs as before; once the final
# server listens on TCP — after the first-start init scripts — the Video Recorder's role and
# database are made or brought up to date here, through the local socket, so that no other
# container is ever given the superuser password. Healthy only once that is done: a database the
# Video Recorder does not own, or any error, keeps PostgreSQL unhealthy and the stack waiting.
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

if [ -n "${PG_PASSWORD_VIDEO_RECORDER:-}" ]; then
  if ! ensure_video_recorder; then
    echo "postgres-start: the Video Recorder's role and database could not be made: PostgreSQL stays unhealthy" >&2
    wait "$pid"
    exit 1
  fi
  echo "postgres-start: the Video Recorder's role and database are ready"
fi
touch "$ready"
wait "$pid"
