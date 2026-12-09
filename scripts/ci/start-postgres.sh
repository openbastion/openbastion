#!/usr/bin/env bash
# Start the ephemeral CI PostgreSQL instance without storing credentials in workflow YAML.
set -Eeuo pipefail

: "${RUNNER_TEMP:?RUNNER_TEMP must be set by GitHub Actions}"
work="$RUNNER_TEMP/openbastion-postgres"
auth_file="$work/auth-token"
container_env="$work/container.env"
test_env="$RUNNER_TEMP/postgres-test-env.sh"

umask 077
mkdir -p "$work"
openssl rand -hex 32 > "$auth_file"
auth_token="$(cat "$auth_file")"
echo "::add-mask::$auth_token"
unset auth_token

cat > "$container_env" <<'EOF'
POSTGRES_USER=openbastion
POSTGRES_PASSWORD_FILE=/run/secrets/postgres-auth
POSTGRES_DB=openbastion
EOF
chmod 600 "$container_env"

cat > "$test_env" <<'EOF'
pg_auth_token="$(cat "$RUNNER_TEMP/openbastion-postgres/auth-token")"
export PGPASSWORD="$pg_auth_token"
unset pg_auth_token
export TEST_DATABASE_URL="postgres://openbastion@127.0.0.1:5432/openbastion?sslmode=disable"
export ADR0138_WORKFLOW_DATABASE_URL="postgres://openbastion@127.0.0.1:5432/adr0138_workflow_e2e?sslmode=disable"
export ADR0138_BROKER_DATABASE_URL="postgres://openbastion@127.0.0.1:5432/adr0138_broker_e2e?sslmode=disable"
export ADR0138_AUDIT_DATABASE_URL="postgres://openbastion@127.0.0.1:5432/adr0138_audit_e2e?sslmode=disable"
EOF
chmod 600 "$test_env"

docker run -d --name openbastion-postgres \
  --env-file "$container_env" \
  --mount "type=bind,src=$auth_file,dst=/run/secrets/postgres-auth,readonly" \
  -p 127.0.0.1:5432:5432 \
  --health-cmd='pg_isready -U openbastion' \
  --health-interval=2s --health-timeout=5s --health-retries=30 \
  openbastion-postgres:ci

for attempt in $(seq 1 60); do
  status="$(docker inspect --format='{{.State.Health.Status}}' openbastion-postgres)"
  [[ "$status" == healthy ]] && exit 0
  if [[ "$status" == unhealthy ]]; then
    docker logs openbastion-postgres
    exit 1
  fi
  sleep 2
done

docker logs openbastion-postgres
exit 1
