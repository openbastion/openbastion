#!/bin/sh
# Unit checks for the Compose Redis ACL and secret bootstrap scripts.
set -eu
root="$(CDPATH= cd -- "$(dirname "$0")" && pwd)"
tmp="$(mktemp -d)"
cleanup() { chmod 700 "$tmp/acl" 2>/dev/null || true; rm -rf "$tmp"; }
trap cleanup EXIT HUP INT TERM
password="$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')"
namespace='openbastion:gateway:ssh-terminal'
REDIS_ACL_DIR="$tmp/acl" SSH_TERMINAL_REDIS_PASSWORD="$password" SSH_TERMINAL_REDIS_NAMESPACE="$namespace" \
  "$root/redis-acl.sh" >/dev/null
acl="$tmp/acl/users.acl"
test -f "$acl"
test "$(stat -c %a "$acl")" = 440
test "$(stat -c %a "$tmp/acl")" = 750
grep -Fx 'user default off' "$acl" >/dev/null
grep -F "user openbastion on >$password ~$namespace:* &$namespace:revocations" "$acl" >/dev/null
if grep -F '+@all' "$acl" >/dev/null; then echo 'redis ACL unexpectedly grants all commands' >&2; exit 1; fi
REDIS_ACL_DIR="$tmp/acl" SSH_TERMINAL_REDIS_PASSWORD="$password" SSH_TERMINAL_REDIS_NAMESPACE="$namespace" \
  "$root/redis-acl.sh" >/dev/null
test "$(stat -c %a "$acl")" = 440
test "$(stat -c %a "$tmp/acl")" = 750
if REDIS_ACL_DIR="$tmp/invalid" SSH_TERMINAL_REDIS_PASSWORD=short SSH_TERMINAL_REDIS_NAMESPACE="$namespace" \
  "$root/redis-acl.sh" >/dev/null 2>&1; then echo 'redis ACL accepted a weak password' >&2; exit 1; fi

existing="$tmp/existing.env"
printf 'KEEP_ME=preserved\nSSH_TERMINAL_REDIS_PASSWORD=%s\n' "$password" > "$existing"
"$root/init-redis.sh" "$existing" >/dev/null
grep -Fx 'KEEP_ME=preserved' "$existing" >/dev/null
grep -Fx "SSH_TERMINAL_REDIS_PASSWORD=$password" "$existing" >/dev/null
grep -Fx "SSH_TERMINAL_REDIS_NAMESPACE=$namespace" "$existing" >/dev/null
key="$(sed -n 's/^SSH_TERMINAL_REDIS_ENCRYPTION_KEY=//p' "$existing")"
test "$(printf '%s' "$key" | base64 -d | wc -c)" -eq 32
test "$(stat -c %a "$existing")" = 600

fresh="$tmp/fresh.env"
"$root/init.sh" "$fresh" >/dev/null
fresh_password="$(sed -n 's/^SSH_TERMINAL_REDIS_PASSWORD=//p' "$fresh")"
test "${#fresh_password}" -eq 64
fresh_key="$(sed -n 's/^SSH_TERMINAL_REDIS_ENCRYPTION_KEY=//p' "$fresh")"
test "$(printf '%s' "$fresh_key" | base64 -d | wc -c)" -eq 32
test "$(stat -c %a "$fresh")" = 600

echo 'Compose Redis ACL and secret bootstrap checks passed'
