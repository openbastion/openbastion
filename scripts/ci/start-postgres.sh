#!/usr/bin/env bash
# Start an isolated CI PostgreSQL instance over a peer-authenticated Unix socket.
set -Eeuo pipefail

: "${RUNNER_TEMP:?RUNNER_TEMP must be set by GitHub Actions}"
: "${GITHUB_WORKSPACE:?GITHUB_WORKSPACE must be set by GitHub Actions}"

socket_dir="$RUNNER_TEMP/openbastion-postgres-socket"
test_env="$RUNNER_TEMP/postgres-test-env.sh"
entrypoint="$GITHUB_WORKSPACE/scripts/ci/postgres-peer-entrypoint.sh"

mkdir -p "$socket_dir"
chmod 0777 "$socket_dir"
chmod 0755 "$entrypoint"

docker run -d --name openbastion-postgres --network none \
  -e CI_HOST_UID="$(id -u)" -e CI_HOST_USER="$(id -un)" \
  -v "$socket_dir:/var/run/postgresql" \
  -v "$entrypoint:/usr/local/bin/openbastion-postgres-entrypoint:ro" \
  --entrypoint bash \
  --health-cmd='pg_isready -h /var/run/postgresql -U postgres' \
  --health-interval=2s --health-timeout=5s --health-retries=30 \
  openbastion-postgres:ci /usr/local/bin/openbastion-postgres-entrypoint

cat > "$test_env" <<'EOF'
socket_dir="$RUNNER_TEMP/openbastion-postgres-socket"
export TEST_DATABASE_URL="postgres://openbastion@/openbastion?host=$socket_dir&sslmode=disable"
export ADR0138_WORKFLOW_DATABASE_URL="postgres://openbastion@/adr0138_workflow_e2e?host=$socket_dir&sslmode=disable"
export ADR0138_BROKER_DATABASE_URL="postgres://openbastion@/adr0138_broker_e2e?host=$socket_dir&sslmode=disable"
export ADR0138_AUDIT_DATABASE_URL="postgres://openbastion@/adr0138_audit_e2e?host=$socket_dir&sslmode=disable"
EOF
chmod 600 "$test_env"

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
