#!/bin/sh
# PostgreSQL as an operator would bring it: TLS 1.3 only, one database and one role for each service.
set -eu
cp /lab/tls.crt /lab/tls.key /tmp/
chown postgres /tmp/tls.crt /tmp/tls.key
chmod 0600 /tmp/tls.key
exec docker-entrypoint.sh postgres -c ssl=on -c ssl_cert_file=/tmp/tls.crt -c ssl_key_file=/tmp/tls.key \
  -c ssl_min_protocol_version=TLSv1.3 -c hba_file=/lab/pg_hba.conf -c max_connections="$MAX_CONNECTIONS"
