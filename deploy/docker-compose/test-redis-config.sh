#!/bin/sh
# Unit checks for the Compose Redis ACL and secret bootstrap scripts.
set -eu
root="$(CDPATH= cd -- "$(dirname "$0")" && pwd)"
tmp="$(mktemp -d)"
cleanup() { chmod 700 "$tmp/acl" 2>/dev/null || true; rm -rf "$tmp"; }
trap cleanup EXIT HUP INT TERM
password="$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')"
namespace='openbastion:gateway:ssh-terminal'
shadow_password="$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')"
shadow_namespace='openbastion:gateway:shadow-attach'
REDIS_ACL_DIR="$tmp/acl" SSH_TERMINAL_REDIS_PASSWORD="$password" SSH_TERMINAL_REDIS_NAMESPACE="$namespace" SHADOW_ATTACH_REDIS_PASSWORD="$shadow_password" SHADOW_ATTACH_REDIS_NAMESPACE="$shadow_namespace" \
  "$root/redis-acl.sh" >/dev/null
acl="$tmp/acl/users.acl"
test -f "$acl"
test "$(stat -c %a "$acl")" = 440
test "$(stat -c %a "$tmp/acl")" = 750
grep -Fx 'user default off' "$acl" >/dev/null
grep -F "user openbastion on >$password ~$namespace:* &$namespace:revocations" "$acl" >/dev/null
grep -F "user openbastion-shadow on >$shadow_password ~$shadow_namespace:*" "$acl" >/dev/null
shadow_acl="$(grep -F "user openbastion-shadow on" "$acl")"
printf '%s\n' "$shadow_acl" | grep -F ' +incr ' >/dev/null
printf '%s\n' "$shadow_acl" | grep -F ' +time ' >/dev/null
printf '%s\n' "$shadow_acl" | grep -F ' +pexpire ' >/dev/null
if grep -F "user openbastion-shadow" "$acl" | grep -F "$namespace" >/dev/null; then echo 'Shadow ACL includes SSH terminal namespace' >&2; exit 1; fi
if grep -F '+@all' "$acl" >/dev/null; then echo 'redis ACL unexpectedly grants all commands' >&2; exit 1; fi
if REDIS_ACL_DIR="$tmp/invalid" SSH_TERMINAL_REDIS_PASSWORD="$password" SSH_TERMINAL_REDIS_NAMESPACE="$namespace" SHADOW_ATTACH_REDIS_PASSWORD="$shadow_password" SHADOW_ATTACH_REDIS_NAMESPACE="$namespace" "$root/redis-acl.sh" >/dev/null 2>&1; then echo 'redis ACL accepted a shared SSH/Shadow namespace' >&2; exit 1; fi
REDIS_ACL_DIR="$tmp/acl" SSH_TERMINAL_REDIS_PASSWORD="$password" SSH_TERMINAL_REDIS_NAMESPACE="$namespace" SHADOW_ATTACH_REDIS_PASSWORD="$shadow_password" SHADOW_ATTACH_REDIS_NAMESPACE="$shadow_namespace" \
  "$root/redis-acl.sh" >/dev/null
test "$(stat -c %a "$acl")" = 440
test "$(stat -c %a "$tmp/acl")" = 750
if REDIS_ACL_DIR="$tmp/invalid" SSH_TERMINAL_REDIS_PASSWORD=short SSH_TERMINAL_REDIS_NAMESPACE="$namespace" \
  "$root/redis-acl.sh" >/dev/null 2>&1; then echo 'redis ACL accepted a weak password' >&2; exit 1; fi

existing="$tmp/existing.env"
printf 'KEEP_ME=preserved\nSSH_TERMINAL_REDIS_PASSWORD=%s\nSSH_TERMINAL_REDIS_NAMESPACE=%s\n' "$password" "$namespace" > "$existing"
"$root/init-redis.sh" "$existing" >/dev/null
grep -Fx 'KEEP_ME=preserved' "$existing" >/dev/null
grep -Fx "SSH_TERMINAL_REDIS_PASSWORD=$password" "$existing" >/dev/null
grep -Fx "SSH_TERMINAL_REDIS_NAMESPACE=$namespace" "$existing" >/dev/null
grep -Eq '^SHADOW_ATTACH_REDIS_PASSWORD=[a-f0-9]{64}$' "$existing"
grep -Fx "SHADOW_ATTACH_REDIS_NAMESPACE=$shadow_namespace" "$existing" >/dev/null
shadow_key="$(sed -n 's/^SHADOW_ATTACH_REDIS_ENCRYPTION_KEY=//p' "$existing")"
test "$(printf '%s' "$shadow_key" | base64 -d | wc -c)" -eq 32
key="$(sed -n 's/^SSH_TERMINAL_REDIS_ENCRYPTION_KEY=//p' "$existing")"
test "$(printf '%s' "$key" | base64 -d | wc -c)" -eq 32
test "$(stat -c %a "$existing")" = 600

fresh="$tmp/fresh.env"
"$root/init.sh" "$fresh" >/dev/null
fresh_password="$(sed -n 's/^SSH_TERMINAL_REDIS_PASSWORD=//p' "$fresh")"
test "${#fresh_password}" -eq 64
fresh_key="$(sed -n 's/^SSH_TERMINAL_REDIS_ENCRYPTION_KEY=//p' "$fresh")"
test "$(printf '%s' "$fresh_key" | base64 -d | wc -c)" -eq 32
fresh_shadow_password="$(sed -n 's/^SHADOW_ATTACH_REDIS_PASSWORD=//p' "$fresh")"
test "${#fresh_shadow_password}" -eq 64
fresh_shadow_key="$(sed -n 's/^SHADOW_ATTACH_REDIS_ENCRYPTION_KEY=//p' "$fresh")"
test "$(printf '%s' "$fresh_shadow_key" | base64 -d | wc -c)" -eq 32
test "$(stat -c %a "$fresh")" = 600

echo 'Compose Redis ACL and secret bootstrap checks passed'
