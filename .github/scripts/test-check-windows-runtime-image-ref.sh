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
printf 'kerberos-dc-v1\n' > test/integration/testdata/rdp/windows/oem/kerberos-dc.ps1
printf 'kerberos-ready-v1\n' > test/integration/testdata/rdp/windows/oem/kerberos-ready.ps1
printf 'kerberos-clone-v1\n' > test/integration/testdata/rdp/windows/oem/kerberos-clone-setup.ps1
printf 'rdsh-setup-v1\n' > test/integration/testdata/rdp/windows/oem/rdsh-setup.ps1
printf 'rdsh-ready-v1\n' > test/integration/testdata/rdp/windows/oem/rdsh-ready.ps1
printf 'rdsh-compose-v1\n' > test/integration/testdata/rdp/windows/docker-compose.rdsh.yml
git add . && git commit -qm source
source_sha=$(git rev-parse HEAD)
printf 'documentation-only change\n' > README.md
git add README.md && git commit -qm docs
image='ghcr.io/openbastion/iso-windows/windows-server-2022@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'
image_fr='ghcr.io/openbastion/iso-windows/windows-server-2022@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb'
image_kerberos='ghcr.io/openbastion/iso-windows/windows-server-2022@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc'
image_rdsh='ghcr.io/openbastion/iso-windows/windows-server-2022@sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee'
printf '2022 en-US %s %s\n2022 fr-FR %s %s\n2022 kerberos %s %s\n2022 rdsh %s %s\n' "$image" "$source_sha" "$image_fr" "$source_sha" "$image_kerberos" "$source_sha" "$image_rdsh" "$source_sha" > runtime-image.ref
git add runtime-image.ref && git commit -qm refs
checkout_sha=$(git rev-parse HEAD)
bash "$checker" runtime-image.ref "$image" en-US "$checkout_sha"
bash "$checker" runtime-image.ref "$image_fr" fr-FR "$checkout_sha"
bash "$checker" runtime-image.ref "$image_kerberos" kerberos "$checkout_sha"
bash "$checker" runtime-image.ref "$image_rdsh" rdsh "$checkout_sha"
image_kerberos_2019='ghcr.io/openbastion/iso-windows/windows-server-2019@sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd'
image_rdsh_2019='ghcr.io/openbastion/iso-windows/windows-server-2019@sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff'
if bash "$checker" runtime-image.ref "$image_kerberos_2019" kerberos "$checkout_sha" >/dev/null 2>&1; then
  echo 'FAIL: a Server 2019 Kerberos profile was accepted' >&2
  exit 1
fi
if bash "$checker" runtime-image.ref "$image_rdsh_2019" rdsh "$checkout_sha" >/dev/null 2>&1; then
  echo 'FAIL: a Server 2019 RDSH profile was accepted' >&2
  exit 1
fi

# A source ref cannot silently survive an OEM script change.
printf 'run-setup-v2\n' > test/integration/testdata/rdp/windows/oem/run-setup.ps1
git add . && git commit -qm 'change bootstrap'
changed_sha=$(git rev-parse HEAD)
if bash "$checker" runtime-image.ref "$image" en-US "$changed_sha" >/dev/null 2>&1; then
  echo 'FAIL: stale runtime image was accepted after a bootstrap change' >&2
  exit 1
fi
git checkout -q "$checkout_sha"
printf 'kerberos-clone-v2\n' > test/integration/testdata/rdp/windows/oem/kerberos-clone-setup.ps1
git add . && git commit -qm 'change Kerberos bootstrap'
changed_kerberos_sha=$(git rev-parse HEAD)
if bash "$checker" runtime-image.ref "$image_kerberos" kerberos "$changed_kerberos_sha" >/dev/null 2>&1; then
  echo 'FAIL: stale Kerberos image was accepted after a role-specific bootstrap change' >&2
  exit 1
fi
bash "$checker" runtime-image.ref "$image" en-US "$changed_kerberos_sha"
git checkout -q "$checkout_sha"
printf 'rdsh-ready-v2\n' > test/integration/testdata/rdp/windows/oem/rdsh-ready.ps1
git add . && git commit -qm 'change RDSH bootstrap'
changed_rdsh_sha=$(git rev-parse HEAD)
if bash "$checker" runtime-image.ref "$image_rdsh" rdsh "$changed_rdsh_sha" >/dev/null 2>&1; then
  echo 'FAIL: stale RDSH image was accepted after a role-specific bootstrap change' >&2
  exit 1
fi
if bash "$checker" runtime-image.ref "${image%a}" en-US "$checkout_sha" >/dev/null 2>&1; then
  echo 'FAIL: mismatched image digest was accepted' >&2
  exit 1
fi
printf '2022 en-US %s %s\n' "$image" "$source_sha" >> runtime-image.ref
if bash "$checker" runtime-image.ref "$image" en-US "$checkout_sha" >/dev/null 2>&1; then
  echo 'FAIL: duplicate runtime image profile records were accepted' >&2
  exit 1
fi
printf 'PASS: stale, mismatched and ambiguous Windows runtime images are rejected\n'
