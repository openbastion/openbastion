#!/bin/sh
set -eu

: "${VIDEO_RECORDER_S3_ACCESS_KEY:?VIDEO_RECORDER_S3_ACCESS_KEY is required}"
: "${VIDEO_RECORDER_S3_SECRET_KEY:?VIDEO_RECORDER_S3_SECRET_KEY is required}"
: "${RECORDING_PROVISIONER_S3_ACCESS_KEY:?RECORDING_PROVISIONER_S3_ACCESS_KEY is required}"
: "${RECORDING_PROVISIONER_S3_SECRET_KEY:?RECORDING_PROVISIONER_S3_SECRET_KEY is required}"
bucket="${SEAWEEDFS_BUCKET:?SEAWEEDFS_BUCKET is required}"
case "$bucket" in
  *[!a-z0-9-]* | -* | *-)
    echo "seaweedfs-config: SEAWEEDFS_BUCKET must be lowercase letters, digits and inner hyphens" >&2
    exit 1
    ;;
esac

case "$VIDEO_RECORDER_S3_ACCESS_KEY$VIDEO_RECORDER_S3_SECRET_KEY$RECORDING_PROVISIONER_S3_ACCESS_KEY$RECORDING_PROVISIONER_S3_SECRET_KEY" in
  *[!0-9a-f]*)
    echo "seaweedfs-config: S3 credentials must contain only lowercase hexadecimal characters" >&2
    exit 1
    ;;
esac
if [ "${#VIDEO_RECORDER_S3_ACCESS_KEY}" -ne 64 ] || [ "${#VIDEO_RECORDER_S3_SECRET_KEY}" -ne 64 ] || [ "${#RECORDING_PROVISIONER_S3_ACCESS_KEY}" -ne 64 ] || [ "${#RECORDING_PROVISIONER_S3_SECRET_KEY}" -ne 64 ]; then
  echo "seaweedfs-config: S3 credentials must each be 64 hexadecimal characters" >&2
  exit 1
fi

# CHOWN is the only capability of this job. The file of an earlier run belongs to SeaweedFS: it is
# replaced, not rewritten. And the mode comes before the owner, while root still owns the file.
#
# The Video Recorder can read/write objects and inspect bucket lock state, but cannot change
# retention or delete a bucket. The one-shot provisioner can inspect/change only bucket lock
# configuration; it has no object permissions and no bypass/delete permissions. SeaweedFS itself
# creates the bucket locally with Object Lock enabled.
umask 077
rm -f /config/s3.json
printf '{"identities":[{"name":"video-recorder","credentials":[{"accessKey":"%s","secretKey":"%s"}],"actions":["Read:%s","Read:%s/*","Write:%s/*","List:%s","GetBucketObjectLockConfiguration:%s","GetObjectRetention:%s/*"]},{"name":"recording-provisioner","credentials":[{"accessKey":"%s","secretKey":"%s"}],"actions":["GetBucketObjectLockConfiguration:%s","PutBucketObjectLockConfiguration:%s"]}]}\n' \
  "$VIDEO_RECORDER_S3_ACCESS_KEY" "$VIDEO_RECORDER_S3_SECRET_KEY" "$bucket" "$bucket" "$bucket" "$bucket" "$bucket" "$bucket" \
  "$RECORDING_PROVISIONER_S3_ACCESS_KEY" "$RECORDING_PROVISIONER_S3_SECRET_KEY" "$bucket" "$bucket" > /config/s3.json
chmod 0400 /config/s3.json
chown 1000:1000 /config/s3.json
