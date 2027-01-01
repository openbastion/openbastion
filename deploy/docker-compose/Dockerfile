# syntax=docker/dockerfile:1.7
# One image holds every OpenBastion binary (ADR-0033): the code is built once, and each Compose
# service runs the one it is. Built from the repository root:
#   docker build -f deploy/docker-compose/Dockerfile .

# -- build: every binary, static, from go.work and go.sum ----------------------------------
FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
# Match the CI workspace's resilient module policy inside BuildKit as well: job-level
# environment variables are not inherited by Dockerfile RUN instructions unless declared.
# The pipe separator falls back to direct VCS downloads after any proxy transport error.
ENV CGO_ENABLED=0 GOFLAGS=-trimpath GOPROXY=https://proxy.golang.org|direct
# The generated Protobuf stubs are not in git (docs/development/contributing.md): the image
# generates them, so a clean clone builds. Versions mirror `make proto-tools`.
ARG BUF_VERSION=v1.75.0
ARG PROTOC_GEN_GO_VERSION=v1.36.4
ARG PROTOC_GEN_GO_GRPC_VERSION=v1.5.1
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    GOBIN=/usr/local/bin go install github.com/bufbuild/buf/cmd/buf@${BUF_VERSION} \
 && GOBIN=/usr/local/bin go install google.golang.org/protobuf/cmd/protoc-gen-go@${PROTOC_GEN_GO_VERSION} \
 && GOBIN=/usr/local/bin go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@${PROTOC_GEN_GO_GRPC_VERSION}
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    buf generate
# The version stamped in every binary (ADR-0063): make scan-images and the CI pass VERSION+<commit>,
# or the release; "dev" otherwise (.git is not in the build context).
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    mkdir -p /out && go build -ldflags="-s -w -X github.com/openbastion/openbastion/pkg/buildinfo.Version=${VERSION}" -o /out/ \
      ./services/access/api-gateway/cmd/api-gateway \
      ./services/access/authentication/cmd/authentication \
      ./services/access/authorization/cmd/authorization \
      ./services/access/session-broker/cmd/session-broker \
      ./services/access/workflow-service/cmd/workflow-service \
      ./services/proxy/ssh-proxy/cmd/ssh-proxy \
      ./services/proxy/rdp-vnc-proxy/cmd/rdp-vnc-proxy \
      ./services/proxy/database-proxy/cmd/database-proxy \
      ./services/proxy/kubernetes-proxy/cmd/kubernetes-proxy \
      ./services/proxy/agent-control/cmd/agent-control \
      ./agent/openbastion-agent/cmd/openbastion-agent \
      ./services/vault/target-discovery/cmd/target-discovery \
      ./services/vault/password-vault/cmd/password-vault \
      ./services/recording-audit/audit-service/cmd/audit-service \
      ./services/recording-audit/command-recorder/cmd/command-recorder \
      ./services/recording-audit/host-telemetry/cmd/host-telemetry \
      ./services/recording-audit/video-recorder/cmd/video-recorder \
      ./services/recording-audit/video-recorder/cmd/recording-provisioner \
      ./pkg/mtls/cmd/openbastion-pki \
      ./cli/openbastion-cli \
      ./test/integration/cmd/demo-ssh-target
# The directories the volumes are mounted on, owned by the unprivileged user: an empty named
# volume takes the ownership of the directory it is mounted on.
RUN mkdir -p /rootfs/pki /rootfs/var/lib/openbastion/anchors /rootfs/var/lib/openbastion/archives /rootfs/var/lib/openbastion/agent \
 && chown -R 65532:65532 /rootfs

# -- ui: the Admin UI (ADR-0036) and the User Portal (ADR-0075), built from their lockfiles ----
FROM node:24-alpine@sha256:deb5d6677935319519001805859a80efb24b45a7e9e291f574809f3b938eba6f AS ui
ARG SOURCE_REVISION=unknown
ARG SOURCE_REPOSITORY=https://github.com/openbastion/openbastion
ENV OPENBASTION_SOURCE_REVISION=${SOURCE_REVISION}
ENV OPENBASTION_SOURCE_REPOSITORY=${SOURCE_REPOSITORY}
WORKDIR /packages/icons
COPY web/packages/icons/package.json web/packages/icons/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/packages/icons/ ./
RUN npm run build

# The Admin UI lockfile uses local file: dependencies for the shared frontend packages.
# Keep their source trees at the same relative paths as in the repository build context.
COPY web/packages/design-tokens/ /packages/design-tokens/
COPY web/packages/ui/ /packages/ui/
COPY web/packages/screen/ /packages/screen/
COPY web/packages/workbench/ /packages/workbench/
COPY web/packages/terminal/ /packages/terminal/
COPY web/packages/auth-ui/ /packages/auth-ui/

WORKDIR /ui
COPY web/admin-ui/package.json web/admin-ui/package-lock.json ./
RUN npm ci --no-audit --no-fund
# The takeover's controls (ADR-0206), in both interfaces: absent from the build unless "true".
ARG VITE_SESSION_TAKEOVER_ENABLED=false
ENV VITE_SESSION_TAKEOVER_ENABLED=${VITE_SESSION_TAKEOVER_ENABLED}
COPY web/admin-ui/ ./
RUN npm run build

# The User Portal: same shared packages, its own lockfile, built for /portal/.
WORKDIR /portal
ARG VITE_OPENBASTION_WEB_TERMINAL=false
ARG VITE_OPENBASTION_WEB_SFTP=false
ENV VITE_OPENBASTION_WEB_TERMINAL=${VITE_OPENBASTION_WEB_TERMINAL} \
    VITE_OPENBASTION_WEB_SFTP=${VITE_OPENBASTION_WEB_SFTP}
COPY web/user-portal/package.json web/user-portal/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/user-portal/ ./
RUN npm run build

# -- tools: the build image, with a shell, for the one-off certificate job only -------------
FROM build AS tools
RUN cp /out/openbastion-pki /usr/local/bin/

# -- runtime: no shell, no package manager, not root ------------------------------------------
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab AS runtime
COPY --from=build /out/ /usr/local/bin/
COPY --from=ui /ui/dist/ /usr/local/share/openbastion/admin-ui/
COPY --from=ui /portal/dist/ /usr/local/share/openbastion/user-portal/
COPY --from=build --chown=65532:65532 /rootfs/ /
USER 65532:65532
