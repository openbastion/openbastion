#!/usr/bin/env bash
set -Eeuo pipefail

: "${WINDOWS_VM_OPERATION:?operation is required}"
: "${WINDOWS_VM_DIR:?dir is required}"
: "${GITHUB_WORKSPACE:?GITHUB_WORKSPACE is required}"
: "${RUNNER_TEMP:?RUNNER_TEMP is required}"

windows_dir="$GITHUB_WORKSPACE/test/integration/testdata/rdp/windows"
# docker-compose.yml and prepare.sh deliberately share this stable per-job container name.
container=openbastion-rdp-windows
compose_file="$windows_dir/docker-compose.yml"
compose_env="$WINDOWS_VM_DIR/compose.env"
test_env="$WINDOWS_VM_DIR/test.env"
clone_rc="$RUNNER_TEMP/windows-vm-clone.rc"
clone_log="$RUNNER_TEMP/windows-vm-clone.log"

compose() {
  local args=(--env-file "$compose_env" -f "$compose_file")
  if [[ -n ${WINDOWS_VM_OVERLAY:-} ]]; then
    args+=(-f "$GITHUB_WORKSPACE/$WINDOWS_VM_OVERLAY")
  fi
  docker compose "${args[@]}" "$@"
}

emit_outputs() {
  if [[ -n ${GITHUB_OUTPUT:-} ]]; then
    {
      printf 'compose_env=%s\n' "$compose_env"
      printf 'test_env=%s\n' "$test_env"
      printf 'container=%s\n' "$container"
      [[ ${WINDOWS_VM_IMAGE:-} == clone ]] && printf 'clone=true\n' || printf 'clone=false\n'
    } >> "$GITHUB_OUTPUT"
  fi
}

require_prepared() {
  [[ -s "$compose_env" && -s "$test_env" ]] || {
    echo "::error::Windows VM is not prepared; run operation=prepare first"; exit 1;
  }
}

