#!/usr/bin/env bash
# The real SQL Servers the database workbench is tested against (ADR-0237): Microsoft's own images, of
# the oldest version still maintained and of the last. They are test targets, under Microsoft's
# licence: they are never built into nor distributed with OpenBastion.
set -euo pipefail
for version in 2019 2025; do docker pull --quiet "mcr.microsoft.com/mssql/server:$version-latest" & done
wait -n
wait -n
for version in 2019 2025; do docker tag "mcr.microsoft.com/mssql/server:$version-latest" "mcr.microsoft.com/mssql/server:$version"; done
docker image ls mcr.microsoft.com/mssql/server
