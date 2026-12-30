#!/bin/sh
# Run the real SeaweedFS WORM tests against an isolated, disposable bucket, on the image the stack
# deploys: read from docker-compose.yml, so that an update of one is an update of the other (ADR-0219).
# TEST_DATABASE_URL must point to an isolated PostgreSQL 16 test database; OpenPostgres applies migrations.
set -eu

repo_root=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
module_dir="$repo_root/services/recording-audit/video-recorder"
image=$(sed -n 's/^ *image: *\(chrislusf\/seaweedfs:[^ ]*@sha256:[0-9a-f]\{64\}\) *$/\1/p' "$repo_root/deploy/docker-compose/docker-compose.yml")
if [ "$(printf '%s\n' "$image" | grep -c .)" -ne 1 ]; then
  echo "docker-compose.yml must name exactly one SeaweedFS image, pinned by digest" >&2
  exit 1
fi
echo "SeaweedFS under test: $image"
container="ob-video-recorder-worm-test-$$"
bucket="openbastion-worm-test-$$"
tmp_dir=$(mktemp -d)

: "${TEST_DATABASE_URL:?TEST_DATABASE_URL must point to a migrated PostgreSQL 16 test database}"
: "${VIDEO_RECORDING_RETENTION_DAYS:=365}"
case "$VIDEO_RECORDING_RETENTION_DAYS" in
  ''|*[!0-9]*) echo "VIDEO_RECORDING_RETENTION_DAYS must be a positive integer" >&2; exit 1 ;;
esac
if [ "$VIDEO_RECORDING_RETENTION_DAYS" -lt 1 ] || [ "$VIDEO_RECORDING_RETENTION_DAYS" -gt 36500 ]; then
  echo "VIDEO_RECORDING_RETENTION_DAYS must be between 1 and 36500" >&2
  exit 1
fi

hex32() { od -An -N32 -tx1 /dev/urandom | tr -d ' \n'; }
provisioner_access=$(hex32)
provisioner_secret=$(hex32)
recorder_access=$(hex32)
recorder_secret=$(hex32)
restore_access=$(hex32)
restore_secret=$(hex32)
mkdir -p "$tmp_dir/data"
chmod 700 "$tmp_dir" "$tmp_dir/data"
printf '{"identities":[{"name":"video-recorder-test","credentials":[{"accessKey":"%s","secretKey":"%s"}],"actions":["Read:%s","Read:%s/*","Write:%s/*","List:%s","GetBucketObjectLockConfiguration:%s","GetObjectRetention:%s/*"]},{"name":"recording-provisioner-test","credentials":[{"accessKey":"%s","secretKey":"%s"}],"actions":["GetBucketObjectLockConfiguration:%s","PutBucketObjectLockConfiguration:%s"]},{"name":"restore-validator-test","credentials":[{"accessKey":"%s","secretKey":"%s"}],"actions":["Read:%s","Read:%s/*","List:%s","GetBucketObjectLockConfiguration:%s"]}]}\n' \
  "$recorder_access" "$recorder_secret" "$bucket" "$bucket" "$bucket" "$bucket" "$bucket" "$bucket" \
  "$provisioner_access" "$provisioner_secret" "$bucket" "$bucket" \
  "$restore_access" "$restore_secret" "$bucket" "$bucket" "$bucket" "$bucket" > "$tmp_dir/s3.json"
chmod 600 "$tmp_dir/s3.json"

cleanup() {
  docker rm -f "$container" >/dev/null 2>&1 || true
  rm -rf "$tmp_dir"
}
trap cleanup EXIT HUP INT TERM

# Run with the runner's UID/GID so the non-root SeaweedFS process can read the
# private test identity file and the host can remove its data directory afterwards.
docker run -d --name "$container" \
  --user "$(id -u):$(id -g)" \
  --publish 127.0.0.1::8333 \
  --volume "$tmp_dir/data:/data" \
  --volume "$tmp_dir/s3.json:/etc/seaweedfs-s3.json:ro" \
  "$image" server \
  -dir=/data -volume.max=1000 -ip=127.0.0.1 -ip.bind=127.0.0.1 \
  -s3 -s3.ip.bind=0.0.0.0 -s3.config=/etc/seaweedfs-s3.json -s3.port=8333 >/dev/null

port=$(docker port "$container" 8333/tcp | awk -F: 'END {print $NF}')
if [ -z "$port" ]; then
  echo "could not determine the disposable SeaweedFS S3 port" >&2
  exit 1
fi
endpoint="http://127.0.0.1:$port"
ready=0
attempt=0
while [ "$attempt" -lt 60 ]; do
  if docker exec "$container" sh -c 'curl --fail --silent --max-time 2 http://127.0.0.1:9333/cluster/status >/dev/null' \
    && curl --silent --output /dev/null --max-time 2 "$endpoint"; then
    ready=1
    break
  fi
  attempt=$((attempt + 1))
  sleep 1
