#!/bin/sh
# Runs in the container of a node: the images the test copied to /lab, k3s's own containerd configuration
# with overlayfs, then k3s with the arguments given.
set -eu
agent=/var/lib/rancher/k3s/agent
mkdir -p $agent/images $agent/etc/containerd
[ ! -e /lab/images.tar ] || mv /lab/images.tar $agent/images/ # already moved, when the node comes back
sed 's/"native"/"overlayfs"/' /lab/containerd.toml >$agent/etc/containerd/config-v3.toml.tmpl
exec k3s "$@" --snapshotter=overlayfs --kubelet-arg='eviction-hard=memory.available<50Mi,nodefs.available<1%,imagefs.available<1%'
