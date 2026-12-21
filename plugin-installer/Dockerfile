# Build stage
FROM --platform=$BUILDPLATFORM registry.access.redhat.com/ubi10/go-toolset:1.27.5-1797444008@sha256:91eacae433d01c621797f6c07beb86a9ccb4952cf4d839e6c55c71ba2bf2c34e AS builder

ARG TARGETOS=linux
ARG TARGETARCH

# Switch to root for hermetic builds (avoid permission issues)
USER 0

# Use the default go-toolset workdir (has proper permissions for hermetic builds)
WORKDIR /opt/app-root/src

# Copy go mod files first for better layer caching
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY cmd/plugin-fetch/ cmd/plugin-fetch/
COPY cmd/install-dynamic-plugins/ cmd/install-dynamic-plugins/
COPY pkg/ pkg/

# Build static binaries for target platform
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags="-s -w" -o plugin-fetch ./cmd/plugin-fetch/ && \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags="-s -w" -o install-dynamic-plugins ./cmd/install-dynamic-plugins/

# CA certificates stage - install ca-certificates package the Red Hat way
FROM --platform=$BUILDPLATFORM registry.access.redhat.com/ubi10/ubi:10.3-1797496979@sha256:9eb2c13b59afb3323196fce465fdb9a5c36234f6de3cf3c687798f16fe995184 AS certs

RUN dnf install ca-certificates --releasever 10 --setopt=install_weak_deps=0 --nogpgcheck --nodocs -y && \
    dnf clean all && \
    rm -rf /var/cache/* /var/log/*

# Runtime stage - minimal image
FROM registry.access.redhat.com/ubi10/ubi-micro:10.3-1797495513@sha256:1521ee33ad17174d49e378027232eaf0ca114288e4db3a1d9e6a1a73febfd805

# The working directory matches the chart's workingDir and the Operator's
# default deployment config (/opt/app-root/src), and it is where the chart
# mounts dynamic-plugins.yaml, the registry auth (.config/containers) and the
# npm cache (.npm/_cacache).
WORKDIR /opt/app-root/src

# Copy CA certificates from certs stage
COPY --from=certs /etc/pki /etc/pki

# Copy binaries from builder. plugin-fetch remains the default entrypoint;
# install-dynamic-plugins is the Helm-facing Go CLI (reads dynamic-plugins.yaml,
# resolves references, merges plugin config) run at pod startup by the
# install-dynamic-plugins init container.
#
# ./install-dynamic-plugins.sh is the Go CLI itself, placed at the exact
# relative path the chart's unchanged command
# (./install-dynamic-plugins.sh /dynamic-plugins-root) invokes from the
# /opt/app-root/src working directory — the same path that holds the
# TypeScript installer shell script in the RHDH application image (ubi-micro
# has no shell, so the script cannot be a shell wrapper). This single image
# is used both by the Operator and by the Helm chart's default init
# container; there is no separate Helm init image.
COPY --from=builder /opt/app-root/src/plugin-fetch /usr/local/bin/plugin-fetch
COPY --from=builder /opt/app-root/src/install-dynamic-plugins /usr/local/bin/install-dynamic-plugins
COPY --from=builder /opt/app-root/src/install-dynamic-plugins /opt/app-root/src/install-dynamic-plugins.sh

# Default environment variables.
# HOME matches the chart's /opt/app-root/src mount point so the default
# containers auth.json path (~/.config/containers/auth.json) resolves to the
# registry auth file the chart mounts there.
ENV INPUT_FILE=/input/packages.txt \
    OUTPUT_DIR=/dynamic-plugins-root \
    PARALLEL=4 \
    HOME=/opt/app-root/src

USER 1001

ENTRYPOINT ["/usr/local/bin/plugin-fetch"]
