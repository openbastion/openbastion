#!/bin/sh
# Build the dedicated Redis ACL file for the Gateway's ephemeral SSH Web attach registry.
set -eu
umask 077
acl_dir="${REDIS_ACL_DIR:-/acl}"
username="${SSH_TERMINAL_REDIS_USERNAME:-openbastion}"
password="${SSH_TERMINAL_REDIS_PASSWORD:-}"
if [ -z "$password" ] && [ -n "${SSH_TERMINAL_REDIS_CLIENT_FILE:-}" ]; then
  password="$(cat "$SSH_TERMINAL_REDIS_CLIENT_FILE")"
fi
: "${password:?SSH_TERMINAL_REDIS_PASSWORD or SSH_TERMINAL_REDIS_CLIENT_FILE is required}"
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
# Shadow tickets use a separate ACL identity, key namespace and AES key.
if [ -n "${SHADOW_ATTACH_REDIS_PASSWORD:-}" ] || [ -n "${SHADOW_ATTACH_REDIS_NAMESPACE:-}" ]; then
  shadow_username="${SHADOW_ATTACH_REDIS_USERNAME:-openbastion-shadow}"
  shadow_password="${SHADOW_ATTACH_REDIS_PASSWORD:-}"
  if [ -z "$shadow_password" ] && [ -n "${SHADOW_ATTACH_REDIS_CLIENT_FILE:-}" ]; then
    shadow_password="$(cat "$SHADOW_ATTACH_REDIS_CLIENT_FILE")"
  fi
  : "${shadow_password:?SHADOW_ATTACH_REDIS_PASSWORD or SHADOW_ATTACH_REDIS_CLIENT_FILE is required}"
  shadow_namespace="${SHADOW_ATTACH_REDIS_NAMESPACE:?SHADOW_ATTACH_REDIS_NAMESPACE is required}"
  case "$shadow_username" in *[!a-zA-Z0-9_-]*|'') echo "redis-acl: invalid Shadow username" >&2; exit 1 ;; esac
  case "$shadow_namespace" in *[!a-zA-Z0-9:_-]*|'') echo "redis-acl: invalid Shadow namespace" >&2; exit 1 ;; esac
  case "$shadow_password" in *[!a-fA-F0-9]*|'') echo "redis-acl: Shadow password must be a non-empty hex secret" >&2; exit 1 ;; esac
  if [ "${#shadow_password}" -ne 64 ]; then echo "redis-acl: Shadow password must contain exactly 32 random bytes encoded as hex" >&2; exit 1; fi
  if [ "$shadow_username" = "$username" ] || [ "$shadow_namespace" = "$namespace" ] || [ "$shadow_password" = "$password" ]; then echo "redis-acl: Shadow ACL identity, password and namespace must be isolated from SSH terminal" >&2; exit 1; fi
  printf 'user %s on >%s ~%s:* +ping +get +set +hget +hset +hdel +hexists +exists +pexpire +pexpireat +incr +time +eval +evalsha +hello +client|setinfo\n' \
    "$shadow_username" "$shadow_password" "$shadow_namespace" >> "$tmp"
