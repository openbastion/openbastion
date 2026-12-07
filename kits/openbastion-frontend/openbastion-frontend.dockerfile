# syntax=docker/dockerfile:1
# La recette du mixin frontend (ADR-0182) : Node et npm de la CI, posés sur scratch. Le binaire
# node lie la glibc et libstdc++, que la base Debian 13 de la charge « claude » porte.
ARG NODE_VERSION
FROM node:${NODE_VERSION}-bookworm-slim AS build
ARG NODE_VERSION
RUN set -eux; \
    node --version | grep -qx "v${NODE_VERSION}"; \
    mkdir -p /out/usr/local/bin /out/usr/local/lib; \
    cp -a /usr/local/bin/node /out/usr/local/bin/node; \
    cp -a /usr/local/lib/node_modules /out/usr/local/lib/node_modules; \
    ln -s ../lib/node_modules/npm/bin/npm-cli.js /out/usr/local/bin/npm; \
    ln -s ../lib/node_modules/npm/bin/npx-cli.js /out/usr/local/bin/npx; \
    chown -R 0:0 /out

FROM scratch
COPY --from=build /out /
