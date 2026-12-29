# syntax=docker/dockerfile:1.7
# Development image of the Base44 sandbox stack (deploy/base44/docker-compose.yml) — not a
# deployment image. The `warm` stage only fills the module cache and the build cache so that a
# service's `go run` starts in seconds; nothing of it lands in the final image. Every service
# bind-mounts the repository at /src and runs the CLONED SOURCE, so an edit is picked up by the
# next `go run` (or by restarting the service: Go has no hot reload).
#
# The Protobuf contracts are not generated in git (`make proto-gen`, .gitignore keeps *.pb.go
# out): buf and its two plugins are installed here, and the `proto` service generated the
# packages into the bind-mounted source before the Go services start.
FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS warm
ARG BUF_VERSION=v1.75.0
ARG PROTOBUF_GO_VERSION=v1.36.4
ARG PROTOBUF_GRPC_VERSION=v1.5.1
ENV CGO_ENABLED=0 GOWORK=/src/go.work
RUN GOMODCACHE=/tmp/tool-modcache GOCACHE=/tmp/tool-build-cache go install github.com/bufbuild/buf/cmd/buf@${BUF_VERSION} \
 && GOMODCACHE=/tmp/tool-modcache GOCACHE=/tmp/tool-build-cache go install google.golang.org/protobuf/cmd/protoc-gen-go@${PROTOBUF_GO_VERSION} \
 && GOMODCACHE=/tmp/tool-modcache GOCACHE=/tmp/tool-build-cache go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@${PROTOBUF_GRPC_VERSION} \
 && rm -rf /tmp/tool-modcache /tmp/tool-build-cache
ENV PATH="/go/bin:${PATH}"
WORKDIR /src
COPY . .
# Generate the contracts, then every module of the workspace (go.work) once: the cache is what we
# keep.
RUN set -e; buf generate; for m in $(awk '/^[[:space:]]+\.\//{print $1}' go.work); do echo "warm $m"; (cd "$m" && go build ./...); done

# The preview's VNC target (vnc-target.sh), on the same pinned base. The volumes take the owner of
# the directories they are mounted on, so an unprivileged user can write them.
FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS vnc-target
RUN apk add --no-cache bash openssl tigervnc xterm font-misc-misc \
 && mkdir -p /key /trust && chown 1000:1000 /key /trust
USER 1000:1000

# Build the User Portal with the same pinned Node toolchain as the production frontend image.
# This stage is separate from the Go development image: only its static output is exported below.
FROM node:24-alpine@sha256:deb5d6677935319519001805859a80efb24b45a7e9e291f574809f3b938eba6f AS user-portal-assets
WORKDIR /packages/icons
COPY web/packages/icons/package.json web/packages/icons/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/packages/icons/ ./
RUN npm run build
COPY web/packages/design-tokens/ /packages/design-tokens/
COPY web/packages/ui/ /packages/ui/
COPY web/packages/screen/ /packages/screen/
COPY web/packages/workbench/ /packages/workbench/
COPY web/packages/terminal/ /packages/terminal/
COPY web/packages/auth-ui/ /packages/auth-ui/
WORKDIR /portal
COPY web/user-portal/package.json web/user-portal/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/user-portal/ ./
RUN npm run typecheck && npx vite build --outDir /portal-dist --emptyOutDir

# One-shot exporter: no network, no package installation, unprivileged and read-only at runtime.
FROM node:24-alpine@sha256:deb5d6677935319519001805859a80efb24b45a7e9e291f574809f3b938eba6f AS user-portal-build
COPY --from=user-portal-assets /portal-dist/ /usr/local/share/openbastion/user-portal/
RUN mkdir -p /out && chown 65532:65532 /out
USER 65532:65532
CMD ["sh", "-ec", "rm -rf /out/* /out/.[!.]* /out/..?* && cp -R /usr/local/share/openbastion/user-portal/. /out/"]

FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa
RUN apk add --no-cache bash curl openssl
ENV CGO_ENABLED=0 GOWORK=/src/go.work
COPY --from=warm /go/bin/buf /go/bin/protoc-gen-go /go/bin/protoc-gen-go-grpc /usr/local/bin/
COPY --from=warm /go/pkg/mod /go/pkg/mod
COPY --from=warm /root/.cache/go-build /root/.cache/go-build
WORKDIR /src
# bash provides the TCP healthchecks; curl serves the HTTP healthchecks and seed; openssl is available for local TLS diagnostics.
