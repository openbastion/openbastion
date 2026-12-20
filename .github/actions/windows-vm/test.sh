#!/usr/bin/env bash
# Offline contract tests for the Windows VM lifecycle dispatcher. Docker and host commands are stubbed.
set -Eeuo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo=$(cd "$here/../../.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/bin" "$tmp/runner/windows/shared/run" "$tmp/runner/windows/dump"

cat > "$tmp/bin/docker" <<'DOCKER'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$DOCKER_CALLS"
if [[ $1 == inspect ]]; then
  echo running
elif [[ $1 == logs ]]; then
  echo 'mock Windows container log'
fi
DOCKER
cat > "$tmp/bin/timeout" <<'TIMEOUT'
#!/usr/bin/env bash
exit 0
TIMEOUT
cat > "$tmp/bin/sleep" <<'SLEEP'
#!/usr/bin/env bash
exit 0
SLEEP
cat > "$tmp/bin/sudo" <<'SUDO'
#!/usr/bin/env bash
# The stop operation must not need privileged file operations in this offline test.
exit 0
SUDO
chmod +x "$tmp/bin/"*

export PATH="$tmp/bin:$PATH"
export GITHUB_WORKSPACE="$repo"
export RUNNER_TEMP="$tmp/runner"
export DOCKER_CALLS="$tmp/docker.calls"
export WINDOWS_VM_DIR="$RUNNER_TEMP/windows"
export WINDOWS_VM_CONTAINER=openbastion-rdp-windows
export WINDOWS_VM_GUEST_STATE=''
export WINDOWS_VM_OVERLAY=''
export WINDOWS_VM_IMAGE=''
export WINDOWS_VM_BACKGROUND=false
export WINDOWS_VM_TIMEOUT_MINUTES=1
export WINDOWS_VM_EXPORT_WAIT_SECONDS=0
export GHCR_USERNAME=''
export GHCR_TOKEN=''
printf "WINDOWS_PASSWORD=test\n" > "$WINDOWS_VM_DIR/compose.env"
printf "RDP_WINDOWS=1\n" > "$WINDOWS_VM_DIR/test.env"

run_op() {
  WINDOWS_VM_OPERATION=$1 bash "$here/lifecycle.sh"
}

run_op healthcheck >/dev/null

# Clone readiness is based on the guest-published marker, not container liveness alone.
echo 'ready' > "$WINDOWS_VM_DIR/shared/rdp-ready.txt"
WINDOWS_VM_IMAGE=clone run_op wait-ready >/dev/null

echo 'diagnostic-export' > "$WINDOWS_VM_DIR/shared/export-status.txt"
echo 'must-not-be-copied' > "$WINDOWS_VM_DIR/shared/run/operator-password"
run_op collect-logs >/dev/null
grep -q 'mock Windows container log' "$WINDOWS_VM_DIR/dump/container.log"
grep -q 'diagnostic-export' "$WINDOWS_VM_DIR/dump/events/export-status.txt"
[[ ! -e "$WINDOWS_VM_DIR/dump/events/run/operator-password" ]]

run_op stop >/dev/null
[[ ! -e "$WINDOWS_VM_DIR/compose.env" ]]
[[ ! -e "$WINDOWS_VM_DIR/test.env" ]]
[[ ! -e "$WINDOWS_VM_DIR/shared/run" ]]
grep -q 'compose .*down -v' "$DOCKER_CALLS"

printf 'Windows VM lifecycle offline tests passed.\n'
