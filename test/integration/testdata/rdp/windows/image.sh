#!/usr/bin/env bash
# The Windows base image of the CI (ADR-0173): an installed disk, packed into a container image that
# holds files only (FROM scratch), pushed by openbastion/iso-windows and pulled here by its digest.
#
#   image.sh pack STORAGE OUT     STORAGE (dockur's /storage, Windows shut down) -> OUT/disk.tar.zst.aa, .ab…
#                                 and OUT/Dockerfile; the ISO and dockur's tmp/ are left out
#   image.sh extract PARTS STORAGE   the parts back into STORAGE, sparse files kept sparse
#   image.sh unpack REF STORAGE   docker pull REF (name@sha256:…), then extract its parts
#
# The disk is sparse (40 GB, about 9 used): tar --sparse keeps only what Windows wrote. Parts of
# PART_SIZE (1900 MiB) stay under a registry's layer limit; each is a layer of its own.
set -euo pipefail
mode=${1:?usage: image.sh pack|extract|unpack ...}
sudo=${IMAGE_SUDO-sudo}
part_size=${PART_SIZE:-1900m}

case $mode in
pack)
  storage=${2:?STORAGE}; out=${3:?OUT}
  mkdir -p "$out"
  $sudo tar --sparse --exclude='./*.iso' --exclude='./tmp' -C "$storage" -cf - . | zstd -T0 -6 -q |
    split -b "$part_size" -a 2 - "$out/disk.tar.zst."
  {
    echo 'FROM scratch'
    for part in "$out"/disk.tar.zst.*; do echo "COPY $(basename "$part") /disk/"; done
  } > "$out/Dockerfile"
  ls -l "$out"
  ;;
extract)
  parts=${2:?PARTS}; storage=${3:?STORAGE}
  mkdir -p "$storage"
  # The parts in their order (aa, ab…): the names sort as the stream was cut.
  cat "$parts"/disk.tar.zst.* | zstd -d -q | $sudo tar --sparse -xf - -C "$storage"
  ;;
unpack)
  ref=${2:?REF}; storage=${3:?STORAGE}
  case "$ref" in *@sha256:*) ;; *) echo "image.sh: $ref is not pinned by its digest" >&2; exit 2 ;; esac
  docker pull -q "$ref" >/dev/null
  parts=$(mktemp -d)
  cid=$(docker create "$ref" /none)
  docker cp "$cid:/disk/." "$parts"
  docker rm -f "$cid" >/dev/null
  docker image rm "$ref" >/dev/null 2>&1 || true
  "$0" extract "$parts" "$storage"
  rm -rf "$parts"
  ;;
*) echo "usage: image.sh pack|extract|unpack ..." >&2; exit 2 ;;
esac
