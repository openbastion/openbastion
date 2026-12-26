#!/usr/bin/env bash
# gopher-rdp.sh against a network that fails: the fetch is tried again, a bounded number of times,
# and a fetch that never succeeds still fails the step. No network, no Windows, no real pause.
set -euo pipefail
cd "$(dirname "$0")/../.."
script=$PWD/test/integration/testdata/rdp/windows/gopher-rdp.sh
commit=$(sed -n 's/^commit=\([0-9a-f]\{40\}\).*/\1/p' "$script")
[[ -n $commit ]] || { echo 'FAIL: no pinned commit in gopher-rdp.sh' >&2; exit 1; }
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"
export CALLS=$tmp/calls COMMIT=$commit

cat >"$tmp/bin/git" <<'GIT'
#!/usr/bin/env bash
case "$1" in
  fetch)
    [[ "${*: -1}" == "$COMMIT" ]] || { echo "fetch of another commit: $*" >&2; exit 2; }
    echo fetch >>"$CALLS"
    (( $(grep -c '^fetch$' "$CALLS") > FAILURES )) || exit "$FAILURE_STATUS" ;;
  rev-parse) echo "$COMMIT" ;;
esac
GIT
cat >"$tmp/bin/timeout" <<'TIMEOUT'
#!/usr/bin/env bash
echo "limit $1 ${2##*/}" >>"$CALLS"
shift
exec "$@"
TIMEOUT
cat >"$tmp/bin/sleep" <<'SLEEP'
#!/usr/bin/env bash
echo "sleep $1" >>"$CALLS"
SLEEP
# The client `go build` would produce: it says it ran, and writes the log the script reads.
cat >"$tmp/bin/go" <<'GO'
#!/usr/bin/env bash
while [[ $1 != -o ]]; do shift; done
cat >"$2" <<'CLIENT'
#!/usr/bin/env bash
echo client >>"$CALLS"
for arg; do [[ $arg != -log-file=* ]] || echo connected >"${arg#-log-file=}"; done
CLIENT
chmod +x "$2"
GO
chmod +x "$tmp/bin/"*
echo secret >"$tmp/auth"

expect() { # expect FAILURES FAILURE_STATUS WANTED_STATUS "wanted calls" "what"
  local status=0 calls
  rm -rf "$tmp/work" "$tmp/dump" "$CALLS"
  mkdir "$tmp/dump"
  FAILURES=$1 FAILURE_STATUS=$2 PATH="$tmp/bin:$PATH" RDP_WINDOWS_ADDRESS=127.0.0.1:3389 \
    RDP_WINDOWS_USER=operator RDP_WINDOWS_AUTH_FILE="$tmp/auth" \
    bash "$script" "$tmp/work" "$tmp/dump" >"$tmp/output" 2>&1 || status=$?
  calls=$(paste -sd, "$CALLS")
  if [[ $status -ne $3 || $calls != "$4" ]]; then
    printf 'FAIL: %s: exit %s (wanted %s)\ncalls:  %s\nwanted: %s\n' "$5" "$status" "$3" "$calls" "$4" >&2
    cat "$tmp/output" >&2
    exit 1
  fi
}

fetch='limit 60 git,fetch'
run='limit 40 gopher-rdp,client'
expect 0 128 0 "$fetch,$run" 'a network that answers: one fetch, no pause'
expect 1 128 0 "$fetch,sleep 5,$fetch,$run" 'one failure (2026-12-21): fetched again, the client runs'
expect 4 124 0 "$fetch,sleep 5,$fetch,sleep 10,$fetch,sleep 20,$fetch,sleep 40,$fetch,$run" 'the last attempt succeeds'
expect 99 128 128 "$fetch,sleep 5,$fetch,sleep 10,$fetch,sleep 20,$fetch,sleep 40,$fetch" 'no network at all: the step fails, no client runs'
grep -q 'fetch attempt 5 of 5 failed (exit 128' "$tmp/output" || { echo 'FAIL: the log does not say why' >&2; cat "$tmp/output" >&2; exit 1; }
echo 'PASS: gopher-rdp fetch'