fi
# Takeover tickets (ADR-0206) let their holder type in someone else's session: a third identity, its
# own namespace and AES key. No password, no identity: the takeover is off, or init-redis.sh has not run.
if [ -n "${TAKEOVER_ATTACH_REDIS_PASSWORD:-}" ] || [ -n "${TAKEOVER_ATTACH_REDIS_CLIENT_FILE:-}" ]; then
  takeover_username="${TAKEOVER_ATTACH_REDIS_USERNAME:-openbastion-takeover}"
  takeover_password="${TAKEOVER_ATTACH_REDIS_PASSWORD:-}"
  if [ -z "$takeover_password" ]; then takeover_password="$(cat "$TAKEOVER_ATTACH_REDIS_CLIENT_FILE")"; fi
  takeover_namespace="${TAKEOVER_ATTACH_REDIS_NAMESPACE:?TAKEOVER_ATTACH_REDIS_NAMESPACE is required}"
  case "$takeover_username" in *[!a-zA-Z0-9_-]*|'') echo "redis-acl: invalid takeover username" >&2; exit 1 ;; esac
  case "$takeover_namespace" in *[!a-zA-Z0-9:_-]*|'') echo "redis-acl: invalid takeover namespace" >&2; exit 1 ;; esac
  case "$takeover_password" in *[!a-fA-F0-9]*|'') echo "redis-acl: takeover password must be a non-empty hex secret" >&2; exit 1 ;; esac
  if [ "${#takeover_password}" -ne 64 ]; then echo "redis-acl: takeover password must contain exactly 32 random bytes encoded as hex" >&2; exit 1; fi
  for taken in "$username" "$namespace" "$password" "${shadow_username:-}" "${shadow_namespace:-}" "${shadow_password:-}"; do
    if [ "$takeover_username" = "$taken" ] || [ "$takeover_namespace" = "$taken" ] || [ "$takeover_password" = "$taken" ]; then
      echo "redis-acl: takeover ACL identity, password and namespace must be isolated from SSH terminal and Shadow" >&2; exit 1
    fi
  done
  printf 'user %s on >%s ~%s:* +ping +get +set +hget +hset +hdel +hexists +exists +pexpire +pexpireat +incr +time +eval +evalsha +hello +client|setinfo\n' \
    "$takeover_username" "$takeover_password" "$takeover_namespace" >> "$tmp"
fi
# Screens and database workbenches, when several Gateways share them (ADR-0241): a fourth identity.
if [ -n "${SCREEN_ATTACH_REDIS_PASSWORD:-}" ] || [ -n "${SCREEN_ATTACH_REDIS_CLIENT_FILE:-}" ]; then
  screen_username="${SCREEN_ATTACH_REDIS_USERNAME:-openbastion-screen}"
  screen_password="${SCREEN_ATTACH_REDIS_PASSWORD:-}"
  if [ -z "$screen_password" ]; then screen_password="$(cat "$SCREEN_ATTACH_REDIS_CLIENT_FILE")"; fi
  screen_namespace="${SCREEN_ATTACH_REDIS_NAMESPACE:?SCREEN_ATTACH_REDIS_NAMESPACE is required}"
  case "$screen_username" in *[!a-zA-Z0-9_-]*|'') echo "redis-acl: invalid screen username" >&2; exit 1 ;; esac
  case "$screen_namespace" in *[!a-zA-Z0-9:_-]*|'') echo "redis-acl: invalid screen namespace" >&2; exit 1 ;; esac
  case "$screen_password" in *[!a-fA-F0-9]*|'') echo "redis-acl: screen password must be a non-empty hex secret" >&2; exit 1 ;; esac
  if [ "${#screen_password}" -ne 64 ]; then echo "redis-acl: screen password must contain exactly 32 random bytes encoded as hex" >&2; exit 1; fi
  for taken in "$username" "$namespace" "$password" "${shadow_username:-}" "${shadow_namespace:-}" "${shadow_password:-}" "${takeover_username:-}" "${takeover_namespace:-}" "${takeover_password:-}"; do
    if [ "$screen_username" = "$taken" ] || [ "$screen_namespace" = "$taken" ] || [ "$screen_password" = "$taken" ]; then
      echo "redis-acl: screen ACL identity, password and namespace must be isolated from the other registries" >&2; exit 1
    fi
  done
  printf 'user %s on >%s ~%s:* +ping +get +set +hset +hdel +hgetall +pexpire +pexpireat +incr +time +eval +evalsha +hello +client|setinfo\n' \
    "$screen_username" "$screen_password" "$screen_namespace" >> "$tmp"
fi
chmod 0440 "$tmp"
if [ "$(id -u)" -eq 0 ]; then chown 0:1000 "$tmp"; fi
mv -f "$tmp" "$acl_dir/users.acl"
if [ "$(id -u)" -eq 0 ]; then chown 0:1000 "$acl_dir"; fi
chmod 0750 "$acl_dir"
trap - EXIT HUP INT TERM
echo "redis-acl: dedicated Gateway identities generated for SSH and the configured Shadow and takeover namespaces"
