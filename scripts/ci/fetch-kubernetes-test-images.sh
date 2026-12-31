#!/usr/bin/env bash
# The real cluster the Kubernetes Proxy is tested against (ADR-0238): k3s, which is one container, and the
# two images its pods need. They are test targets: never built into nor distributed with OpenBastion.
set -euo pipefail
while read -r name digest; do
  docker pull --quiet "${name%:*}@$digest"
  docker tag "${name%:*}@$digest" "$name"
done <<'IMAGES'
rancher/k3s:v1.34.13-k3s1 sha256:fb940fd33b04fe6894e5c09ca1d976e25a5eb378e2ee49144401d660dd1d306f
rancher/mirrored-pause:3.6 sha256:74c4244427b7312c5b901fe0f67cbc53683d06f4f24c6faee65d4182bf0fa893
busybox:1.36 sha256:73aaf090f3d85aa34ee199857f03fa3a95c8ede2ffd4cc2cdb5b94e566b11662
IMAGES
