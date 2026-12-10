#!/bin/sh
set -eu

: "${VIDEO_RECORDER_S3_ACCESS_KEY:?VIDEO_RECORDER_S3_ACCESS_KEY is required}"
: "${VIDEO_RECORDER_S3_SECRET_KEY:?VIDEO_RECORDER_S3_SECRET_KEY is required}"
bucket="${SEAWEEDFS_BUCKET:?SEAWEEDFS_BUCKET is required}"
case "$bucket" in
  *[!a-z0-9-]* | -* | *-)
    echo "seaweedfs-config: SEAWEEDFS_BUCKET must be lowercase letters, digits and inner hyphens" >&2
    exit 1
    ;;
esac

case "$VIDEO_RECORDER_S3_ACCESS_KEY$VIDEO_RECORDER_S3_SECRET_KEY" in
  *[!0-9a-f]*)
    echo "seaweedfs-config: S3 credentials must contain only lowercase hexadecimal characters" >&2
    exit 1
    ;;
esac
if [ "${#VIDEO_RECORDER_S3_ACCESS_KEY}" -ne 64 ] || [ "${#VIDEO_RECORDER_S3_SECRET_KEY}" -ne 64 ]; then
  echo "seaweedfs-config: S3 credentials must each be 64 hexadecimal characters" >&2
  exit 1
fi

# CHOWN is the only capability of this job. The file of an earlier run belongs to SeaweedFS: it is
# replaced, not rewritten. And the mode comes before the owner, while root still owns the file.
#
# The Video Recorder reads, writes and lists the objects of its bucket, and nothing else: it can
# neither make, delete nor reconfigure a bucket (ADR-0187). SeaweedFS makes the bucket itself.
umask 077
rm -f /config/s3.json
printf '{"identities":[{"name":"video-recorder","credentials":[{"accessKey":"%s","secretKey":"%s"}],"actions":["Read:%s","Write:%s","List:%s"]}]}\n' \
  "$VIDEO_RECORDER_S3_ACCESS_KEY" "$VIDEO_RECORDER_S3_SECRET_KEY" "$bucket" "$bucket" "$bucket" > /config/s3.json
chmod 0400 /config/s3.json
chown 1000:1000 /config/s3.json
