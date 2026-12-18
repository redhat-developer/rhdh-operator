# RHDH Plugin Installer

Downloads dynamic plugins from various sources (OCI registries, HTTP, NPM) with integrity verification.

## Overview

A Go-based tool (`plugin-fetch`) that downloads and extracts dynamic plugins to a specified directory. Supports multiple package sources, authentication, and integrity verification.

Source code: `cmd/plugin-fetch/`, `cmd/install-dynamic-plugins/`, `pkg/fetcher/`, `pkg/dpconfig/`, `pkg/installer/`

## Container Image

### Pre-built Image

```
quay.io/rhdh-community/rhdh-plugin-installer:latest
```

This is the reference the repository's publish pipeline uses today (`RELATED_IMAGE_plugin_installer` in the `Makefile` defaults to `:latest` and the `Plugin Installer CI` workflow pushes that default unmodified; `docs/dynamic-plugins.md` documents the same tag). The `:next` tag also exists on quay.io; neither tag's contents are guaranteed by this document — check the image config before relying on it.

The image is based on Red Hat UBI 10 Micro (ubi-micro). Two binaries ship in it once this change merges and a new image is built and published from `main`: `plugin-fetch` (the default entrypoint) and `install-dynamic-plugins`, the Helm-facing Go CLI (reads `dynamic-plugins.yaml`, resolves references, merges plugin config). Until such an image is actually published, no published tag at `rhdh-community/rhdh-plugin-installer` may be assumed to carry the Go CLI.

One image is used by both consumers; there is no second build, push, or name:

- `quay.io/rhdh-community/rhdh-plugin-installer` — consumed by the Operator (dynamic plugins processing re-images the `install-dynamic-plugins` init container to this image and uses its default `plugin-fetch` entrypoint) **and** by the Helm chart as the default image for its `install-dynamic-plugins` init container.

The Helm chart runs the unchanged command `./install-dynamic-plugins.sh /dynamic-plugins-root` with working directory `/opt/app-root/src`. In the `rhdh-plugin-installer` image, `/opt/app-root/src/install-dynamic-plugins.sh` is the Go CLI binary itself (ubi-micro ships no shell, so the path cannot be a shell wrapper script), so the identical command and working directory that invoke the TypeScript installer in the RHDH application image invoke the Go installer here. The image sets `WORKDIR /opt/app-root/src`, `HOME=/opt/app-root/src` (so `~/.config/containers/auth.json` resolves to the registry auth file the chart mounts there) and runs as non-root user `1001`; it installs plugins into `/dynamic-plugins-root` and extracts catalog-index metadata to `/extensions`, matching the chart's volume mounts. It ships no shell — all binaries are static.

