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

# The takeover (ADR-0206) is a third identity: without its password there is none (an installation
# that has not run init-redis.sh), and with it, it shares nothing with SSH or Shadow.
if grep -F 'openbastion-takeover' "$acl" >/dev/null; then echo 'takeover ACL generated without a password' >&2; exit 1; fi
takeover_password="$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')"
takeover_namespace='openbastion:gateway:takeover-attach'
takeover_acl() { # directory, then the takeover's settings
  dir="$1"; shift
  env REDIS_ACL_DIR="$dir" SSH_TERMINAL_REDIS_PASSWORD="$password" SSH_TERMINAL_REDIS_NAMESPACE="$namespace" \
    SHADOW_ATTACH_REDIS_PASSWORD="$shadow_password" SHADOW_ATTACH_REDIS_NAMESPACE="$shadow_namespace" \
    TAKEOVER_ATTACH_REDIS_PASSWORD="$takeover_password" TAKEOVER_ATTACH_REDIS_NAMESPACE="$takeover_namespace" "$@" "$root/redis-acl.sh"
}
takeover_acl "$tmp/acl" TAKEOVER_ATTACH_REDIS_PASSWORD= >/dev/null
if grep -F 'openbastion-takeover' "$acl" >/dev/null; then echo 'takeover ACL generated with an empty password' >&2; exit 1; fi
takeover_acl "$tmp/acl" >/dev/null
test "$(grep -c '^user ' "$acl")" -eq 4
grep -F "user openbastion-takeover on >$takeover_password ~$takeover_namespace:* +ping" "$acl" >/dev/null
# Same store, same commands as Shadow; only the identity, its password and its keys differ.
rights() { sed -n "s/^user $1 on >[^ ]* ~[^ ]* //p" "$acl"; }
test -n "$(rights openbastion-takeover)"
test "$(rights openbastion-takeover)" = "$(rights openbastion-shadow)"
for shared in \
  "TAKEOVER_ATTACH_REDIS_NAMESPACE=$namespace" "TAKEOVER_ATTACH_REDIS_NAMESPACE=$shadow_namespace" \
  "TAKEOVER_ATTACH_REDIS_PASSWORD=$password" "TAKEOVER_ATTACH_REDIS_PASSWORD=$shadow_password" \
  TAKEOVER_ATTACH_REDIS_USERNAME=openbastion TAKEOVER_ATTACH_REDIS_USERNAME=openbastion-shadow; do
  if takeover_acl "$tmp/invalid" "$shared" >/dev/null 2>&1; then echo "redis ACL accepted a takeover sharing ${shared%%=*}" >&2; exit 1; fi
done
for invalid in TAKEOVER_ATTACH_REDIS_PASSWORD=short TAKEOVER_ATTACH_REDIS_PASSWORD=abcd 'TAKEOVER_ATTACH_REDIS_NAMESPACE=* +@all' 'TAKEOVER_ATTACH_REDIS_USERNAME=a b' TAKEOVER_ATTACH_REDIS_NAMESPACE=; do
  if takeover_acl "$tmp/invalid" "$invalid" >/dev/null 2>&1; then echo "redis ACL accepted $invalid" >&2; exit 1; fi
done

# The screens and workbenches (ADR-0241) are a fourth identity, with no right it does not use.
if grep -F 'openbastion-screen' "$acl" >/dev/null; then echo 'screen ACL generated without a password' >&2; exit 1; fi
screen_password="$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')"
screen_namespace='openbastion:gateway:screen-attach'
screen_acl() { dir="$1"; shift; takeover_acl "$dir" SCREEN_ATTACH_REDIS_PASSWORD="$screen_password" SCREEN_ATTACH_REDIS_NAMESPACE="$screen_namespace" "$@"; }
screen_acl "$tmp/acl" >/dev/null
test "$(grep -c '^user ' "$acl")" -eq 5
grep -Fx "user openbastion-screen on >$screen_password ~$screen_namespace:* +ping +get +set +hset +hdel +hgetall +pexpire +pexpireat +incr +time +eval +evalsha +hello +client|setinfo" "$acl" >/dev/null
for refused in \
  "SCREEN_ATTACH_REDIS_NAMESPACE=$namespace" "SCREEN_ATTACH_REDIS_NAMESPACE=$shadow_namespace" "SCREEN_ATTACH_REDIS_NAMESPACE=$takeover_namespace" \
  "SCREEN_ATTACH_REDIS_PASSWORD=$password" "SCREEN_ATTACH_REDIS_PASSWORD=$shadow_password" "SCREEN_ATTACH_REDIS_PASSWORD=$takeover_password" \
  SCREEN_ATTACH_REDIS_USERNAME=openbastion SCREEN_ATTACH_REDIS_USERNAME=openbastion-shadow SCREEN_ATTACH_REDIS_USERNAME=openbastion-takeover \
  SCREEN_ATTACH_REDIS_PASSWORD=abcd 'SCREEN_ATTACH_REDIS_NAMESPACE=* +@all' 'SCREEN_ATTACH_REDIS_USERNAME=a b' SCREEN_ATTACH_REDIS_NAMESPACE=; do
  if screen_acl "$tmp/invalid" "$refused" >/dev/null 2>&1; then echo "redis ACL accepted $refused" >&2; exit 1; fi
