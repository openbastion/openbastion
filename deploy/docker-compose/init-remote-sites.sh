#!/bin/sh
# Adds Agent Control's PostgreSQL password to an existing Compose .env (docker-compose.remote-sites.yml, ADR-0250).
# Fresh installations already receive this key from init.sh.
set -eu
if [ "$#" -gt 0 ]; then
  env_file=$1
else
  env_file="$(dirname "$0")/.env"
fi
if [ ! -f "$env_file" ] || [ -L "$env_file" ]; then
  echo "init-remote-sites.sh: expected a regular existing .env file at $env_file" >&2
  exit 1
fi
if grep -q '^PG_PASSWORD_AGENT_CONTROL=' "$env_file"; then
  echo "init-remote-sites.sh: Agent Control database password is already present"
  exit 0
fi
password=$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')
tmp=$env_file.tmp.$$
trap 'rm -f "$tmp"' EXIT HUP INT TERM
cat "$env_file" > "$tmp"
printf '\nPG_PASSWORD_AGENT_CONTROL=%s\n' "$password" >> "$tmp"
chmod 600 "$tmp"
mv "$tmp" "$env_file"
trap - EXIT HUP INT TERM
echo "init-remote-sites.sh: Agent Control database password added to $env_file (mode 0600)"
