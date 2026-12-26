#!/usr/bin/env bash
# The real MySQL and MariaDB the database workbench is tested against (ADR-0237): Ubuntu's packages,
# unpacked under DIR/mysql and DIR/mariadb. Nothing is installed: the two cannot be installed together,
# and AppArmor keeps an installed mysqld out of a test's own directory.
set -euo pipefail
dir=${1:?usage: fetch-mysql-test-servers.sh DIR}
mkdir -p "$dir"
dir=$(cd "$dir" && pwd)
fetch() {
  local name=$1
  shift
  mkdir -p "$dir/$name/packages"
  (cd "$dir/$name/packages" && apt-get download "$@")
  for package in "$dir/$name/packages"/*.deb; do dpkg -x "$package" "$dir/$name"; done
}
fetch mysql mysql-server-core-8.0 mysql-client-core-8.0 libevent-pthreads-2.1-7t64 libevent-core-2.1-7t64 libprotobuf-lite32t64 libaio1t64
fetch mariadb mariadb-server-core mariadb-client-core mariadb-server mariadb-client libmariadb3 libaio1t64 liburing2
chmod -R a+rX "$dir"
for path in "$dir" "$(dirname "$dir")"; do test -x "$path"; done
LD_LIBRARY_PATH="$dir/mysql/usr/lib/x86_64-linux-gnu" "$dir/mysql/usr/sbin/mysqld" --version
LD_LIBRARY_PATH="$dir/mariadb/usr/lib/x86_64-linux-gnu" "$dir/mariadb/usr/sbin/mariadbd" --version
