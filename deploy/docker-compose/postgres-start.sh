#!/bin/sh
# PostgreSQL for OpenBastion. The upstream entrypoint runs as before; once the final server
# listens on TCP, the roles and databases of the services that came after the first installations
# are made or brought up to date through the local socket. The superuser password stays inside this
# container. Healthy only once each database is ready and owned by its service's role.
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

# ensure <service> <variable of its password>: its role, and its database, which it owns.
ensure() {
  export ROLE="$1"
  eval "export ROLE_PASSWORD=\${$2:-}"
  owner=$(psql --no-password -h /var/run/postgresql -U "$POSTGRES_USER" -d postgres \
    --set=ON_ERROR_STOP=1 --tuples-only --no-align \
    --command="SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = '$1'") || return 1
  if [ -n "$owner" ] && [ "$owner" != "$1" ]; then
    echo "postgres-start: the $1 database is owned by another role" >&2
    return 1
  fi
  psql --no-password -h /var/run/postgresql -U "$POSTGRES_USER" -d postgres --set=ON_ERROR_STOP=1 --quiet <<'SQL'
\getenv role ROLE
\getenv role_password ROLE_PASSWORD
SELECT format('ALTER ROLE %I LOGIN PASSWORD %L', :'role', :'role_password')
WHERE EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'role')
\gexec
SELECT format('CREATE ROLE %I LOGIN PASSWORD %L', :'role', :'role_password')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'role')
\gexec
SELECT format('CREATE DATABASE %I OWNER %I', :'role', :'role')
WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = :'role')
\gexec
REVOKE ALL ON DATABASE :"role" FROM PUBLIC;
SQL
}

for service in api_gateway:PG_PASSWORD_API_GATEWAY video_recorder:PG_PASSWORD_VIDEO_RECORDER agent_control:PG_PASSWORD_AGENT_CONTROL host_telemetry:PG_PASSWORD_HOST_TELEMETRY; do
  name=${service%%:*} variable=${service#*:}
  eval "password=\${$variable:-}"
  if [ -z "$password" ] && [ "$name" != api_gateway ]; then
    continue # not in this installation
  fi
  if [ -z "$password" ] || ! ensure "$name" "$variable"; then
    echo "postgres-start: the role and the database of $name could not be made: PostgreSQL stays unhealthy" >&2
    wait "$pid"
    exit 1
  fi
  echo "postgres-start: the role and the database of $name are ready"
done
unset password ROLE ROLE_PASSWORD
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
