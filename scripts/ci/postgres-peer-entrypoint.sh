#!/usr/bin/env bash
# Container entrypoint: peer authentication only; no TCP listener or shared password.
set -Eeuo pipefail

: "${CI_HOST_UID:?CI_HOST_UID is required}"
: "${CI_HOST_USER:?CI_HOST_USER is required}"
: "${PGDATA:=/var/lib/postgresql/data}"
socket_dir=/var/run/postgresql

[[ "$CI_HOST_UID" =~ ^[0-9]+$ ]] || { echo "invalid CI host uid" >&2; exit 1; }
[[ "$CI_HOST_USER" =~ ^[a-z_][a-z0-9_-]*$ ]] || { echo "invalid CI host user" >&2; exit 1; }

mkdir -p "$PGDATA" "$socket_dir"
chown postgres:postgres "$PGDATA"
chmod 0777 "$socket_dir"

if ! getent passwd "$CI_HOST_UID" >/dev/null; then
  if getent passwd "$CI_HOST_USER" >/dev/null; then
    echo "CI host username already exists with a different uid" >&2
    exit 1
  fi
  useradd --no-create-home --shell /usr/sbin/nologin --uid "$CI_HOST_UID" "$CI_HOST_USER"
fi
peer_user="$(getent passwd "$CI_HOST_UID" | cut -d: -f1)"
[[ -n "$peer_user" ]] || { echo "cannot resolve CI host uid" >&2; exit 1; }

gosu postgres initdb -D "$PGDATA" --auth-local=peer --auth-host=scram-sha-256

cat > "$PGDATA/pg_ident.conf" <<EOF
ci postgres postgres
ci $peer_user openbastion
EOF
cat > "$PGDATA/pg_hba.conf" <<'EOF'
local all all peer map=ci
host all all 0.0.0.0/0 reject
host all all ::/0 reject
EOF
chown postgres:postgres "$PGDATA/pg_ident.conf" "$PGDATA/pg_hba.conf"
chmod 0600 "$PGDATA/pg_ident.conf" "$PGDATA/pg_hba.conf"

gosu postgres pg_ctl -D "$PGDATA" -o "-c unix_socket_directories=$socket_dir" -w start
gosu postgres psql -h "$socket_dir" -U postgres -v ON_ERROR_STOP=1 <<'SQL'
CREATE ROLE openbastion WITH LOGIN SUPERUSER;
CREATE DATABASE openbastion OWNER openbastion;
CREATE DATABASE adr0138_workflow_e2e OWNER openbastion;
CREATE DATABASE adr0138_broker_e2e OWNER openbastion;
CREATE DATABASE adr0138_audit_e2e OWNER openbastion;
SQL
gosu postgres pg_ctl -D "$PGDATA" -m fast -w stop

exec gosu postgres postgres -D "$PGDATA" -c "unix_socket_directories=$socket_dir"
