#!/usr/bin/env bash
# The Windows installation media, kept between CI runs (ADR-0171). dockur/windows downloads 5 GB
# from Microsoft at each start unless STORAGE/<file> is already there (src/install.sh, hasImage):
# this script puts a cached copy there, and takes the downloaded one back after the run — each time
# only if its SHA-256 and size are those pinned in iso.sha256.
#
#   iso.sh key VERSION           the cache key, or nothing if VERSION is not kept (GITHUB_OUTPUT: key=)
#   iso.sh place DIR VERSION     CACHE/<file> -> DIR/storage/<file>, if it is the pinned one
#   iso.sh keep DIR VERSION      DIR/storage/<file> -> CACHE/<file>, if it is the pinned one (GITHUB_OUTPUT: kept=)
#
# CACHE is $ISO_CACHE (default $RUNNER_TEMP/windows-iso). Never fails the job: a missing or wrong
# file means one more download, as before.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
mode=${1:?usage: iso.sh key|place|keep [DIR] VERSION}
cache=${ISO_CACHE:-${RUNNER_TEMP:-/tmp}/windows-iso}
out=${GITHUB_OUTPUT:-/dev/null}
# dockur writes the storage as root. ISO_SUDO and ISO_PINS are for this script's own test.
sudo=${ISO_SUDO-sudo}
pins=${ISO_PINS:-$here/iso.sha256}

pinned() { awk -v v="$1" '!/^#/ && $3 == v {print $1, $2, $4}' "$pins"; }

# matches FILE SHA SIZE: the file is exactly the pinned one.
matches() {
  local size
  size=$($sudo stat -c %s -- "$1" 2>/dev/null) || return 1
  [ "$size" = "$3" ] || { echo "$1: $size bytes, pinned $3"; return 1; }
  [ "$($sudo sha256sum -- "$1" | cut -d' ' -f1)" = "$2" ] || { echo "$1: SHA-256 is not the pinned one"; return 1; }
}

case $mode in
key)
  version=${2:?VERSION}
  read -r sum _ _ < <(pinned "$version") || true
  key=${sum:+windows-iso-$version-${sum:0:16}}
  echo "key=$key" >> "$out"
  echo "${key:-Windows $version is not kept}"
  ;;
place)
  dir=${2:?DIR}; version=${3:?VERSION}
  read -r sum size file < <(pinned "$version") || { echo "Windows $version is not kept"; exit 0; }
  if [ ! -f "$cache/$file" ]; then echo "no cached $file: dockur downloads it"; exit 0; fi
  if ! matches "$cache/$file" "$sum" "$size"; then
    echo "::warning::the cached $file is not the pinned one: not used, dockur downloads it"
    rm -f -- "$cache/$file"
    exit 0
  fi
  $sudo mv -f -- "$cache/$file" "$dir/storage/$file"
  echo "placed the cached $file ($size bytes, SHA-256 pinned)"
  ;;
keep)
  dir=${2:?DIR}; version=${3:?VERSION}
  echo "kept=false" >> "$out"
  read -r sum size file < <(pinned "$version") || { echo "Windows $version is not kept"; exit 0; }
  if ! $sudo test -f "$dir/storage/$file"; then echo "no $file in the storage: nothing to keep"; exit 0; fi
  if ! matches "$dir/storage/$file" "$sum" "$size"; then
    echo "::warning::the downloaded $file is not the pinned one (iso.sha256): not kept"
    exit 0
  fi
  mkdir -p "$cache"
  $sudo mv -f -- "$dir/storage/$file" "$cache/$file"
  $sudo chown "$(id -u):$(id -g)" "$cache/$file"
  echo "kept=true" >> "$out"
  echo "kept $file ($size bytes, SHA-256 pinned)"
  ;;
*) echo "usage: iso.sh key|place|keep [DIR] VERSION" >&2; exit 2 ;;
esac
