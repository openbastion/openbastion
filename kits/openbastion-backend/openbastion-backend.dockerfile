# syntax=docker/dockerfile:1
# La recette du mixin backend (ADR-0182) : la chaîne Go de la CI, et buf et les greffons protoc
# compilés depuis leurs modules aux versions épinglées, posés sur scratch — une surcouche sans
# base de paquets, qui se pose sur la charge de travail « claude » de sbx (dont le PATH contient
# déjà /usr/local/go/bin et /go/bin).
ARG GO_VERSION
FROM golang:${GO_VERSION}-bookworm AS build
ARG GO_VERSION
ARG BUF_VERSION
ARG PROTOBUF_GO_VERSION
ARG PROTOBUF_GRPC_VERSION
ENV CGO_ENABLED=0 GOBIN=/out/usr/local/bin GOFLAGS=-trimpath
RUN set -eux; \
    go version | grep -q "go${GO_VERSION} "; \
    go install "github.com/bufbuild/buf/cmd/buf@v${BUF_VERSION}"; \
    go install "google.golang.org/protobuf/cmd/protoc-gen-go@v${PROTOBUF_GO_VERSION}"; \
    go install "google.golang.org/grpc/cmd/protoc-gen-go-grpc@v${PROTOBUF_GRPC_VERSION}"; \
    /out/usr/local/bin/buf --version | grep -qx "${BUF_VERSION}"; \
    /out/usr/local/bin/protoc-gen-go --version | grep -q "v${PROTOBUF_GO_VERSION}"; \
    /out/usr/local/bin/protoc-gen-go-grpc --version | grep -q "${PROTOBUF_GRPC_VERSION}"; \
    cp -a /usr/local/go /out/usr/local/go; \
    chown -R 0:0 /out; \
    # GOPATH=/go dans la sandbox : un espace à l'agent (uid 1000), pour go install et le cache.
    mkdir -p /out/go/bin /out/go/pkg/mod; \
    chown -R 1000:1000 /out/go

FROM scratch
COPY --from=build /out /