> **Release prerequisite.** A Helm chart version whose default `dynamicPlugins.initContainer.image` references `quay.io/rhdh-community/rhdh-plugin-installer:latest` must not ship before an image built from a commit containing the `install-dynamic-plugins` CLI has actually been built and published under that tag from `main` (`make dp-installer-buildx`, or the `Plugin Installer CI` workflow on push to `main`). Older builds of the image lack the CLI, so a successful image pull alone is not sufficient; a default deployment against such a build fails at container start (command not found). Until a compatible image is published, set `dynamicPlugins.initContainer.image` to `main` (see the chart's values documentation) to fall back to the backend image's TypeScript installer.
>
> **`:latest` caching caveat.** `:latest` is a mutable tag and the chart's init container inherits the backend's `image.pullPolicy` (default `IfNotPresent`). Nodes that already pulled an older `:latest` keep it until the next pod start with an updated reference; for that pod start, set `image.pullPolicy: Always` or pin `dynamicPlugins.initContainer.image` to a digest of the compatible build. The chart default is deliberately left as `IfNotPresent`-compatible — do not rely on `:latest` being re-pulled implicitly.

**Local vs. published images.** During local development, images tagged `localhost/rhdh-plugin-installer:*` are local-only artifacts; they are not pushed anywhere and are not interchangeable with published images. Local tags such as `localhost/rhdh-plugin-installer:<unique-tag>` are useful for verifying the chart wiring on a workstation; they are not release pins and the chart default never references them.

**Downstream productization (not yet done).** The downstream product build (`gitlab-rhdh-downstream`, `distgit/containers/rhdh-hub`) currently strips plugin-installer references (see `build/ci/sync-midstream.sh`, "TODO RHIDP-16025 include plugin-installer when productized"), and no `distgit/containers/rhdh-plugin-installer` component exists yet. Downstream consumption is planned work, not a shipped capability; any statements about the RHDH product image containing the Go CLI describe the planned end state, not the current product.

### Building Images

#### Standard Multi-platform Build

Build and push multiplatform image using Docker buildx:

```bash
# Run tests
make dp-installer-test

# Build and push multiplatform image (used by both the Operator and the
# Helm chart's init container)
make dp-installer-buildx

# Or build with custom image name
make dp-installer-buildx RELATED_IMAGE_plugin_installer=myregistry/my-plugin-installer:v1
```

#### Hermetic Build (Local Konflux Simulation)

Test hermetic builds locally using Hermeto before pushing to Konflux:

```bash
# Prerequisites (macOS)
brew install gnu-sed podman

# Add GNU sed to PATH
export PATH="/opt/homebrew/opt/gnu-sed/libexec/gnubin:$PATH"

# Run hermetic build
make dp-installer-hermetic-build

# Clean cache if needed
sudo rm -rf hermeto-cache
```

**What is a hermetic build?**

A hermetic build is a network-isolated, reproducible build where all dependencies are prefetched before the build starts. This ensures:
- **Reproducibility**: Same inputs always produce same outputs
- **Security**: No network access during build prevents supply chain attacks
- **Compliance**: Meets Red Hat security standards for production releases

The hermetic build process:
1. Prefetches dependencies (Go modules, RPMs) using Cachi2
2. Builds container with `--network none` (no internet access)
3. Uses only prefetched dependencies from local cache
4. Validates the build works exactly as it will in Konflux

**Relationship to Konflux:**

The `make dp-installer-hermetic-build` target simulates how Konflux builds containers in production. When the plugin-installer component is productized in the downstream build, Konflux there is expected to:
- Trigger on commits to configured branches
- Prefetch dependencies hermetically
- Build for multiple architectures (amd64, arm64)
- Generate SBOM (Software Bill of Materials)
- Run security scans (Snyk, ClamAV, ACS)
- Sign images with Sigstore

Note: the downstream Konflux component and its publication flow do not exist yet (see "Downstream productization" above). The upstream workflow in this repository (`.github/workflows/plugin-installer.yaml`) builds multi-platform images and, on pushes to `main`, publishes to the registry configured in `vars.REGISTRY` (referenced upstream as `quay.io/rhdh-community/rhdh-plugin-installer`). A `quay.io/rhdh/rhdh-plugin-installer-rhel10` product image is only a planned possibility of that downstream productization; nothing is published there today.

Testing locally with hermetic builds helps catch issues before they appear in Konflux CI.

## Usage

```bash
plugin-fetch
```

All configuration is via environment variables.

### Environment Variables

| Variable | Default | Description |
|----------|---------|-------------|
| `INPUT_FILE` | `/input/packages.txt` | File containing plugin URLs (one per line) |
| `OUTPUT_DIR` | `/dynamic-plugins-root` | Directory to install plugins |
| `LOCK_FILE` | `/dynamic-plugins-root/install-dynamic-plugins.lock` | Lock file path. The output directory is created and the lock acquired before the package list is read, and held until the optional catalog metadata extraction finishes. |
| `PARALLEL` | `4` | Number of parallel downloads |
| `NPM_REGISTRY` | `https://registry.npmjs.org` | NPM registry URL |
| `NPM_AUTH_TOKEN` | | NPM authentication token |
| `NPM_CONFIG_USERCONFIG` | `~/.npmrc` | Path to .npmrc file |
| `SKIP_INTEGRITY_CHECK` | `false` | Skip integrity verification |
| `DOCKER_CONFIG` | | Path to docker config.json for OCI registry auth |
| `CA_FILE` | | Path to CA certificate file for TLS |
| `INSECURE` | `false` | Enable plain HTTP protocol for registries. WARNING: Exposes credentials in plain text. |
| `SKIP_TLS_VERIFY` | `false` | Skip TLS certificate verification for HTTPS registries (connection remains encrypted) |
| `PLUGIN_MODE` | `true` | Enable plugin mode: validate annotation and extract plugin subdirectory |
| `CATALOG_INDEX_IMAGE` | | OCI image containing catalog-entities for Extensions UI |
| `CATALOG_ENTITIES_EXTRACT_DIR` | `/tmp/extensions` | Directory for extracted catalog entities |

## Input File Format

One plugin per line. Comments (`#`) and empty lines are ignored.

```
# Format: url [integrity]
# Integrity is optional (sha512-..., sha384-..., or sha256-...)

# OCI registry (integrity ignored - digest in URL provides verification)
oci://ghcr.io/backstage/plugins/catalog@sha256:abc123...

# HTTP with integrity
https://example.com/plugin.tgz sha512-K3mCHKQ9sVh8o2F...

# NPM scoped package
@backstage/plugin-catalog@1.10.0

# NPM scoped package with integrity (overrides registry)
@backstage/plugin-techdocs@1.8.0 sha512-abc123...

# NPM unscoped package (requires @npm: prefix)
@npm:is-odd@3.0.1
```

## Supported URL Formats

### OCI Registry (`oci://`)

Downloads from OCI-compliant registries (GHCR, Quay, Docker Hub, etc.).

```
oci://ghcr.io/org/repo/plugin@sha256:abc123...
oci://quay.io/namespace/plugin:tag
```

**Auth:** Set `DOCKER_CONFIG` to path of docker config.json for private registries.

### HTTP/HTTPS

Downloads tarballs via HTTP(S).

```
https://example.com/plugin-1.0.0.tgz
https://registry.example.com/packages/plugin.tar.gz
```

**Integrity:** Optional. If provided, verifies SHA hash before extraction.

### NPM Packages

Downloads from NPM registry (or private registry via .npmrc).

```
# Scoped packages (start with @)
@backstage/plugin-catalog
@backstage/plugin-catalog@1.10.0

# Unscoped packages (require @npm: prefix)
@npm:lodash
@npm:is-odd@3.0.1
```

**Features:**
- Reads registry URL and auth token from `.npmrc`
- Supports scoped packages directly (`@scope/package`)
- Supports unscoped packages with `@npm:` prefix
- Resolves `latest` version if not specified
- Verifies integrity (from registry or user-provided)

### Local Directory (`file:` protocol)

Copies from local filesystem directory.

```
# Absolute paths
file:/path/to/plugin
file:///path/to/plugin    # also valid (empty authority)

# Relative paths
file:./path/to/plugin     # explicit relative
file:path/to/plugin       # also relative
```

**Note:** Bare relative paths (`./path`) without `file:` prefix are not supported.

## NPM Configuration

The script reads NPM configuration from `.npmrc`:

```ini
# ~/.npmrc
registry=https://npm.private.com
//npm.private.com/:_authToken=your_token_here
```

Environment variables can override:
```bash
NPM_REGISTRY=https://npm.example.com \
NPM_AUTH_TOKEN=secret_token \
plugin-fetch
```

## Catalog Index (Extensions UI)

When `CATALOG_INDEX_IMAGE` is set, catalog entities are extracted from the OCI image:

```bash
CATALOG_INDEX_IMAGE=quay.io/rhdh/plugin-catalog-index:1.10 \
CATALOG_ENTITIES_EXTRACT_DIR=/extensions \
plugin-fetch
```

Looks for `catalog-entities/extensions` in the image layers and copies them to `CATALOG_ENTITIES_EXTRACT_DIR/catalog-entities`.

## Integrity Verification

Packages can be verified using SHA-256, SHA-384, or SHA-512 hashes.

**Format:** `algorithm-base64hash` (e.g., `sha512-K3mCHKQ9sVh8o2F...`)

**Behavior:**
- **HTTP:** Uses provided integrity or skips verification
- **NPM:** Uses provided integrity, falls back to registry's integrity
- **OCI:** Uses digest in URL (integrity field ignored)

**Skip verification:**
```bash
SKIP_INTEGRITY_CHECK=true plugin-fetch
```

## Lock Management

A lock file prevents concurrent installations:

- **Lock file:** `<output_dir>/install-dynamic-plugins.lock`
- **Stale lock detection:** Automatically removes locks from dead processes
- **Graceful shutdown:** Releases lock on exit (normal, error, or signal)

## Signal Handling

- **SIGTERM/SIGINT:** Triggers graceful shutdown, cancels in-flight downloads
- **SIGKILL:** Cannot be trapped; stale lock is cleaned up on next run

## Examples

### Basic Usage

```bash
# Download plugins from packages.txt to ./plugins
INPUT_FILE=packages.txt OUTPUT_DIR=./plugins plugin-fetch

# Use 8 parallel downloads
PARALLEL=8 plugin-fetch
```

### Private NPM Registry

```bash
NPM_REGISTRY=https://npm.mycompany.com \
NPM_AUTH_TOKEN=secret123 \
plugin-fetch
```

### Private OCI Registry

```bash
DOCKER_CONFIG=/path/to/docker/config.json \
plugin-fetch
```

### Private OCI Registry with Custom CA

For registries using self-signed or private CA certificates:

```bash
DOCKER_CONFIG=/path/to/config.json \
CA_FILE=/path/to/ca.crt \
plugin-fetch
```

**docker config.json format:**
```json
{
  "auths": {
    "registry.example.com": {
      "auth": "dXNlcm5hbWU6cGFzc3dvcmQ="
    }
  }
}
```

The `auth` field is base64-encoded `username:password`.

**Kubernetes deployment example:**

Mount secrets and set env vars in the init container:
```yaml
env:
  - name: DOCKER_CONFIG
    value: /run/secrets/registry/config.json
  - name: CA_FILE
    value: /run/secrets/registry-ca/ca.crt
volumeMounts:
  - name: registry-auth
    mountPath: /run/secrets/registry
    readOnly: true
  - name: registry-ca
    mountPath: /run/secrets/registry-ca
    readOnly: true
```

See [Backstage CR configuration](../docs/configuration.md) for how to configure this via the operator.

### Container Usage

```bash
docker run -v $(pwd)/packages.txt:/input/packages.txt \
           -v $(pwd)/plugins:/dynamic-plugins-root \
           quay.io/rhdh-community/rhdh-plugin-installer:latest
```

## Testing

Tests are provided in Go for the fetcher package, the plugin-fetch command, and the Helm-facing `install-dynamic-plugins` CLI (including the shared packages it uses). An image-level contract test additionally verifies the built image itself: see `hack/plugin-installer-image-contract.sh` (run in CI as part of the `Plugin Installer CI` workflow), which checks the non-root user, the chart's exact command with a real plugin payload, the generated backend config, a read-only root filesystem, and the `plugin-fetch` entrypoint.

```bash
# Image contract test against a locally built image
make dp-installer-test
docker build -f plugin-installer/Dockerfile -t plugin-installer:verify .
CONTAINER_TOOL=podman hack/plugin-installer-image-contract.sh plugin-installer:verify
```

### Optional Go-vs-TypeScript Parity Check (not in CI)

`hack/parity-go-vs-typescript.sh [CONTAINER_TOOL=podman] <go-image> [ts-image]` installs the same single-layer OCI plugin fixture with the chart's unchanged command and working directory into each image — the same dynamic-plugins.yaml and the same mount targets — and compares the installed payload (byte-identical files) and `app-config.dynamic-plugins.yaml` (parsed structural YAML comparison via yq, key order irrelevant). It exists to make the Go↔TypeScript equivalence runs reproducible; it is intentionally not environment-identical between the two images and does not try to be — the script header enumerates the exact differences (Go: `INSECURE=true` for the plain-HTTP fixture registry, read-only rootfs, single-layer-only extraction, sorted YAML keys, leaves an unlocked lock file; TypeScript: requires `!plugin-path` refs and a mounted `registries.conf` drop-in for plain HTTP, multi-layer support, writes `dynamic-plugin-*.hash`, removes the lock file, insertion-ordered YAML keys). The two installers use separate FRESH output directories: this is not a reused-volume upgrade test and does not claim to be one; cluster deployment E2E is out of scope for the script. The check fails closed: missing, empty, unreadable, unparseable, or mismatching output fails the run (`PARITY CHECK FAILED`, exit 1) — it never skips a comparison silently. A passing run proves functional agreement on the common path only, not installer interchangeability in general. The TypeScript image must already exist locally (e.g., `quay.io/rhdh-community/rhdh:next`); the script never pulls or pushes; its fixture registry is a run-scoped, uniquely named/tagged container on a unique host port and is removed again (together with the fixture image it built) — pre-existing user containers and images are never touched.

```bash
CONTAINER_TOOL=podman hack/parity-go-vs-typescript.sh localhost/rhdh-plugin-installer:build-arm64-… quay.io/rhdh-community/rhdh:next
```

### Run Tests

```bash
make dp-installer-test
```

This runs:
- `pkg/fetcher/` unit tests (NPM parsing, OCI options, extraction, integrity)
- `cmd/plugin-fetch/` integration tests (real NPM/OCI downloads)
- `cmd/install-dynamic-plugins/` tests (end-to-end CLI behavior against a local in-memory OCI fixture: input loading, reference resolution, config merge, install loop, catalog indexes)
- `pkg/installer/` tests (shared install loop: lock, naming, reuse behavior)
- `pkg/dpconfig/` tests (shared resolver and config merger: OCI defaults, ref:// entries, pluginConfig merge, Helm baseline fixtures)

All of the above also run in CI on changes touching the plugin-installer inputs (`.github/workflows/plugin-installer.yaml`); a failure there blocks the image verification job.

### Test Coverage

| Package | Tests |
|---------|-------|
| `pkg/fetcher/npm_test.go` | NPM package parsing, .npmrc parsing, integrity verification |
| `pkg/fetcher/oci_test.go` | OCI options, docker config, keychain resolution |
| `pkg/fetcher/http_test.go` | HTTP fetcher, tarball detection |
| `pkg/fetcher/local_test.go` | Local file/directory copying, file: protocol |
| `pkg/fetcher/extract_test.go` | Tar extraction, path traversal protection, size limits |
| `cmd/plugin-fetch/integration_test.go` | Real NPM/OCI downloads, routing |
| `cmd/plugin-fetch/lock_test.go` | Install lock acquisition and stale-lock handling |
| `cmd/install-dynamic-plugins/main_test.go` | CLI end to end against a local OCI fixture: includes, ref:// resolution, config merge, outputs |
| `cmd/install-dynamic-plugins/fixture_test.go` | In-memory OCI registry fixture shared by the CLI tests |
| `cmd/install-dynamic-plugins/extra_catalog_test.go` | Extra catalog indexes: parsing, naming, metadata-only handling |
| `pkg/installer/` | Shared install loop used by plugin-fetch and the CLI |
| `pkg/dpconfig/` | Shared resolver/merger and Helm baseline fixtures (`helm-go-baseline-*.yaml`, `helm-go-baseline-packages.txt`) |

## Exit Codes

| Code | Description |
|------|-------------|
| 0 | Success |
| 1 | Error (missing input file, download failure, etc.) |

## Troubleshooting

### "failed to fetch package metadata"

Check NPM registry accessibility:
```bash
curl -sL https://registry.npmjs.org/is-odd | head -100
```

### "integrity verification failed"

The downloaded file doesn't match the expected hash. Verify the integrity string is correct or set `SKIP_INTEGRITY_CHECK=true`.

### "x509: certificate signed by unknown authority"

For private OCI registries with self-signed certificates:
- **Recommended**: Set `CA_FILE` to the CA certificate path
- **Alternative**: Set `SKIP_TLS_VERIFY=true` to skip certificate verification (not recommended for production)
  - Connection remains encrypted (HTTPS)
  - Only certificate validation is skipped

### Plain HTTP Registry Support

For registries that only support plain HTTP (not HTTPS):
- Set `INSECURE=true` to enable plain HTTP protocol
- **WARNING**: Credentials are transmitted in plain text
- Only use for trusted internal networks or development environments

### Lock file issues

If the process was killed (SIGKILL), a stale lock may remain. Stale locks are auto-detected and removed, but you can manually remove:
```bash
rm -f /dynamic-plugins-root/install-dynamic-plugins.lock
```
