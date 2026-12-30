#!/usr/bin/env bash
# What the chart is installed on (ADR-0241): a k3s cluster, the images its pods need, and the PostgreSQL, the
# Redis and the object store an operator would bring. They are test dependencies: never distributed with OpenBastion.
set -euo pipefail
here=$(dirname "$0")
"$here/fetch-kubernetes-test-images.sh"
while read -r name digest; do
  { docker pull --quiet "${name%:*}@$digest"; docker tag "${name%:*}@$digest" "$name"; } &
done <<'IMAGES'
rancher/mirrored-coredns-coredns:1.13.1 sha256:9b9128672209474da07c91439bf15ed704ae05ad918dd6454e5b6ae14e35fee6
postgres:16-alpine sha256:e7642ac3e515e24afb33f63eb6a21f3326e4c0ae6110129f5ef206ee48502c93
redis:8.12-alpine sha256:7c001f908c1ff6b7cb87fabf75dce17abea4de0f4a4a1e26d94a43a7c2a4ddb2
chrislusf/seaweedfs:4.59 sha256:99e4fa17c0e5e449e75faa67957a6216b4c342f9c5ab868474c25d5f028c3aef
IMAGES
wait
docker image inspect --format '{{index .RepoTags 0}}' rancher/mirrored-coredns-coredns:1.13.1 postgres:16-alpine redis:8.12-alpine chrislusf/seaweedfs:4.59
