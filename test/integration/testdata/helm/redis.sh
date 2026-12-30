#!/bin/sh
# Redis as an operator would bring it: TLS 1.3 only, for the Gateways' certificate, with the ACL of Compose.
set -eu
REDIS_ACL_DIR=/tmp/acl sh /lab/redis-acl.sh
exec redis-server --port 0 --tls-port 6379 --tls-cert-file /lab/tls.crt --tls-key-file /lab/tls.key --tls-ca-cert-file /lab/clients.crt \
  --tls-auth-clients yes --tls-protocols TLSv1.3 --aclfile /tmp/acl/users.acl --save "" --appendonly no