case "$WINDOWS_VM_OPERATION" in
  prepare)
    [[ -e /dev/kvm ]] || { echo '::error::this runner has no /dev/kvm: dockur/windows cannot run here'; exit 1; }
    ls -l /dev/kvm
    sudo rm -rf /usr/share/dotnet /usr/local/lib/android /opt/ghc /usr/local/.ghcup /opt/hostedtoolcache/CodeQL
    df -h / "$RUNNER_TEMP"
    case "${WINDOWS_VM_IMAGE:-}" in
      '' ) ;;
      clone)
        expected_prefix="ghcr.io/openbastion/iso-windows/windows-server-${WINDOWS_VM_VERSION:-2022}@sha256:"
        digest=${WINDOWS_VM_REF#*@sha256:}
        [[ $WINDOWS_VM_REF == "$expected_prefix"* && $digest =~ ^[0-9a-f]{64}$ ]] || {
          echo "::error::clone requires the matching OpenBastion Windows Server ${WINDOWS_VM_VERSION:-2022} GHCR image pinned by sha256 digest"; exit 2;
        }
        ;;
      *) echo "::error::unsupported Windows VM image mode: $WINDOWS_VM_IMAGE"; exit 2 ;;
    esac
    mkdir -p "$WINDOWS_VM_DIR" "$RUNNER_TEMP"
    rm -f "$clone_rc" "$clone_log"
    WINDOWS_IMAGE=${WINDOWS_VM_IMAGE:-} bash "$windows_dir/prepare.sh" \
      "$WINDOWS_VM_DIR" "${WINDOWS_VM_DEPTH:-16}" "${WINDOWS_VM_SESSION:-none}" \
      "${WINDOWS_VM_KEYBOARD:-en-US}" "${WINDOWS_VM_VERSION:-2022}" "${WINDOWS_VM_DOMAIN:-none}"
    emit_outputs
    ;;

  start)
    require_prepared
    if [[ ${WINDOWS_VM_IMAGE:-} == clone ]]; then
      [[ -n ${GHCR_USERNAME:-} && -n ${GHCR_TOKEN:-} ]] || {
        echo '::error::clone requires GHCR_USERNAME and a job-scoped GHCR_TOKEN'; exit 2;
      }
      printf '%s' "$GHCR_TOKEN" | docker login ghcr.io -u "$GHCR_USERNAME" --password-stdin
      if [[ ${WINDOWS_VM_BACKGROUND:-false} == true ]]; then
        (
          set +e
          started=$(date +%s)
          if bash "$windows_dir/image.sh" unpack "$WINDOWS_VM_REF" "$WINDOWS_VM_DIR/storage"; then
            echo "Windows disk unpacked in $(( $(date +%s) - started )) seconds"
            sudo du -sh "$WINDOWS_VM_DIR/storage"
            compose up -d
            rc=$?
          else
            # Preserve the registry-side diagnosis used by the former workflow: distinguish a
            # package permission failure from a missing immutable manifest without exposing tokens.
            repo=${WINDOWS_VM_REF#ghcr.io/}; repo=${repo%@*}
            bearer=$(curl -s -u "$GHCR_USERNAME:$GHCR_TOKEN" \
              "https://ghcr.io/token?service=ghcr.io&scope=repository:$repo:pull" | jq -r '.token // empty')
            [[ -z $bearer ]] || echo "::add-mask::$bearer"
            for path in "manifests/${WINDOWS_VM_REF#*@}" tags/list; do
              code=$(curl -s -o "$RUNNER_TEMP/registry.json" -w '%{http_code}' \
                -H "Authorization: Bearer $bearer" \
                -H 'Accept: application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json' \
                "https://ghcr.io/v2/$repo/$path")
              echo "registry, $path: HTTP $code $(jq -c '.errors // .tags // .mediaType' "$RUNNER_TEMP/registry.json" 2>/dev/null | head -c 400)"
            done
            rc=1
          fi
          printf '%s\n' "$rc" > "$clone_rc"
          exit "$rc"
        ) > "$clone_log" 2>&1 &
        echo "Started digest-pinned Windows disk unpack and VM startup in background (pid $!)"
      else
        bash "$windows_dir/image.sh" unpack "$WINDOWS_VM_REF" "$WINDOWS_VM_DIR/storage"
        compose up -d
      fi
    else
      compose up -d
    fi
    ;;

  wait-start)
    if [[ ${WINDOWS_VM_IMAGE:-} == clone && ${WINDOWS_VM_BACKGROUND:-false} == true ]]; then
      timeout_minutes=${WINDOWS_VM_TIMEOUT_MINUTES:-20}
      [[ $timeout_minutes =~ ^[1-9][0-9]*$ ]] || { echo '::error::timeout-minutes must be a positive integer'; exit 2; }
      started=$(date +%s)
      deadline=$((SECONDS + timeout_minutes * 60))
      while [[ ! -f "$clone_rc" ]]; do
        if (( SECONDS >= deadline )); then echo '::error::timed out waiting for background Windows image startup'; tail -n 100 "$clone_log" 2>/dev/null || true; exit 1; fi
        sleep 5
      done
      echo "waited $(( $(date +%s) - started )) seconds after the build for clone startup"
      cat "$clone_log" 2>/dev/null || true
      rc=$(cat "$clone_rc")
      [[ $rc == 0 ]] || { echo "::error::background Windows startup failed (exit $rc)"; exit "$rc"; }
    fi
    ;;

  wait-ready)
    require_prepared
    timeout_minutes=${WINDOWS_VM_TIMEOUT_MINUTES:-20}
    [[ $timeout_minutes =~ ^[1-9][0-9]*$ ]] || { echo '::error::timeout-minutes must be a positive integer'; exit 2; }
    if [[ ${WINDOWS_VM_IMAGE:-} == clone && ${WINDOWS_VM_BACKGROUND:-false} == true ]]; then
      deadline=$((SECONDS + timeout_minutes * 60))
      while [[ ! -f "$clone_rc" ]]; do
        if (( SECONDS >= deadline )); then echo '::error::background Windows startup did not complete'; tail -n 100 "$clone_log" 2>/dev/null || true; exit 1; fi
        sleep 5
      done
      rc=$(cat "$clone_rc")
      if [[ $rc != 0 ]]; then
        echo "::error::background Windows startup failed (exit $rc)"
        cat "$clone_log" 2>/dev/null || true
        exit "$rc"
      fi
    fi
    docker inspect -f '{{.State.Status}}' "$container" | grep -qx running || {
      echo "::error::Windows runtime container $container is not running"; docker logs --tail 80 "$container" 2>&1 || true; exit 1;
    }
    if [[ ${WINDOWS_VM_IMAGE:-} == clone ]]; then
      shared="$WINDOWS_VM_DIR/shared"
      deadline=$((SECONDS + timeout_minutes * 60))
      while [[ ! -s "$shared/rdp-ready.txt" ]]; do
        if (( SECONDS >= deadline )); then
          echo '::error::the cloned Windows guest did not publish rdp-ready.txt before timeout'
          for file in run-setup.log guest-pulse.txt export-status.txt; do
            [[ -s "$shared/$file" ]] && { echo "--- $file ---"; tail -n 80 "$shared/$file"; }
          done
          exit 1
        fi
        sleep 10
      done
      echo 'Windows guest readiness marker:'
      cat "$shared/rdp-ready.txt"
      echo 'Waiting 180 seconds for the startup console logoff to settle.'
      sleep 180
      left=$(sudo ls -A "$shared/run" 2>/dev/null | tr '\n' ' ' || true)
      [[ -z $left ]] || { echo "::error::run secrets remain on the guest share: $left"; exit 1; }
    else
      echo 'Runtime container is running. Guest readiness (pinned RDP certificate and post-restart marker) remains verified by the existing Go Windows readiness tests.'
    fi
    ;;

  healthcheck)
    require_prepared
    state=$(docker inspect -f '{{.State.Status}}' "$container" 2>&1) || {
      echo "::error::cannot inspect Windows runtime container $container: $state"; exit 1;
    }
    [[ $state == running ]] || { echo "::error::Windows runtime container is $state"; exit 1; }
    # This is deliberately a transport-level smoke check only. The Go tests validate the pinned
    # certificate, guest readiness markers, CredSSP and the actual RDP protocol journey.
    timeout 10 bash -c 'exec 3<>/dev/tcp/127.0.0.1/3389' || {
      echo '::error::Windows RDP TCP listener is not accepting connections'; docker logs --tail 80 "$container" 2>&1 || true; exit 1;
    }
    echo 'Windows container and RDP TCP listener are available; protocol readiness is tested by Go.'
    ;;

  collect-logs)
    mkdir -p "$WINDOWS_VM_DIR/dump"
    # Each diagnostic is best effort so a failed capture never suppresses the others.
    docker logs --timestamps --tail 500 "$container" > "$WINDOWS_VM_DIR/dump/container.log" 2>&1 || true
    tail -n 200 "$WINDOWS_VM_DIR/dump/container.log" 2>/dev/null || true
    docker exec "$container" bash -c 'tr "\0" " " < /proc/$(pgrep -f qemu-system | head -1)/cmdline | grep -oE -- "-(monitor|qmp|chardev|vnc) [^ ]+"' \
      > "$WINDOWS_VM_DIR/dump/qemu-command.txt" 2>&1 || true
    cat "$WINDOWS_VM_DIR/dump/qemu-command.txt" 2>/dev/null || true
    shared="$WINDOWS_VM_DIR/shared"
    events="$WINDOWS_VM_DIR/dump/events"
    mkdir -p "$events"
    if [[ -d $shared ]]; then
      wait_seconds=${WINDOWS_VM_EXPORT_WAIT_SECONDS:-45}
      if [[ $wait_seconds =~ ^[0-9]+$ ]]; then
        before=$(stat -c %Y "$shared/export-status.txt" 2>/dev/null || echo 0)
        for ((i = 0; i < wait_seconds; i++)); do
          current=$(stat -c %Y "$shared/export-status.txt" 2>/dev/null || echo 0)
          (( current > before )) && break
          sleep 1
        done
      fi
      find "$shared" -mindepth 1 -maxdepth 1 ! -name run -exec cp -a -t "$events" -- {} + 2>/dev/null || true
    fi
    if [[ -n ${WINDOWS_VM_GUEST_STATE:-} ]]; then
      script="$GITHUB_WORKSPACE/$WINDOWS_VM_GUEST_STATE"
      if [[ -f $script ]]; then
        export RDP_WINDOWS_CONTAINER="$container"
        export RDP_WINDOWS_SHARED="$WINDOWS_VM_DIR/shared"
        report=$(bash "$script" "$WINDOWS_VM_DIR/dump" guest-screen 2>&1) || true
        [[ -n $report ]] && cat "$report" 2>/dev/null || true
      fi
    fi
    echo "Windows VM diagnostics staged in $WINDOWS_VM_DIR/dump"
    ;;

  stop)
    if [[ -s "$compose_env" ]]; then
      compose down -v || true
    else
      docker rm -f "$container" >/dev/null 2>&1 || true
    fi
    # Never leave credentials or private CA material in the runner workspace after collection.
    rm -f "$WINDOWS_VM_DIR/operator-auth" "$WINDOWS_VM_DIR/kerberos-auth" \
      "$WINDOWS_VM_DIR/ca.key" "$WINDOWS_VM_DIR/rdp.key" "$WINDOWS_VM_DIR/rdp.csr" \
      "$WINDOWS_VM_DIR/rdp.ext" "$WINDOWS_VM_DIR/oem/rdp.pfx" \
      "$WINDOWS_VM_DIR/oem/rdp.pfx.pass" "$WINDOWS_VM_DIR/oem/kerberos.pass" \
      "$WINDOWS_VM_DIR/shared/run/rdp.pfx" "$WINDOWS_VM_DIR/shared/run/rdp.pfx.pass" \
      "$WINDOWS_VM_DIR/shared/run/operator-password" "$WINDOWS_VM_DIR/shared/run/color-depth" \
      "$compose_env" "$test_env"
    rm -rf "$WINDOWS_VM_DIR/shared/run"
    rm -f "$clone_rc" "$clone_log"
    ;;

  *) echo "::error::unknown Windows VM operation: $WINDOWS_VM_OPERATION"; exit 2 ;;
esac
