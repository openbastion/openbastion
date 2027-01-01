#!/bin/sh
# What docker-compose.remote-sites.yml needs in an .env from before it (ADR-0250). May run twice.
exec "$(dirname "$0")/add-database-password.sh" agent-control "$@"