done
if [ "$ready" -ne 1 ]; then
  docker logs "$container" >&2 || true
  echo "SeaweedFS did not become ready within 60 seconds" >&2
  exit 1
fi

create_output=$(docker exec "$container" sh -c "printf 's3.bucket.create -name $bucket -withLock\\n' | weed shell -master=127.0.0.1:9333" 2>&1)
printf '%s\n' "$create_output"
case "$create_output" in
  *"created bucket $bucket"*) ;;
  *) echo "SeaweedFS did not confirm creation of the Object-Lock bucket" >&2; exit 1 ;;
esac
lock_output=$(docker exec "$container" sh -c "printf 's3.bucket.lock -name $bucket\\n' | weed shell -master=127.0.0.1:9333" 2>&1)
printf '%s\n' "$lock_output"
case "$lock_output" in
  *"Versioning: Enabled"*"Object Lock: Enabled"*) ;;
  *) echo "disposable bucket is not versioned and Object-Lock enabled" >&2; exit 1 ;;
esac

cd "$module_dir"
S3_WORM_TEST_ENDPOINT="$endpoint" \
S3_WORM_TEST_BUCKET="$bucket" \
S3_WORM_TEST_PROVISIONER_ACCESS_KEY="$provisioner_access" \
S3_WORM_TEST_PROVISIONER_SECRET_KEY="$provisioner_secret" \
S3_WORM_TEST_RECORDER_ACCESS_KEY="$recorder_access" \
S3_WORM_TEST_RECORDER_SECRET_KEY="$recorder_secret" \
S3_WORM_TEST_RETENTION_DAYS="$VIDEO_RECORDING_RETENTION_DAYS" \
go test ./internal/infrastructure -run '^TestSeaweedFSWORMComplianceIntegration$' -count=1 -v

TEST_DATABASE_URL="$TEST_DATABASE_URL" \
S3_WORM_TEST_ENDPOINT="$endpoint" \
S3_WORM_TEST_BUCKET="$bucket" \
S3_WORM_TEST_PROVISIONER_ACCESS_KEY="$provisioner_access" \
S3_WORM_TEST_PROVISIONER_SECRET_KEY="$provisioner_secret" \
S3_WORM_TEST_RECORDER_ACCESS_KEY="$recorder_access" \
S3_WORM_TEST_RECORDER_SECRET_KEY="$recorder_secret" \
S3_WORM_TEST_RETENTION_DAYS="$VIDEO_RECORDING_RETENTION_DAYS" \
TEST_DATABASE_URL="$TEST_DATABASE_URL" \
S3_WORM_TEST_ENDPOINT="$endpoint" \
S3_WORM_TEST_BUCKET="$bucket" \
S3_WORM_TEST_PROVISIONER_ACCESS_KEY="$provisioner_access" \
S3_WORM_TEST_PROVISIONER_SECRET_KEY="$provisioner_secret" \
S3_WORM_TEST_RECORDER_ACCESS_KEY="$recorder_access" \
S3_WORM_TEST_RECORDER_SECRET_KEY="$recorder_secret" \
S3_WORM_TEST_RETENTION_DAYS="$VIDEO_RECORDING_RETENTION_DAYS" \
go test ./internal/application -run '^TestCrashAfterS3PutBeforePostgresAppendLeavesDiscoverableVersion$' -count=1 -v

TEST_DATABASE_URL="$TEST_DATABASE_URL" \
S3_WORM_TEST_ENDPOINT="$endpoint" \
S3_WORM_TEST_BUCKET="$bucket" \
S3_WORM_TEST_RECORDER_ACCESS_KEY="$recorder_access" \
S3_WORM_TEST_RECORDER_SECRET_KEY="$recorder_secret" \
S3_WORM_TEST_RESTORE_ACCESS_KEY="$restore_access" \
S3_WORM_TEST_RESTORE_SECRET_KEY="$restore_secret" \
S3_WORM_TEST_RETENTION_DAYS="$VIDEO_RECORDING_RETENTION_DAYS" \
go test ./internal/infrastructure -run '^TestVideoRestoreValidatorPostgreSQLAndSeaweedFSReadOnlyFixtureIntegration$' -count=1 -v

# The signed checkpoints of the audit chain (ADR-0230), in the same bucket, now locked by default.
cd "$repo_root/services/recording-audit/audit-service"
S3_WORM_TEST_ENDPOINT="$endpoint" \
S3_WORM_TEST_BUCKET="$bucket" \
S3_WORM_TEST_RECORDER_ACCESS_KEY="$recorder_access" \
S3_WORM_TEST_RECORDER_SECRET_KEY="$recorder_secret" \
go test ./internal/infrastructure -run '^TestSeaweedFSSignedPointsIntegration$' -count=1 -v