done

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
value() { sed -n "s/^$2=//p" "$1"; }
takeover_secrets() { # an env file whose takeover secrets are drawn, and are nobody else's
  value "$1" TAKEOVER_ATTACH_REDIS_PASSWORD | grep -Eq '^[a-f0-9]{64}$'
  test "$(value "$1" TAKEOVER_ATTACH_REDIS_ENCRYPTION_KEY | base64 -d | wc -c)" -eq 32
  test "$(value "$1" TAKEOVER_ATTACH_REDIS_USERNAME)" = openbastion-takeover
  test "$(value "$1" TAKEOVER_ATTACH_REDIS_NAMESPACE)" = "$takeover_namespace"
  test "$(value "$1" SCREEN_ATTACH_REDIS_USERNAME)" = openbastion-screen
  test "$(value "$1" SCREEN_ATTACH_REDIS_NAMESPACE)" = "$screen_namespace"
  for name in PASSWORD ENCRYPTION_KEY; do
    test "$(for who in SSH_TERMINAL SHADOW_ATTACH TAKEOVER_ATTACH SCREEN_ATTACH; do value "$1" "${who}_REDIS_$name"; done | sort -u | wc -l)" -eq 4
  done
}
takeover_secrets "$existing"
# Run again, it changes nothing: neither the values nor their number.
cp "$existing" "$tmp/again.env"
"$root/init-redis.sh" "$tmp/again.env" >/dev/null
cmp "$existing" "$tmp/again.env"
for name in PASSWORD USERNAME NAMESPACE ENCRYPTION_KEY; do
  sed "s|^TAKEOVER_ATTACH_REDIS_$name=.*|TAKEOVER_ATTACH_REDIS_$name=$(value "$existing" "SHADOW_ATTACH_REDIS_$name")|" "$existing" > "$tmp/shared.env"
  if "$root/init-redis.sh" "$tmp/shared.env" >/dev/null 2>&1; then echo "init-redis.sh accepted a takeover sharing Shadow's $name" >&2; exit 1; fi
done
for name in PASSWORD NAMESPACE ENCRYPTION_KEY; do
  sed "s|^TAKEOVER_ATTACH_REDIS_$name=.*|TAKEOVER_ATTACH_REDIS_$name=$(value "$existing" "SSH_TERMINAL_REDIS_$name")|" "$existing" > "$tmp/shared.env"
  if "$root/init-redis.sh" "$tmp/shared.env" >/dev/null 2>&1; then echo "init-redis.sh accepted a takeover sharing the SSH terminal's $name" >&2; exit 1; fi
done
for name in PASSWORD USERNAME NAMESPACE ENCRYPTION_KEY; do
  sed "s|^SCREEN_ATTACH_REDIS_$name=.*|SCREEN_ATTACH_REDIS_$name=$(value "$existing" "TAKEOVER_ATTACH_REDIS_$name")|" "$existing" > "$tmp/shared.env"
  if "$root/init-redis.sh" "$tmp/shared.env" >/dev/null 2>&1; then echo "init-redis.sh accepted screens sharing the takeover's $name" >&2; exit 1; fi
done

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
takeover_secrets "$fresh"

echo 'Compose Redis ACL and secret bootstrap checks passed'
