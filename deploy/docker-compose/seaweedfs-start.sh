#!/bin/sh
# SeaweedFS for the Video Recorder (ADR-0187). Its master, volume and filer listen on the loopback
# of this container only: their HTTP and gRPC APIs take no credential, and anything that reached
# them could delete every recording. S3 alone listens on the network, under mTLS and per-identity
# rights. The recordings bucket is made here, by `weed shell` on the loopback, so that no S3
# identity needs the right to make — or delete — a bucket.
set -eu

bucket="${SEAWEEDFS_BUCKET:?SEAWEEDFS_BUCKET is required}"
case "$bucket" in
  *[!a-z0-9-]* | -* | *-)
    echo "seaweedfs-start: SEAWEEDFS_BUCKET must be lowercase letters, digits and inner hyphens" >&2
    exit 1
    ;;
esac
if [ "${#bucket}" -lt 3 ] || [ "${#bucket}" -gt 63 ]; then
  echo "seaweedfs-start: SEAWEEDFS_BUCKET must be 3 to 63 characters" >&2
  exit 1
fi

weed "$@" &
pid=$!
trap 'kill -TERM "$pid" 2>/dev/null; wait "$pid"; exit $?' TERM INT

# The master takes a few seconds to elect itself: the bucket is made once it answers, at most
# two minutes. A bucket that exists is fine; anything else stops the container.
tries=0
while :; do
  if ! kill -0 "$pid" 2>/dev/null; then
    wait "$pid" || exit $?
    exit 1
  fi
  out=$(printf 's3.bucket.create -name %s\n' "$bucket" | weed shell -master=127.0.0.1:9333 2>&1 || true)
  case "$out" in
    *"created bucket $bucket"* | *"bucket $bucket already exists"*) break ;;
  esac
  tries=$((tries + 1))
  if [ "$tries" -ge 120 ]; then
    echo "seaweedfs-start: the bucket $bucket could not be made: $out" >&2
    kill -TERM "$pid" 2>/dev/null
    wait "$pid" || true
    exit 1
  fi
  sleep 1
done
echo "seaweedfs-start: bucket $bucket ready"
wait "$pid"
