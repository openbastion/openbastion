#!/bin/sh
# What docker-compose.monitored-hosts.yml needs in an .env from before it (ADR-0251). May run twice.
exec "$(dirname "$0")/add-database-password.sh" host-telemetry "$@"
