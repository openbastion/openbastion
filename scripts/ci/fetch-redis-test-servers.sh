#!/usr/bin/env bash
# The real Redis and Valkey the database workbench is tested against (ADR-0237): Ubuntu's packages,
# unpacked under DIR/redis and DIR/valkey. Nothing is installed, so that no service starts by itself.
set -euo pipefail
dir=${1:?usage: fetch-redis-test-servers.sh DIR}
mkdir -p "$dir"
dir=$(cd "$dir" && pwd)
fetch() {
  local name=$1
  shift
  mkdir -p "$dir/$name/packages"
  (cd "$dir/$name/packages" && apt-get download "$@" libatomic1 libjemalloc2 liblzf1)
  for package in "$dir/$name/packages"/*.deb; do dpkg -x "$package" "$dir/$name"; done
}
fetch redis redis-server redis-tools
fetch valkey valkey-server valkey-tools
chmod -R a+rX "$dir"
for name in redis valkey; do
  LD_LIBRARY_PATH="$dir/$name/usr/lib/x86_64-linux-gnu" "$dir/$name/usr/bin/$name-server" --version
done
