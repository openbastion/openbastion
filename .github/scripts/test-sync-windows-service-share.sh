#!/usr/bin/env bash
# Verify that a consumed one-shot logoff request can be sent again with identical bytes.
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
tmp="$(mktemp -d)"
trap 'if [[ -n ${sync_pid-} ]]; then kill "$sync_pid" 2>/dev/null || true; wait "$sync_pid" 2>/dev/null || true; fi; rm -rf "$tmp"' EXIT
mkdir -p "$tmp/bin" "$tmp/host" "$tmp/guest"
export GUEST_DIR="$tmp/guest" DOCKER_CP_LOG="$tmp/docker-cp.log" RACE_DONE="$tmp/race-done" HOST_RACE_DONE="$tmp/host-race-done"
: >"$DOCKER_CP_LOG"

cat >"$tmp/bin/docker" <<'DOCKER'
#!/usr/bin/env bash
set -euo pipefail
op=$1
shift
case "$op" in
  cp)
    source=$1 destination=$2
    if [[ "$source" == *:/shared/* ]]; then
      name=${source##*/}
      cp "$GUEST_DIR/$name" "$destination"
    else
      name=${source##*/}
      cp "$source" "$GUEST_DIR/$name"
      printf '%s\n' "$name" >>"$DOCKER_CP_LOG"
    fi
    ;;
  exec)
    shift # container name
    case "$1" in
      sha256sum)
        name=${2##*/}
        sha256sum "$GUEST_DIR/$name"
        if [[ "$name" == "logoff-request" && $(cat "$GUEST_DIR/$name") == "race" && ! -e "$RACE_DONE" ]]; then
          rm -f "$GUEST_DIR/$name"
          touch "$RACE_DONE"
        fi
        ;;
      test)
        [[ "$3" == /shared/* ]]
        test -f "$GUEST_DIR/${3##*/}"
        ;;
      sh)
        find "$GUEST_DIR" -mindepth 1 -maxdepth 1 -type f -print0
        ;;
      *) echo "unexpected docker exec command: $*" >&2; exit 2 ;;
    esac
    ;;
  *) echo "unexpected docker command: $op" >&2; exit 2 ;;
esac
DOCKER
chmod +x "$tmp/bin/docker"
cat >"$tmp/bin/sha256sum" <<'SHA256SUM'
#!/usr/bin/env bash
set -euo pipefail
if [[ "$1" == *"/host/host-race.txt" && ! -e "$HOST_RACE_DONE" ]]; then
  rm -f "$1"
  touch "$HOST_RACE_DONE"
  exit 1
fi
exec /usr/bin/sha256sum "$@"
SHA256SUM
chmod +x "$tmp/bin/sha256sum"
export PATH="$tmp/bin:$PATH"

bash "$root/.github/scripts/sync-windows-service-share.sh" fake-container "$tmp/host" &
sync_pid=$!
wait_for() {
  local description=$1 condition=$2
  for _ in $(seq 1 200); do
    if eval "$condition"; then return 0; fi
    sleep 0.05
  done
  echo "FAIL: timed out waiting for $description" >&2
  return 1
}

# A host-side one-shot result can disappear after find lists it but before sha256sum runs.
printf 'consumed\n' >"$tmp/host/host-race.txt"
wait_for 'host-side deletion race to occur' '[[ -e "$HOST_RACE_DONE" ]]'
wait_for 'synchronizer survives host-side deletion race' 'kill -0 "$sync_pid"'
printf 'logoff\n' >"$tmp/host/logoff-request"
wait_for 'first request transfer' '[[ -f "$GUEST_DIR/logoff-request" ]] && [[ $(wc -l <"$DOCKER_CP_LOG") -eq 1 ]]'
# Windows consumes the request by deleting it from its share.
rm "$GUEST_DIR/logoff-request"
wait_for 'host request retirement' '[[ ! -e "$tmp/host/logoff-request" ]]'

# A second request with exactly the same payload is a new message and must be copied.
printf 'logoff\n' >"$tmp/host/logoff-request"
wait_for 'second identical request transfer' '[[ -f "$GUEST_DIR/logoff-request" ]] && [[ $(wc -l <"$DOCKER_CP_LOG") -eq 2 ]]'

# The guest can consume a one-shot request after sha256sum but before docker cp. The host copy
# must be retired exactly once, and the synchronizer must continue copying later guest files.
printf 'race\n' >"$tmp/host/logoff-request"
wait_for 'guest-side logoff deletion race to occur' '[[ -e "$RACE_DONE" ]]'
wait_for 'raced host request retirement' '[[ ! -e "$tmp/host/logoff-request" ]]'
wait_for 'synchronizer survives guest-side deletion race' 'kill -0 "$sync_pid"'
printf 'stable\n' >"$GUEST_DIR/healthy.txt"
wait_for 'a later guest file to synchronize' '[[ -f "$tmp/host/healthy.txt" ]]'

printf 'PASS: identical one-shot requests retransmit, and a consumed request race neither replays nor stops synchronization\n'
