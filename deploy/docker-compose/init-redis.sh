#!/bin/sh
# Adds only missing Redis attach-registry secrets to an existing Compose .env file.
set -eu
out="${1:-$(dirname "$0")/.env}"
if [ ! -f "$out" ]; then echo "init-redis.sh: $out does not exist; run init.sh first" >&2; exit 1; fi
hex32() { od -An -N32 -tx1 /dev/urandom | tr -d ' \n'; }
base64_32() { head -c 32 /dev/urandom | base64 | tr -d '\n'; }
append_if_missing() {
  name="$1" value="$2"
  if ! grep -Eq "^${name}=.+$" "$out"; then printf '%s=%s\n' "$name" "$value" >> "$out"; fi
}
umask 077
append_if_missing SSH_TERMINAL_REDIS_PASSWORD "$(hex32)"
append_if_missing SSH_TERMINAL_REDIS_NAMESPACE "openbastion:gateway:ssh-terminal"
append_if_missing SSH_TERMINAL_REDIS_ENCRYPTION_KEY "$(base64_32)"
append_if_missing SHADOW_ATTACH_REDIS_PASSWORD "$(hex32)"
append_if_missing SHADOW_ATTACH_REDIS_USERNAME "openbastion-shadow"
append_if_missing SHADOW_ATTACH_REDIS_NAMESPACE "openbastion:gateway:shadow-attach"
append_if_missing SHADOW_ATTACH_REDIS_ENCRYPTION_KEY "$(base64_32)"
append_if_missing TAKEOVER_ATTACH_REDIS_PASSWORD "$(hex32)"
append_if_missing TAKEOVER_ATTACH_REDIS_USERNAME "openbastion-takeover"
append_if_missing TAKEOVER_ATTACH_REDIS_NAMESPACE "openbastion:gateway:takeover-attach"
append_if_missing TAKEOVER_ATTACH_REDIS_ENCRYPTION_KEY "$(base64_32)"
append_if_missing SCREEN_ATTACH_REDIS_PASSWORD "$(hex32)"
append_if_missing SCREEN_ATTACH_REDIS_USERNAME "openbastion-screen"
append_if_missing SCREEN_ATTACH_REDIS_NAMESPACE "openbastion:gateway:screen-attach"
append_if_missing SCREEN_ATTACH_REDIS_ENCRYPTION_KEY "$(base64_32)"
password="$(sed -n 's/^SSH_TERMINAL_REDIS_PASSWORD=//p' "$out" | tail -n 1)"
namespace="$(sed -n 's/^SSH_TERMINAL_REDIS_NAMESPACE=//p' "$out" | tail -n 1)"
encryption_key="$(sed -n 's/^SSH_TERMINAL_REDIS_ENCRYPTION_KEY=//p' "$out" | tail -n 1)"
case "$password" in *[!a-fA-F0-9]*|'') echo "init-redis.sh: SSH_TERMINAL_REDIS_PASSWORD must be a hex secret" >&2; exit 1 ;; esac
if [ "${#password}" -ne 64 ]; then echo "init-redis.sh: SSH_TERMINAL_REDIS_PASSWORD must contain 32 random bytes encoded as hex" >&2; exit 1; fi
case "$namespace" in *[!a-zA-Z0-9:_-]*|'') echo "init-redis.sh: SSH_TERMINAL_REDIS_NAMESPACE contains invalid characters" >&2; exit 1 ;; esac
if [ "$(printf '%s' "$encryption_key" | base64 -d 2>/dev/null | wc -c)" -ne 32 ]; then echo "init-redis.sh: SSH_TERMINAL_REDIS_ENCRYPTION_KEY must encode exactly 32 bytes" >&2; exit 1; fi
shadow_password="$(sed -n 's/^SHADOW_ATTACH_REDIS_PASSWORD=//p' "$out" | tail -n 1)"
shadow_namespace="$(sed -n 's/^SHADOW_ATTACH_REDIS_NAMESPACE=//p' "$out" | tail -n 1)"
shadow_username="$(sed -n 's/^SHADOW_ATTACH_REDIS_USERNAME=//p' "$out" | tail -n 1)"
shadow_key="$(sed -n 's/^SHADOW_ATTACH_REDIS_ENCRYPTION_KEY=//p' "$out" | tail -n 1)"
ssh_username="$(sed -n 's/^SSH_TERMINAL_REDIS_USERNAME=//p' "$out" | tail -n 1)"
ssh_key="$(sed -n 's/^SSH_TERMINAL_REDIS_ENCRYPTION_KEY=//p' "$out" | tail -n 1)"
case "$shadow_password" in *[!a-fA-F0-9]*|'') echo "init-redis.sh: SHADOW_ATTACH_REDIS_PASSWORD must be a hex secret" >&2; exit 1 ;; esac
if [ "${#shadow_password}" -ne 64 ]; then echo "init-redis.sh: SHADOW_ATTACH_REDIS_PASSWORD must contain 32 random bytes encoded as hex" >&2; exit 1; fi
case "$shadow_namespace" in *[!a-zA-Z0-9:_-]*|'') echo "init-redis.sh: SHADOW_ATTACH_REDIS_NAMESPACE contains invalid characters" >&2; exit 1 ;; esac
if [ "$shadow_namespace" = "$(sed -n 's/^SSH_TERMINAL_REDIS_NAMESPACE=//p' "$out" | tail -n 1)" ] || [ "$shadow_username" = "$ssh_username" ]; then echo "init-redis.sh: Shadow ACL identity and namespace must be isolated from SSH terminal" >&2; exit 1; fi
if [ "$shadow_password" = "$password" ] || [ "$shadow_key" = "$ssh_key" ]; then echo "init-redis.sh: Shadow password and encryption key must be independent from SSH terminal" >&2; exit 1; fi
if [ "$(printf '%s' "$shadow_key" | base64 -d 2>/dev/null | wc -c)" -ne 32 ]; then echo "init-redis.sh: SHADOW_ATTACH_REDIS_ENCRYPTION_KEY must encode exactly 32 bytes" >&2; exit 1; fi
takeover_password="$(sed -n 's/^TAKEOVER_ATTACH_REDIS_PASSWORD=//p' "$out" | tail -n 1)"
takeover_namespace="$(sed -n 's/^TAKEOVER_ATTACH_REDIS_NAMESPACE=//p' "$out" | tail -n 1)"
takeover_username="$(sed -n 's/^TAKEOVER_ATTACH_REDIS_USERNAME=//p' "$out" | tail -n 1)"
takeover_key="$(sed -n 's/^TAKEOVER_ATTACH_REDIS_ENCRYPTION_KEY=//p' "$out" | tail -n 1)"
case "$takeover_password" in *[!a-fA-F0-9]*|'') echo "init-redis.sh: TAKEOVER_ATTACH_REDIS_PASSWORD must be a hex secret" >&2; exit 1 ;; esac
if [ "${#takeover_password}" -ne 64 ]; then echo "init-redis.sh: TAKEOVER_ATTACH_REDIS_PASSWORD must contain 32 random bytes encoded as hex" >&2; exit 1; fi
case "$takeover_namespace" in *[!a-zA-Z0-9:_-]*|'') echo "init-redis.sh: TAKEOVER_ATTACH_REDIS_NAMESPACE contains invalid characters" >&2; exit 1 ;; esac
if [ "$(printf '%s' "$takeover_key" | base64 -d 2>/dev/null | wc -c)" -ne 32 ]; then echo "init-redis.sh: TAKEOVER_ATTACH_REDIS_ENCRYPTION_KEY must encode exactly 32 bytes" >&2; exit 1; fi
for taken in "$namespace" "$shadow_namespace" "${ssh_username:-openbastion}" "$shadow_username" "$password" "$shadow_password" "$ssh_key" "$shadow_key"; do
  if [ "$takeover_namespace" = "$taken" ] || [ "$takeover_username" = "$taken" ] || [ "$takeover_password" = "$taken" ] || [ "$takeover_key" = "$taken" ]; then
    echo "init-redis.sh: the takeover's ACL identity, namespace, password and encryption key must be isolated from SSH terminal and Shadow" >&2; exit 1
  fi
