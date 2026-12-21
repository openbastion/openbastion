#!/bin/sh
# Creates or upgrades supplemental recording credentials without changing the base .env:
#   deploy/docker-compose/init-recording.sh [base-env] [recording-env]
set -eu
script_dir=$(dirname "$0")
base_env="${1:-$script_dir/.env}"
out="${2:-$script_dir/.env.recording}"
keys="PG_PASSWORD_VIDEO_RECORDER VIDEO_RECORDER_S3_ACCESS_KEY VIDEO_RECORDER_S3_SECRET_KEY RECORDING_PROVISIONER_S3_ACCESS_KEY RECORDING_PROVISIONER_S3_SECRET_KEY"

if [ ! -f "$base_env" ]; then
  echo "init-recording.sh: $base_env does not exist — run init.sh first" >&2
  exit 1
fi
if [ "$base_env" = "$out" ]; then
  echo "init-recording.sh: base and supplemental environment files must differ" >&2
  exit 1
fi
if [ -L "$out" ]; then
  echo "init-recording.sh: refusing to replace a symlink: $out" >&2
  exit 1
fi

count_key() {
  key=$1
  file=$2
  [ -f "$file" ] || { echo 0; return; }
  awk -F= -v key="$key" '$1 == key { count++ } END { print count + 0 }' "$file"
}
hex32() { od -An -N32 -tx1 /dev/urandom | tr -d ' \n'; }

missing=""
for key in $keys; do
  base_count=$(count_key "$key" "$base_env")
  out_count=$(count_key "$key" "$out")
  if [ "$base_count" -gt 1 ] || [ "$out_count" -gt 1 ] || [ $((base_count + out_count)) -gt 1 ]; then
    echo "init-recording.sh: duplicate $key across $base_env and $out; refusing to guess" >&2
    exit 1
  fi
  if [ $((base_count + out_count)) -eq 0 ]; then
    missing="$missing $key"
  fi
done

if [ -z "$missing" ]; then
  echo "init-recording.sh: recording and WORM provisioning credentials already exist; no file changed"
  exit 0
fi

umask 077
tmp=$(mktemp "${out}.tmp.XXXXXX")
trap 'rm -f "$tmp"' EXIT HUP INT TERM
if [ -f "$out" ]; then
  cat "$out" > "$tmp"
  [ ! -s "$tmp" ] || [ "$(tail -c 1 "$tmp" | wc -l)" -eq 1 ] || printf '\n' >> "$tmp"
else
  : > "$tmp"
fi
for key in $missing; do
  case "$key" in
    PG_PASSWORD_VIDEO_RECORDER|VIDEO_RECORDER_S3_ACCESS_KEY|VIDEO_RECORDER_S3_SECRET_KEY|RECORDING_PROVISIONER_S3_ACCESS_KEY|RECORDING_PROVISIONER_S3_SECRET_KEY)
      printf '%s=%s\n' "$key" "$(hex32)" >> "$tmp"
      ;;
  esac
done
chmod 600 "$tmp"
mv -f "$tmp" "$out"
trap - EXIT HUP INT TERM
echo "init-recording.sh: missing recording credentials added to $out (mode 0600); existing values and the base file were preserved"
