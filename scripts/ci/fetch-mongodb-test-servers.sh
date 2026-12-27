#!/usr/bin/env bash
# The real MongoDB servers the database workbench is tested against (ADR-0237): the programs of the
# official images, copied under DIR/mongo7 and DIR/mongo8. They are test targets, under the SSPL: they
# are never built into nor distributed with OpenBastion.
set -euo pipefail
dir=${1:?usage: fetch-mongodb-test-servers.sh DIR}
mkdir -p "$dir"
fetch() {
  local name=$1 image=$2 container program
  shift 2
  mkdir -p "$dir/$name/usr/bin"
  docker pull --quiet "$image"
  container=$(docker create "$image")
  for program in "$@"; do docker cp "$container:/usr/bin/$program" "$dir/$name/usr/bin/"; done
  docker rm "$container" >/dev/null
}
fetch mongo7 mongo:7.0 mongod &
seven=$!
fetch mongo8 mongo:8.0 mongod mongosh
wait "$seven"
chmod -R a+rX "$dir"
for name in mongo7 mongo8; do "$dir/$name/usr/bin/mongod" --version | head -n 1; done