done
screen_password="$(sed -n 's/^SCREEN_ATTACH_REDIS_PASSWORD=//p' "$out" | tail -n 1)"
screen_namespace="$(sed -n 's/^SCREEN_ATTACH_REDIS_NAMESPACE=//p' "$out" | tail -n 1)"
screen_username="$(sed -n 's/^SCREEN_ATTACH_REDIS_USERNAME=//p' "$out" | tail -n 1)"
screen_key="$(sed -n 's/^SCREEN_ATTACH_REDIS_ENCRYPTION_KEY=//p' "$out" | tail -n 1)"
case "$screen_password" in *[!a-fA-F0-9]*|'') echo "init-redis.sh: SCREEN_ATTACH_REDIS_PASSWORD must be a hex secret" >&2; exit 1 ;; esac
if [ "${#screen_password}" -ne 64 ]; then echo "init-redis.sh: SCREEN_ATTACH_REDIS_PASSWORD must contain 32 random bytes encoded as hex" >&2; exit 1; fi
case "$screen_namespace" in *[!a-zA-Z0-9:_-]*|'') echo "init-redis.sh: SCREEN_ATTACH_REDIS_NAMESPACE contains invalid characters" >&2; exit 1 ;; esac
if [ "$(printf '%s' "$screen_key" | base64 -d 2>/dev/null | wc -c)" -ne 32 ]; then echo "init-redis.sh: SCREEN_ATTACH_REDIS_ENCRYPTION_KEY must encode exactly 32 bytes" >&2; exit 1; fi
for taken in "$namespace" "$shadow_namespace" "$takeover_namespace" "${ssh_username:-openbastion}" "$shadow_username" "$takeover_username" "$password" "$shadow_password" "$takeover_password" "$ssh_key" "$shadow_key" "$takeover_key"; do
  if [ "$screen_namespace" = "$taken" ] || [ "$screen_username" = "$taken" ] || [ "$screen_password" = "$taken" ] || [ "$screen_key" = "$taken" ]; then
    echo "init-redis.sh: the screens' ACL identity, namespace, password and encryption key must be isolated from the other registries" >&2; exit 1
  fi
done
chmod 600 "$out"
echo "init-redis.sh: Redis SSH, Shadow, takeover and screen attach-registry secrets are present in $out (mode 0600)"
