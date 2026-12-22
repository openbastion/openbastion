#!/usr/bin/env bash
# Ensure a pinned Windows runtime image was built from exactly the OEM bootstrap scripts
# currently under test. Image digests are immutable; the source commit is the provenance link.
set -euo pipefail

if [[ $# -ne 4 ]]; then
  echo "usage: $0 <runtime-image.ref> <expected-image-ref> <keyboard-profile> <checkout-sha>" >&2
  exit 2
fi
ref_file=$1
expected_image=$2
expected_profile=$3
checkout_sha=$4

if [[ ! -f $ref_file ]]; then
  echo "::error::runtime image reference file is missing: $ref_file" >&2
  exit 1
fi
matches=$(awk -v expected="$expected_image" -v profile="$expected_profile" '!/^#/ && NF && $2 == profile && $3 == expected { print }' "$ref_file")
match_count=$(printf '%s\n' "$matches" | awk 'NF { count++ } END { print count+0 }')
if [[ $match_count -ne 1 ]]; then
  echo "::error::runtime-image.ref must contain exactly one record for expected image $expected_image" >&2
  exit 1
fi
if [[ ! $expected_image =~ ^ghcr\.io/openbastion/iso-windows/windows-server-(2019|2022)@sha256:[0-9a-f]{64}$ ]]; then
  echo "::error::expected Windows Server 2019/2022 image must be pinned by a full sha256 digest" >&2
  exit 1
fi
expected_version=${BASH_REMATCH[1]}
if [[ ! $expected_profile =~ ^(en-US|fr-FR|kerberos|rdsh)$ ]]; then
  echo "::error::unsupported Windows runtime profile: $expected_profile" >&2
  exit 1
fi
if [[ ( $expected_profile == kerberos || $expected_profile == rdsh ) && $expected_version != 2022 ]]; then
  echo "::error::the $expected_profile runtime profile is supported only on Windows Server 2022" >&2
  exit 1
fi
read -r version profile image source_sha extra <<< "$matches"
if [[ ${version:-} != "$expected_version" || ${profile:-} != "$expected_profile" || ${image:-} != "$expected_image" || ! ${source_sha:-} =~ ^[0-9a-f]{40}$ || -n ${extra:-} ]]; then
  echo "::error::runtime-image.ref record must contain: $expected_version $expected_profile <matching immutable image ref> <full source commit SHA>" >&2
  exit 1
fi
if ! git cat-file -e "$source_sha^{commit}" 2>/dev/null; then
  echo "::error::Windows runtime image source commit is unavailable: $source_sha (fetch full history)" >&2
  exit 1
fi
if ! git cat-file -e "$checkout_sha^{commit}" 2>/dev/null; then
  echo "::error::current checkout commit is unavailable: $checkout_sha" >&2
  exit 1
fi
if ! git merge-base --is-ancestor "$source_sha" "$checkout_sha"; then
  echo "::error::Windows runtime image source $source_sha is not an ancestor of checkout $checkout_sha" >&2
  exit 1
fi

paths=(
  test/integration/testdata/rdp/windows/prepare.sh
  test/integration/testdata/rdp/windows/oem/install.bat
  test/integration/testdata/rdp/windows/oem/rdp-setup.ps1
  test/integration/testdata/rdp/windows/oem/rdp-session-utils.ps1
  test/integration/testdata/rdp/windows/oem/run-setup.ps1
  test/integration/testdata/rdp/windows/oem/rdp-video.ps1
  test/integration/testdata/rdp/windows/oem/rdp-video.vbs
)
if [[ $expected_profile == kerberos ]]; then
  paths+=(
    test/integration/testdata/rdp/windows/oem/kerberos-dc.ps1
    test/integration/testdata/rdp/windows/oem/kerberos-ready.ps1
    test/integration/testdata/rdp/windows/oem/kerberos-clone-setup.ps1
  )
fi
if [[ $expected_profile == rdsh ]]; then
  paths+=(
    test/integration/testdata/rdp/windows/oem/rdsh-setup.ps1
    test/integration/testdata/rdp/windows/oem/rdsh-ready.ps1
    test/integration/testdata/rdp/windows/docker-compose.rdsh.yml
  )
fi
if ! git diff --quiet "$source_sha" "$checkout_sha" -- "${paths[@]}"; then
  echo "::error::Windows runtime image is stale: OEM bootstrap files changed after image source $source_sha; rebuild and repin the digest" >&2
  git diff --stat "$source_sha" "$checkout_sha" -- "${paths[@]}" >&2 || true
  exit 1
fi
printf 'PASS: Windows Server %s (%s) runtime image %s matches OEM bootstrap source %s\n' "$version" "$profile" "$image" "$source_sha"
