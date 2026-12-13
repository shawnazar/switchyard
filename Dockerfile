# Builds the manager image (default target) and the fake CLI test image (target fakecli).
# Base images are pinned by digest; Renovate keeps them current.
ARG BASE_IMAGE=docker.io/library/golang:1.26.12-bookworm@sha256:3b99e9aac875be108f84977411858dff8155b1ee26f154a4c025139f7b3353ff
# The builder runs on the build host and cross-compiles, so multi-arch builds need no emulation.
FROM --platform=${BUILDPLATFORM} ${BASE_IMAGE} AS builder
ARG TARGETOS
ARG TARGETARCH

WORKDIR /workspace
# Copy the Go Modules manifests
COPY go.mod go.mod
COPY go.sum go.sum
# cache deps before building and copying source so that we don't need to re-download as much
# and so that source changes don't invalidate our downloaded layer
RUN go mod download

# Copy the Go source (relies on .dockerignore to filter)
COPY . .

# Build
# the GOARCH has no default value to allow the binary to be built according to the host where the command
# was called. For example, if we call make docker-build in a local env which has the Apple Silicon M1 SO
# the docker BUILDPLATFORM arg will be linux/arm64 when for Apple x86 it will be linux/amd64. Therefore,
# by leaving it empty we can ensure that the container and binary shipped on it will have the same platform.
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -a -o manager cmd/main.go
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -a -o fakecli ./cmd/fakecli
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -a -o clone ./cmd/clone
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -a -o entrypoint ./cmd/entrypoint
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -a -o uploader ./cmd/uploader

# Entrypoint for CLI images: holds only the binary. A CLI image copies it in
# (see docs/cli-images.md); switchyard does not redistribute any CLI.
FROM scratch AS entrypoint
COPY --from=builder /workspace/entrypoint /entrypoint

# Clone init container: checks out one commit with the git CLI (ADR 0008).
FROM cgr.dev/chainguard/git@sha256:51d2c18b138513d8c67a0e42112dfbb225e8ab9a687878137b9f1efd741f42c0 AS clone
COPY --from=builder /workspace/clone /usr/local/bin/clone
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/clone"]

# Uploader sidecar: the only container with the S3 credentials.
FROM gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5 AS uploader
COPY --from=builder /workspace/uploader /uploader
USER 65532:65532
ENTRYPOINT ["/uploader"]

# Fake CLI for envtest, e2e and the quickstart. It calls no provider and needs no credentials.
FROM gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5 AS fakecli
WORKDIR /
COPY --from=builder /workspace/fakecli .
USER 65532:65532
ENTRYPOINT ["/fakecli"]

# Use distroless as minimal base image to package the manager binary
# Refer to https://github.com/GoogleContainerTools/distroless for more details
FROM gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5 AS manager
WORKDIR /
COPY --from=builder /workspace/manager .
USER 65532:65532

ENTRYPOINT ["/manager"]
