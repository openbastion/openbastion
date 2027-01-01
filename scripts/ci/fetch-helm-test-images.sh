#!/usr/bin/env bash
# What the chart is installed on (ADR-0241): a k3s cluster, the images its pods need, the Traefik it brings, and the PostgreSQL, the
# Redis and the object store an operator would bring. They are test dependencies: never distributed with OpenBastion.
set -euo pipefail
here=$(dirname "$0")
"$here/fetch-kubernetes-test-images.sh"
while read -r name digest; do
  { docker pull --quiet "${name%:*}@$digest"; docker tag "${name%:*}@$digest" "$name"; } &
done <<'IMAGES'
rancher/mirrored-coredns-coredns:1.14.7 sha256:7efd3c635b03efd68c4e8398fc45f0d993d0e9ab016f72c1cefb0fd6d01aa286
postgres:16-alpine sha256:e7642ac3e515e24afb33f63eb6a21f3326e4c0ae6110129f5ef206ee48502c93
redis:8.12-alpine sha256:7c001f908c1ff6b7cb87fabf75dce17abea4de0f4a4a1e26d94a43a7c2a4ddb2
chrislusf/seaweedfs:4.59 sha256:99e4fa17c0e5e449e75faa67957a6216b4c342f9c5ab868474c25d5f028c3aef
rancher/klipper-helm:v0.13.3-build20261021 sha256:391ec9f4824d631c49b52c1e3d10e4a2ced37a784afd75852e34bb2a6c7309b1
rancher/klipper-lb:v0.4.17 sha256:910944bb0bd94f060a82a56ca1ea1c577d3e49b3473a093a47a985f32e92d94a
rancher/mirrored-library-traefik:3.7.15 sha256:0f6150202bc1fed72a7bd2107460eaa510e5b8a905f3fdb5b84f2c8619c33368
IMAGES
wait
docker image inspect --format '{{index .RepoTags 0}}' rancher/mirrored-coredns-coredns:1.14.7 postgres:16-alpine redis:8.12-alpine chrislusf/seaweedfs:4.59 \
  rancher/klipper-helm:v0.13.3-build20261021 rancher/klipper-lb:v0.4.17 rancher/mirrored-library-traefik:3.7.15
