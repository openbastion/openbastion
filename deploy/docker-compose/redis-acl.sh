#!/bin/sh
# Build the dedicated Redis ACL file for the Gateway's ephemeral SSH Web attach registry.
set -eu
umask 077
acl_dir="${REDIS_ACL_DIR:-/acl}"
username="${SSH_TERMINAL_REDIS_USERNAME:-openbastion}"
password="${SSH_TERMINAL_REDIS_PASSWORD:?SSH_TERMINAL_REDIS_PASSWORD is required}"
namespace="${SSH_TERMINAL_REDIS_NAMESPACE:-openbastion:gateway:ssh-terminal}"
case "$username" in *[!a-zA-Z0-9_-]*|'') echo "redis-acl: invalid username" >&2; exit 1 ;; esac
case "$namespace" in *[!a-zA-Z0-9:_-]*|'') echo "redis-acl: invalid namespace" >&2; exit 1 ;; esac
case "$password" in *[!a-fA-F0-9]*|'') echo "redis-acl: password must be a non-empty hex secret" >&2; exit 1 ;; esac
if [ "${#password}" -ne 64 ]; then echo "redis-acl: password must contain exactly 32 random bytes encoded as hex" >&2; exit 1; fi
mkdir -p "$acl_dir"
tmp="$(mktemp "$acl_dir/users.acl.XXXXXX")"
trap 'rm -f "$tmp"' EXIT HUP INT TERM
printf 'user default off\nuser %s on >%s ~%s:* &%s:revocations +ping +get +set +hset +hget +hdel +exists +pexpire +pttl +incr +zadd +zcard +zscore +zrangebyscore +zrem +zremrangebyscore +sadd +smembers +srem +del +time +eval +evalsha +publish +subscribe +hello +client|setinfo\n' \
  "$username" "$password" "$namespace" "$namespace" > "$tmp"
chmod 0440 "$tmp"
if [ "$(id -u)" -eq 0 ]; then chown 0:1000 "$tmp"; fi
mv -f "$tmp" "$acl_dir/users.acl"
if [ "$(id -u)" -eq 0 ]; then chown 0:1000 "$acl_dir"; fi
chmod 0750 "$acl_dir"
trap - EXIT HUP INT TERM
echo "redis-acl: dedicated Gateway identity generated for namespace $namespace"
