# syntax=docker/dockerfile:1
#
# tinytodo-server (ACT 1 of the ChatLoopBackOff "Cedar on Kubernetes" livestream).
# Go HTTP server that embeds the official Cedar Go SDK (github.com/cedar-policy/cedar-go)
# and authorizes in-process — no cedar-agent sidecar. Policies are hot-reloaded from
# CEDAR_POLICIES_PATH (mounted from the cedar-policies ConfigMap).
#
# Multi-arch (amd64+arm64) via Go cross-compilation on the native BUILDPLATFORM —
# no QEMU needed for the build itself. Static CGO-free binary on distroless.
# Image ref must stay matched to deploy/tinytodo-server.yaml:
#   image: ghcr.io/henrikrexed/tinytodo-server:dev   (containerPort 8080)

FROM --platform=$BUILDPLATFORM golang:1.23-alpine AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-mod=mod
# go.mod first so the module download layer caches across source-only changes.
COPY go.mod ./
RUN go mod download
COPY *.go ./
RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/tinytodo-server .

FROM gcr.io/distroless/static:nonroot

LABEL org.opencontainers.image.title="tinytodo-server" \
      org.opencontainers.image.description="Cedar-Go-embedded TinyTodo server (ACT 1 livestream demo)" \
      org.opencontainers.image.source="https://github.com/henrikrexed/ChatloopbackOff-Cedar" \
      org.opencontainers.image.licenses="Apache-2.0"

COPY --from=build /out/tinytodo-server /tinytodo-server

ENV TINYTODO_ADDR=0.0.0.0 \
    TINYTODO_PORT=8080 \
    CEDAR_POLICIES_PATH=/cedar/policies.cedar
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/tinytodo-server"]
