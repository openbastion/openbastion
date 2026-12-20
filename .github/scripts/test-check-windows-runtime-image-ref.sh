#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
checker="$root/.github/scripts/check-windows-runtime-image-ref.sh"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
git init -q
git config user.name test
git config user.email test@example.invalid
mkdir -p test/integration/testdata/rdp/windows/oem
printf 'prepare-v1\n' > test/integration/testdata/rdp/windows/prepare.sh
printf 'run-setup-v1\n' > test/integration/testdata/rdp/windows/oem/run-setup.ps1
printf 'rdp-setup-v1\n' > test/integration/testdata/rdp/windows/oem/rdp-setup.ps1
printf 'session-helper-v1\n' > test/integration/testdata/rdp/windows/oem/rdp-session-utils.ps1
printf 'install-v1\n' > test/integration/testdata/rdp/windows/oem/install.bat
printf 'video-v1\n' > test/integration/testdata/rdp/windows/oem/rdp-video.ps1
printf 'video-v1\n' > test/integration/testdata/rdp/windows/oem/rdp-video.vbs
git add . && git commit -qm source
source_sha=$(git rev-parse HEAD)
printf 'documentation-only change\n' > README.md
git add README.md && git commit -qm docs
checkout_sha=$(git rev-parse HEAD)
image='ghcr.io/openbastion/iso-windows/windows-server-2022@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'
printf '2022 %s %s\n' "$image" "$source_sha" > runtime-image.ref
bash "$checker" runtime-image.ref "$image" "$checkout_sha"

# A source ref cannot silently survive an OEM script change.
printf 'run-setup-v2\n' > test/integration/testdata/rdp/windows/oem/run-setup.ps1
git add . && git commit -qm 'change bootstrap'
changed_sha=$(git rev-parse HEAD)
if bash "$checker" runtime-image.ref "$image" "$changed_sha" >/dev/null 2>&1; then
  echo 'FAIL: stale runtime image was accepted after a bootstrap change' >&2
  exit 1
fi
if bash "$checker" runtime-image.ref "${image%a}" "$checkout_sha" >/dev/null 2>&1; then
  echo 'FAIL: mismatched image digest was accepted' >&2
  exit 1
fi
printf '2022 %s %s\n' "$image" "$source_sha" >> runtime-image.ref
if bash "$checker" runtime-image.ref "$image" "$checkout_sha" >/dev/null 2>&1; then
  echo 'FAIL: multiple runtime image records were accepted' >&2
  exit 1
fi
printf 'PASS: stale, mismatched and ambiguous Windows runtime images are rejected\n'
