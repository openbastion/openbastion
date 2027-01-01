#!/usr/bin/env bash
# The packages of the agents: one archive per agent and system, and their digests. The same commit gives the same
# bytes.
#   agent/build-packages.sh <version> <directory>
set -euo pipefail
version=${1:?version}
mkdir -p "${2:?directory}"
out=$(cd "$2" && pwd)
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

build() { # agent os arch extension
	CGO_ENABLED=0 GOOS=$2 GOARCH=$3 go build -C "$root" -trimpath -buildvcs=false \
		-ldflags="-s -w -X github.com/openbastion/openbastion/pkg/buildinfo.Version=$version" \
		-o "$work/$name/$1$4" "./agent/$1/cmd/$1"
}
archives=()
for target in openbastion-agent/{linux,darwin,windows}/{amd64,arm64} openbastion-security-agent/linux/{amd64,arm64}; do
	IFS=/ read -r agent os arch <<<"$target"
	case $os in darwin) files=macos ;; *) files=$os ;; esac
	name=${agent}_${files}_$arch
	mkdir -p "$work/$name"
	cp -p "$here/$agent/packaging/$files/"* "$root/LICENSE" "$work/$name/"
	if [[ $os == windows ]]; then
		build "$agent" "$os" "$arch" .exe
		archives+=("$name.zip")
	else
		build "$agent" "$os" "$arch" ""
		archives+=("$name.tar.gz")
	fi
done
python3 -I - "$work" "$out" "${archives[@]}" <<'PY'
import gzip, io, os, sys, tarfile, zipfile
work, out, names = sys.argv[1], sys.argv[2], sys.argv[3:]
for name in names:
    top = name.removesuffix(".zip").removesuffix(".tar.gz")
    files = sorted(os.listdir(os.path.join(work, top)))
    mode = lambda f: 0o755 if f in ("openbastion-agent", "openbastion-security-agent", "install.sh") else 0o644
    if name.endswith(".zip"):
        with zipfile.ZipFile(os.path.join(out, name), "w", zipfile.ZIP_DEFLATED) as z:
            for f in files:
                info = zipfile.ZipInfo(f"{top}/{f}", (1980, 1, 1, 0, 0, 0))
                info.compress_type, info.external_attr = zipfile.ZIP_DEFLATED, mode(f) << 16
                z.writestr(info, open(os.path.join(work, top, f), "rb").read())
        continue
    with open(os.path.join(out, name), "wb") as raw, gzip.GzipFile("", "wb", 9, raw, 0) as gz, tarfile.open(fileobj=gz, mode="w", format=tarfile.USTAR_FORMAT) as t:
        for f in files:
            data = open(os.path.join(work, top, f), "rb").read()
            info = tarfile.TarInfo(f"{top}/{f}")
            info.size, info.mode, info.uname, info.gname = len(data), mode(f), "root", "root"
            t.addfile(info, io.BytesIO(data))
PY
cd "$out"
sha256sum "${archives[@]}" >SHA256SUMS
cat SHA256SUMS
