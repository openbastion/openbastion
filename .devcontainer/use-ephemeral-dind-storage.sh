#!/usr/bin/env bash
# Move Docker and containerd runtime data to the large, disposable Codespaces /tmp.
# The persistent DinD volumes are deliberately left untouched.
set -Eeuo pipefail

DOCKER_CONFIG=${DOCKER_CONFIG:-/etc/docker/daemon.json}
CONTAINERD_CONFIG=${CONTAINERD_CONFIG:-/etc/containerd/config.toml}
DOCKER_ROOT=${EPHEMERAL_DOCKER_ROOT:-/tmp/codespaces-dind/docker}
CONTAINERD_ROOT=${EPHEMERAL_CONTAINERD_ROOT:-/tmp/codespaces-dind/containerd}
DOCKER_INIT=${DOCKER_INIT:-/usr/local/share/docker-init.sh}

log() { printf '[ephemeral-dind] %s\n' "$*"; }
die() { log "ERROR: $*" >&2; exit 1; }

command -v findmnt >/dev/null || die 'findmnt is required.'
command -v python3 >/dev/null || die 'python3 is required.'
[[ -x "$DOCKER_INIT" ]] || die "Docker init script not found or not executable: $DOCKER_INIT"
[[ -f "$CONTAINERD_CONFIG" ]] || die "containerd config not found: $CONTAINERD_CONFIG"

TMP_TARGET=$(findmnt -rn -T /tmp -o TARGET | head -n1)
TMP_SOURCE=$(findmnt -rn -T /tmp -o SOURCE | head -n1)
[[ "$TMP_TARGET" == /tmp ]] || die "/tmp is not a dedicated mount (target: ${TMP_TARGET:-none}). Refusing to fill the container root filesystem."
[[ -w /tmp ]] || die '/tmp is not writable.'

if [[ ${1:-} == --check ]]; then
  log "/tmp mount: $TMP_SOURCE"
  df -h /tmp
  log "Docker root target: $DOCKER_ROOT"
  log "containerd root target: $CONTAINERD_ROOT"
  exit 0
fi
[[ $# -eq 0 ]] || die 'Usage: use-ephemeral-dind-storage.sh [--check]'
[[ $(id -u) -eq 0 ]] || die 'Run this script as root (for example: sudo bash scripts/use-ephemeral-dind-storage.sh).'

# Later starts already load these persistent config files while /tmp is new.
# Avoid an unnecessary daemon restart when both engines are healthy there.
CURRENT_CONTAINERD_ROOT=$(python3 - "$CONTAINERD_CONFIG" <<'PYCONFIG'
import sys, tomllib
with open(sys.argv[1], "rb") as stream:
    print(tomllib.load(stream).get("root", ""))
PYCONFIG
)
CURRENT_DOCKER_ROOT=$(docker info --format '{{.DockerRootDir}}' 2>/dev/null || true)
if [[ "$CURRENT_DOCKER_ROOT" == "$DOCKER_ROOT" \
      && "$CURRENT_CONTAINERD_ROOT" == "$CONTAINERD_ROOT" ]] \
      && command -v ctr >/dev/null \
      && pgrep -x containerd >/dev/null 2>&1 \
      && ctr --address /run/containerd/containerd.sock version >/dev/null 2>&1; then
  log 'Docker and containerd are already healthy on the disposable /tmp roots; no restart needed.'
  exit 0
fi

mkdir -p "$(dirname "$DOCKER_CONFIG")" "$(dirname "$CONTAINERD_CONFIG")" "$DOCKER_ROOT" "$CONTAINERD_ROOT"

# Stop running containers before stopping the daemon. Data in the persistent
# DinD volumes is intentionally not copied or deleted.
if command -v docker >/dev/null && docker info >/dev/null 2>&1; then
  mapfile -t running_containers < <(docker ps -q)
  if ((${#running_containers[@]})); then
    log "Stopping ${#running_containers[@]} running container(s) before switching storage."
    docker stop --time 10 "${running_containers[@]}" >/dev/null
  fi
fi

log 'Stopping dockerd and containerd.'
pkill -TERM -x dockerd 2>/dev/null || true
for _ in {1..100}; do
  pgrep -x dockerd >/dev/null || break
  sleep 0.1
done
pgrep -x dockerd >/dev/null && die 'dockerd did not stop cleanly.'
pkill -TERM -x containerd 2>/dev/null || true
for _ in {1..100}; do
  pgrep -x containerd >/dev/null || break
  sleep 0.1
done
pgrep -x containerd >/dev/null && die 'containerd did not stop cleanly.'

# Preserve unrelated daemon settings while overriding only data-root.
python3 - "$DOCKER_CONFIG" "$DOCKER_ROOT" <<'PY'
import json
import os
import sys

path, root = sys.argv[1:]
config = {}
if os.path.exists(path):
    with open(path, encoding="utf-8") as stream:
        config = json.load(stream)
if not isinstance(config, dict):
    raise SystemExit(f"Docker config must be a JSON object: {path}")
config["data-root"] = root
tmp = path + ".codespaces-tmp"
with open(tmp, "w", encoding="utf-8") as stream:
    json.dump(config, stream, indent=2)
    stream.write("\n")
os.replace(tmp, path)
PY

# Change only containerd's top-level root; retain its state path, imports,
# snapshotter settings, and the feature-provided disabled_plugins list.
if grep -Eq "^root[[:space:]]*=" "$CONTAINERD_CONFIG"; then
  sed -i -E "0,/^root[[:space:]]*=.*/s|^root[[:space:]]*=.*|root = '$CONTAINERD_ROOT'|" "$CONTAINERD_CONFIG"
else
  sed -i "1i root = '$CONTAINERD_ROOT'" "$CONTAINERD_CONFIG"
fi

log "Restarting Docker using $DOCKER_INIT (preserves the Codespaces DinD startup options)."
"$DOCKER_INIT" true

for _ in {1..60}; do
  if docker info >/dev/null 2>&1; then break; fi
  sleep 1
done
docker info >/dev/null 2>&1 || die 'Docker did not become ready after restart.'
ACTUAL_DOCKER_ROOT=$(docker info --format '{{.DockerRootDir}}')
[[ "$ACTUAL_DOCKER_ROOT" == "$DOCKER_ROOT" ]] || die "Unexpected Docker root: $ACTUAL_DOCKER_ROOT (expected $DOCKER_ROOT)."
[[ "$(findmnt -rn -T "$DOCKER_ROOT" -o TARGET | head -n1)" == /tmp ]] || die 'Docker root is not backed by /tmp.'
[[ "$(findmnt -rn -T "$CONTAINERD_ROOT" -o TARGET | head -n1)" == /tmp ]] || die 'containerd root is not backed by /tmp.'

log 'Docker and containerd now use disposable /tmp storage.'
docker info --format 'DockerRootDir={{.DockerRootDir}} Driver={{.Driver}}'
df -h /tmp
