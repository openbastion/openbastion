#!/bin/sh
# Adds the PostgreSQL password of a service that came after the first installations to an existing Compose .env.
# Fresh installations already receive it from init.sh.
#   add-database-password.sh <service> [<env file>]
set -eu
service=${1:?service}
key=PG_PASSWORD_$(printf %s "$service" | tr a-z- A-Z_)
if [ "$#" -gt 1 ]; then
  env_file=$2
else
  env_file="$(dirname "$0")/.env"
fi
if [ ! -f "$env_file" ] || [ -L "$env_file" ]; then
  echo "add-database-password.sh: expected a regular existing .env file at $env_file" >&2
  exit 1
fi
if grep -q "^$key=" "$env_file"; then
  echo "add-database-password.sh: the database password of $service is already present"
  exit 0
fi
password=$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')
tmp=$env_file.tmp.$$
trap 'rm -f "$tmp"' EXIT HUP INT TERM
cat "$env_file" > "$tmp"
printf '\n%s=%s\n' "$key" "$password" >> "$tmp"
chmod 600 "$tmp"
mv "$tmp" "$env_file"
trap - EXIT HUP INT TERM
echo "add-database-password.sh: the database password of $service is added to $env_file (mode 0600)"
