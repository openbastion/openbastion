#!/bin/sh
# Runs in the k3s container: loads the images the test saved in /lab, and serves an audit log of the cluster.
# It is short-lived: a machine whose disk is nearly full does not evict its pods.
set -eu
agent=/var/lib/rancher/k3s/agent
mkdir -p $agent/images $agent/etc/containerd
cp /lab/images.tar $agent/images/
cp /lab/containerd.toml $agent/etc/containerd/config-v3.toml.tmpl
printf 'apiVersion: audit.k8s.io/v1\nkind: Policy\nomitStages: [RequestReceived]\nrules:\n  - {level: Metadata, resources: [{group: "", resources: [pods/exec]}]}\n  - {level: None}\n' >/audit-policy.yaml
exec k3s server --disable traefik,servicelb,metrics-server,coredns,local-storage --snapshotter=native \
  --kube-apiserver-arg=audit-policy-file=/audit-policy.yaml --kube-apiserver-arg=audit-log-path=/audit.log \
  --kubelet-arg='eviction-hard=memory.available<50Mi,nodefs.available<1%,imagefs.available<1%'
