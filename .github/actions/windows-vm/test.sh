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

# Exercise every existing prepare.sh target mode with throwaway credentials and directories.
prepare_script="$repo/test/integration/testdata/rdp/windows/prepare.sh"
for mode in fresh base clone kerberos rdsh; do
  dir="$tmp/prepare/$mode"
  mkdir -p "$dir"
  case "$mode" in
    fresh) WINDOWS_IMAGE= bash "$prepare_script" "$dir" 16 none en-US 2022 none >/dev/null ;;
    base) WINDOWS_IMAGE=base bash "$prepare_script" "$dir" 16 none en-US 2022 none >/dev/null ;;
    clone) WINDOWS_IMAGE=clone bash "$prepare_script" "$dir" 16 none en-US 2022 none >/dev/null ;;
    kerberos) WINDOWS_IMAGE= bash "$prepare_script" "$dir" 16 none en-US 2022 kerberos >/dev/null ;;
    rdsh) WINDOWS_IMAGE= bash "$prepare_script" "$dir" 16 none en-US 2022 rdsh >/dev/null ;;
  esac
  [[ -s "$dir/compose.env" && -s "$dir/test.env" ]]
done
# The disk unpacker must reject mutable tags before invoking Docker.
if bash "$repo/test/integration/testdata/rdp/windows/image.sh" unpack ghcr.io/example/windows:latest "$tmp/storage" >"$tmp/image-invalid.log" 2>&1; then
  echo 'image.sh accepted a mutable tag; expected digest validation to fail' >&2
  exit 1
fi
grep -q 'not pinned by its digest' "$tmp/image-invalid.log"

export PATH="$tmp/bin:$PATH"
export GITHUB_WORKSPACE="$repo"
export RUNNER_TEMP="$tmp/runner"
export DOCKER_CALLS="$tmp/docker.calls"
export WINDOWS_VM_DIR="$RUNNER_TEMP/windows"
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
printf 'private' > "$WINDOWS_VM_DIR/ca.key"
printf 'credential' > "$WINDOWS_VM_DIR/operator-auth"

run_op() {
  WINDOWS_VM_OPERATION=$1 bash "$here/lifecycle.sh"
}

run_op healthcheck >/dev/null

# The background clone has a separate startup result, then guest readiness requires its own marker.
echo '0' > "$RUNNER_TEMP/windows-vm-clone.rc"
echo 'mock clone started' > "$RUNNER_TEMP/windows-vm-clone.log"
WINDOWS_VM_IMAGE=clone WINDOWS_VM_BACKGROUND=true run_op wait-start >/dev/null
echo 'ready' > "$WINDOWS_VM_DIR/shared/rdp-ready.txt"
WINDOWS_VM_IMAGE=clone WINDOWS_VM_BACKGROUND=true run_op wait-ready >/dev/null

echo 'diagnostic-export' > "$WINDOWS_VM_DIR/shared/export-status.txt"
echo 'must-not-be-copied' > "$WINDOWS_VM_DIR/shared/run/operator-password"
run_op collect-logs >/dev/null
grep -q 'mock Windows container log' "$WINDOWS_VM_DIR/dump/container.log"
grep -q 'diagnostic-export' "$WINDOWS_VM_DIR/dump/events/export-status.txt"
[[ ! -e "$WINDOWS_VM_DIR/dump/events/run/operator-password" ]]

run_op stop >/dev/null
[[ ! -e "$WINDOWS_VM_DIR/compose.env" ]]
[[ ! -e "$WINDOWS_VM_DIR/test.env" ]]
[[ ! -e "$WINDOWS_VM_DIR/ca.key" ]]
[[ ! -e "$WINDOWS_VM_DIR/operator-auth" ]]
[[ ! -e "$WINDOWS_VM_DIR/shared/run" ]]
grep -q 'compose .*down -v' "$DOCKER_CALLS"

printf 'Windows VM lifecycle offline tests passed.\n'
