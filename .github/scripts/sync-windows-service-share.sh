#!/usr/bin/env bash
# Keep the runner's test share and the Windows service's named-volume share in sync.
# Only root-level files are synchronized: /shared/run contains per-run secrets and must
# remain inside the Windows service container after the initial one-way credential transfer.
set -euo pipefail

container=${1:?usage: sync-windows-service-share.sh CONTAINER_ID SHARED_DIR}
shared=${2:?usage: sync-windows-service-share.sh CONTAINER_ID SHARED_DIR}

declare -A host_hashes=()
declare -A guest_hashes=()

while true; do
  # Test code writes requests on the runner; make each changed file available to Windows.
  while IFS= read -r -d '' file; do
    name=${file##*/}
    hash=$(sha256sum "$file" | awk '{print $1}')
    if [[ ${host_hashes[$name]-} != "$hash" ]]; then
      docker cp "$file" "$container:/shared/$name" >/dev/null
      host_hashes[$name]=$hash
      guest_hashes[$name]=$hash
    fi
  done < <(find "$shared" -mindepth 1 -maxdepth 1 -type f -print0)

  # Windows writes readiness, event summaries and test results; return them to the runner.
  # find emits absolute paths, so reduce each one to a basename before building the
  # container path. Without this, /shared/foo becomes /shared//shared/foo.
  while IFS= read -r -d '' guest_path; do
    name=${guest_path##*/}
    # The guest can consume and remove a one-shot request after find has listed it.
    # A missing file is a normal race, not a reason to terminate the whole synchronizer.
    if ! hash=$(docker exec "$container" sha256sum "/shared/$name" 2>/dev/null | awk '{print $1}') || [[ -z "$hash" ]]; then
      continue
    fi
    if [[ ${guest_hashes[$name]-} != "$hash" ]]; then
      docker cp "$container:/shared/$name" "$shared/$name" >/dev/null
      guest_hashes[$name]=$hash
      host_hashes[$name]=$hash
    fi
  done < <(docker exec "$container" sh -c 'find /shared -mindepth 1 -maxdepth 1 -type f -print0')

  sleep 0.5
done
