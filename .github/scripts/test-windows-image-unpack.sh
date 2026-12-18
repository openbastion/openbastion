#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
image_script="$root/test/integration/testdata/rdp/windows/image.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/bin" "$tmp/archive-root"
printf 'preinstalled-disk-probe\n' > "$tmp/archive-root/probe.txt"
tar -cf "$tmp/disk.tar" -C "$tmp/archive-root" .

cat > "$tmp/bin/docker" <<'DOCKER'
#!/usr/bin/env bash
set -euo pipefail
command=$1
shift
case "$command" in
  pull) exit 0 ;;
  create) echo fake-container ;;
  cp)
    source=$1
    destination=$2
    if [[ "$DOCKER_CP_LAYOUT" == runtime && "$source" == fake-container:/opt/openbastion/disk/. ]] ||
       [[ "$DOCKER_CP_LAYOUT" == legacy && "$source" == fake-container:/disk/. ]]; then
      cp "$FAKE_DISK_PART" "$destination/disk.tar.zst.aa"
      exit 0
    fi
    echo "Could not find the file ${source#fake-container:} in container fake-container" >&2
    exit 1
    ;;
  rm) exit 0 ;;
  image) exit 0 ;;
  *) echo "unexpected docker command: $command" >&2; exit 99 ;;
esac
DOCKER
cat > "$tmp/bin/zstd" <<'ZSTD'
#!/usr/bin/env bash
cat
ZSTD
chmod +x "$tmp/bin/docker" "$tmp/bin/zstd"

for layout in runtime legacy; do
  storage="$tmp/storage-$layout"
  mkdir -p "$storage"
  PATH="$tmp/bin:$PATH" IMAGE_SUDO= DOCKER_CP_LAYOUT="$layout" FAKE_DISK_PART="$tmp/disk.tar" \
    bash "$image_script" unpack \
      'ghcr.io/openbastion/iso-windows/windows-server-2022@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' \
      "$storage"
  if [[ ! -f "$storage/probe.txt" ]] || [[ $(cat "$storage/probe.txt") != 'preinstalled-disk-probe' ]]; then
    echo "FAIL: $layout disk archive was not extracted" >&2
    exit 1
  fi
done

printf 'PASS: runtime-service and legacy disk archive layouts are both unpacked\n'
