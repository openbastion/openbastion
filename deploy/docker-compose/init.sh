#!/bin/sh
# Draws the secrets of a docker-compose installation into an env file (ADR-0033):
#   deploy/docker-compose/init.sh [path]        (default: deploy/docker-compose/.env)
#   deploy/docker-compose/init.sh --name <client> --gateway-port <port> --ssh-port <port> <path>
# The second form draws the installation of one client (ADR-0239): its own Compose project, trust
# domain, ports and name, besides its own secrets. check-installations.sh compares several of them.
# It refuses to overwrite an existing file: the keys in it protect the audit chain, vault,
# recordings and encrypted Redis attach state — drawing replacements invalidates existing data.
# Keep a copy of this file outside the host (docs/deployment/backup-restore.md), never in git.
set -eu
name="" gateway_port="" ssh_port=""
while [ $# -gt 0 ]; do
  case "$1" in
    --name) name="${2:-}"; shift 2 || exit 1 ;;
    --gateway-port) gateway_port="${2:-}"; shift 2 || exit 1 ;;
    --ssh-port) ssh_port="${2:-}"; shift 2 || exit 1 ;;
    -*) echo "init.sh: unknown option $1" >&2; exit 1 ;;
    *) break ;;
  esac
done
port() { # <option> <value>
  case "$2" in ''|*[!0-9]*|0*|??????*) echo "init.sh: $1 must be a port, 1 to 65535" >&2; exit 1 ;; esac
  if [ "$2" -gt 65535 ]; then echo "init.sh: $1 must be a port, 1 to 65535" >&2; exit 1; fi
}
if [ -n "$name$gateway_port$ssh_port" ]; then
  # The rule of pkg/migrate/installation.go, which reads the name.
  case "$name" in
    ''|-*|*-|*[!a-z0-9-]*) echo "init.sh: --name must be lowercase letters, digits and dashes, with no dash at either end" >&2; exit 1 ;;
  esac
  if [ "${#name}" -gt 40 ]; then echo "init.sh: --name must be 40 characters at most" >&2; exit 1; fi
  port --gateway-port "$gateway_port"
  port --ssh-port "$ssh_port"
  if [ "$gateway_port" = "$ssh_port" ]; then echo "init.sh: the two ports must differ" >&2; exit 1; fi
  if [ $# -ne 1 ]; then echo "init.sh: an installation with a name needs the path of its file" >&2; exit 1; fi
fi
if [ $# -gt 1 ]; then echo "init.sh: one path at most" >&2; exit 1; fi
out="${1:-$(dirname "$0")/.env}"
if [ -e "$out" ]; then
  echo "init.sh: $out already exists — refusing to overwrite it (its keys protect existing data)" >&2
  exit 1
fi
hex32() { od -An -N32 -tx1 /dev/urandom | tr -d ' \n'; }
base64_32() { head -c 32 /dev/urandom | base64 | tr -d '\n'; }
umask 077
{
  echo "# OpenBastion docker-compose secrets — generated $(date -u +%Y-%m-%dT%H:%M:%SZ) by init.sh."
  echo "# Never commit this file. Losing it loses the audit chain, the vault and the recordings."
  if [ -n "$name" ]; then
    echo "# One client, one installation (ADR-0239). Never copy this file for another client."
    echo "INSTALLATION_NAME=$name"
    echo "COMPOSE_PROJECT_NAME=openbastion-$name"
    echo "OB_TRUST_DOMAIN=$name.openbastion.local"
    echo "OB_GATEWAY_PORT=$gateway_port"
    echo "OB_SSH_PORT=$ssh_port"
  fi
  echo "PG_SUPERUSER_PASSWORD=$(hex32)"
  for svc in API_GATEWAY AUTHENTICATION AUTHORIZATION SESSION_BROKER WORKFLOW_SERVICE PASSWORD_VAULT AUDIT_SERVICE COMMAND_RECORDER VIDEO_RECORDER AGENT_CONTROL HOST_TELEMETRY; do
    echo "PG_PASSWORD_$svc=$(hex32)"
  done
  echo "VAULT_KMS_KEY_HEX=$(hex32)"
  echo "RECORDER_KMS_KEY_HEX=$(hex32)"
  echo "VIDEO_RECORDER_S3_ACCESS_KEY=$(hex32)"
  echo "VIDEO_RECORDER_S3_SECRET_KEY=$(hex32)"
  echo "RECORDING_PROVISIONER_S3_ACCESS_KEY=$(hex32)"
  echo "RECORDING_PROVISIONER_S3_SECRET_KEY=$(hex32)"
  echo "VIDEO_RECORDING_RETENTION_DAYS=365"
  echo "TOKEN_SIGNING_KEY_HEX=$(hex32)"
  echo "AUDIT_CHAIN_KEY_HEX=$(hex32)"
  echo "SSH_TERMINAL_REDIS_PASSWORD=$(hex32)"
  echo "SSH_TERMINAL_REDIS_NAMESPACE=openbastion:gateway:ssh-terminal"
  echo "SSH_TERMINAL_REDIS_ENCRYPTION_KEY=$(base64_32)"
  echo "SHADOW_ATTACH_REDIS_PASSWORD=$(hex32)"
  echo "SHADOW_ATTACH_REDIS_USERNAME=openbastion-shadow"
  echo "SHADOW_ATTACH_REDIS_NAMESPACE=openbastion:gateway:shadow-attach"
  echo "SHADOW_ATTACH_REDIS_ENCRYPTION_KEY=$(base64_32)"
  echo "TAKEOVER_ATTACH_REDIS_PASSWORD=$(hex32)"
  echo "TAKEOVER_ATTACH_REDIS_USERNAME=openbastion-takeover"
  echo "TAKEOVER_ATTACH_REDIS_NAMESPACE=openbastion:gateway:takeover-attach"
  echo "TAKEOVER_ATTACH_REDIS_ENCRYPTION_KEY=$(base64_32)"
  echo "SCREEN_ATTACH_REDIS_PASSWORD=$(hex32)"
  echo "SCREEN_ATTACH_REDIS_USERNAME=openbastion-screen"
  echo "SCREEN_ATTACH_REDIS_NAMESPACE=openbastion:gateway:screen-attach"
  echo "SCREEN_ATTACH_REDIS_ENCRYPTION_KEY=$(base64_32)"
  echo "# The demonstration target's password (profile demo) — what the Vault holds and no one sees."
  echo "DEMO_TARGET_PASSWORD=$(hex32)"
} > "$out"
chmod 600 "$out"
echo "init.sh: secrets written to $out (mode 0600)"
