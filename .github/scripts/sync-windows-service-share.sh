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
    # One-shot results can be consumed by the host test process after find listed them.
    # A missing file at hash time is therefore a normal race, not a fatal sync error.
    if ! hash=$(sha256sum "$file" 2>/dev/null | awk '{print $1}') || [[ -z "$hash" ]]; then
      if [[ ! -e "$file" ]]; then
        unset 'host_hashes[$name]' 'guest_hashes[$name]'
        continue
      fi
      echo "sync: failed to hash host file $file" >&2
      exit 1
    fi
    if [[ ${host_hashes[$name]-} != "$hash" ]]; then
      if ! docker cp "$file" "$container:/shared/$name" >/dev/null 2>&1; then
        if [[ ! -e "$file" ]]; then
          echo "sync: host consumed $file while it was being copied; skipping stale snapshot" >&2
          unset 'host_hashes[$name]' 'guest_hashes[$name]'
          continue
        fi
        echo "sync: failed to copy host file $file to /shared/$name" >&2
        exit 1
      fi
      host_hashes[$name]=$hash
      guest_hashes[$name]=$hash
    fi
  done < <(find "$shared" -mindepth 1 -maxdepth 1 -type f -print0)

  # logoff-request is a one-shot message: Windows removes it after consuming it. Retire
  # the runner's copy only after we have observed that the guest received it and then
  # removed it. This clears both hash caches, allowing a later request with identical
  # bytes to be transferred as a new message instead of being mistaken for the old one.
  if [[ -n ${guest_hashes[logoff-request]-} ]]; then
    guest_has_request=true
    if docker exec "$container" test -f /shared/logoff-request 2>/dev/null; then
      guest_has_request=true
    else
      probe_status=$?
      # Exit 1 is `test -f` reporting a consumed request. Docker/daemon errors (125+)
      # are not evidence of consumption; retain the host request and retry next pass.
      [[ $probe_status -eq 1 ]] && guest_has_request=false
    fi
    if [[ $guest_has_request == false ]]; then
      sent_hash=${guest_hashes[logoff-request]}
      if [[ -f "$shared/logoff-request" ]] &&
          [[ $(sha256sum "$shared/logoff-request" | awk '{print $1}') == "$sent_hash" ]]; then
        rm -f "$shared/logoff-request"
      fi
      unset 'host_hashes[logoff-request]' 'guest_hashes[logoff-request]'
    fi
  fi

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
      if ! docker cp "$container:/shared/$name" "$shared/$name" >/dev/null 2>&1; then
        # A one-shot guest request can disappear after sha256sum but before docker cp. Confirm
        # that exact race rather than letting a consumed file kill the long-lived synchronizer.
        set +e
        docker exec "$container" test -f "/shared/$name" 2>/dev/null
        probe_status=$?
        set -e
        if [[ $probe_status -eq 1 ]]; then
          echo "sync: guest consumed /shared/$name while it was being copied; skipping stale snapshot" >&2
          if [[ $name == logoff-request ]]; then
            sent_hash=${guest_hashes[$name]-}
            if [[ -n $sent_hash && -f "$shared/$name" ]] &&
                [[ $(sha256sum "$shared/$name" | awk '{print $1}') == "$sent_hash" ]]; then
              rm -f "$shared/$name"
            fi
            unset 'host_hashes[$name]'
          fi
          unset 'guest_hashes[$name]'
          continue
        fi
        echo "sync: failed to copy /shared/$name (follow-up existence check exited $probe_status)" >&2
        exit 1
      fi
      guest_hashes[$name]=$hash
      host_hashes[$name]=$hash
    fi
  done < <(docker exec "$container" sh -c 'find /shared -mindepth 1 -maxdepth 1 -type f -print0')

  sleep 0.5
done
