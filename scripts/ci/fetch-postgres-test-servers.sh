#!/usr/bin/env bash
# The other PostgreSQL versions the accounts of a session are tested against (ADR-0240): the programs of the
# official images, copied under DIR/<version> with the libraries they need. Nothing is installed.
# usage: fetch-postgres-test-servers.sh DIR [VERSION...]
set -euo pipefail
dir=${1:?usage: fetch-postgres-test-servers.sh DIR [VERSION...]}
shift
[ $# -gt 0 ] || set -- 15 17 18
declare -A digests=(
  [15]=sha256:d779f60c7ab018259d986f11f14f5ab741e76f94d2d8781019d1b946bb4bd4f7 # 15.20
  [17]=sha256:b05ed042e6779f57c6a9b67eb475035c254a7ac8b6dfb1280491aa5bd83da3b8 # 17.12
  [18]=sha256:d010eedf02d9fddccef1645e12d6ea4154b2b412606e130bc2149740613fcbc0 # 18.7
)
mkdir -p "$dir"
dir=$(cd "$dir" && pwd)
for version in "$@"; do
  image="postgres@${digests[$version]}"
  docker pull -q "$image"
  rm -rf "${dir:?}/$version"
  mkdir "$dir/$version"
  # Links are followed: the sample configuration is one, to a file outside. The C library stays the machine's own: the programs start with its loader.
  docker run --rm --network none --entrypoint bash "$image" -ec '
    v=$1; cd /; mkdir /tmp/libs
    ldd /usr/lib/postgresql/"$v"/bin/{postgres,initdb,pg_ctl,psql} /usr/lib/postgresql/"$v"/lib/*.so 2>/dev/null | awk "\$3 ~ /^\// {print \$3}" | sort -u |
      grep -vE "/(libc|libm|libdl|librt|libpthread|libresolv)\.so" | xargs cp -Lt /tmp/libs
    tar -ch usr/lib/postgresql/"$v" usr/share/postgresql/"$v" -C /tmp libs' _ "$version" | tar -x --no-same-owner -C "$dir/$version"
  LD_LIBRARY_PATH="$dir/$version/libs" "$dir/$version/usr/lib/postgresql/$version/bin/postgres" --version
done
chmod -R a+rX "$dir"
