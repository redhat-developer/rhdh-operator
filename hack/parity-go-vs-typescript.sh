#!/usr/bin/env bash
# Optional, LOCAL-ONLY parity check: the Go installer (this image) vs the
# genuine, unchanged TypeScript installer that ships in the RHDH application
# image. Installs the same single-layer OCI plugin fixture into each image
# with the chart's unchanged command, the same dynamic-plugins.yaml, the same
# mount targets, and the same working directory, then compares the installed
# payload and the generated backend config. The two installers get separate
# FRESH output directories: this is NOT a reused-volume upgrade test and does
# not claim to be one. A cluster deployment E2E is out of scope for this
# script.
#
# This script is NOT part of CI and is NOT an environment-identical run. The
# fixture and invocations match, but the runtime environments deliberately
# do not:
#
#   Go (plugin-installer image, used by the Operator and the Helm chart)
#     - plain HTTP fixture registry via INSECURE=true
#     - read-only root filesystem; static binary; no shell, no skopeo, no npm
#     - extracts ONLY layers[0] of the OCI artifact (matches the upstream
#       single-layer plugin-image convention)
#     - accepts plain `oci://...` refs (image name becomes the dir) and
#       `oci://...!dir` refs
#     - writes app-config.dynamic-plugins.yaml with sorted keys; leaves an
#       UNLOCKED install-dynamic-plugins.lock behind (pre-existing behavior)
#     - Go OCI fetcher cannot read from a plain-HTTP registry without INSECURE=true
#
#   TypeScript (quay.io/rhdh-community/rhdh:next, unmodified)
#     - requires skopeo + npm in the image (present in the RHDH image)
#     - requires a registries.conf drop-in to talk to a plain-HTTP registry
#       (mounted by this script at /etc/containers/registries.conf.d/fixture.conf)
#     - requires the `!plugin-path` suffix for ALL OCI plugin refs
#     - runs WITHOUT a read-only rootfs here
#     - handles multi-layer OCI artifacts (skopeo copy + tar extraction)
#     - writes dynamic-plugin-config.hash / dynamic-plugin-image.hash next to
#       the payload (not written by the Go installer)
#     - removes the lock file on success
#     - YAML emitted with insertion key order (differs from Go's sorting)
#
# What is compared: the shared fixture (file names + byte-identical payload
# files) and app-config.dynamic-plugins.yaml as a STRUCTURAL YAML comparison
# (parsed and key-sorted via yq before diffing). The check FAILS CLOSED: if a
# file is missing, empty, unreadable, or does not parse, or if anything
# mismatches, the script exits 1. "PARITY CHECK PASSED" is only printed after
# every check succeeded.
#
# Requirements: podman (or docker) with host networking, a local
# docker.io/library/registry:2 image, yq (mikefarah v4) for the structural
# config comparison, and the two installer images available locally. This
# script never pulls, pushes, deletes or retags anything outside its own
# run-scoped fixtures: the fixture registry is a uniquely named, uniquely
# tagged, port-scoped container bound to the first free port in
# PARITY_PORT_BASE..PARITY_PORT_BASE+PARITY_PORT_SPAN (default 5001-5010);
# if none is free the script aborts without touching anything. Cleanup
# removes ONLY this run's container and fixture image; pre-existing user
# containers and images are never touched.
# Files created by the rootless containers may not be removable by this user
# (directory cleanup is best-effort).
#
# Usage:
#   hack/parity-go-vs-typescript.sh <go-image> [ts-image]
# Defaults: ts-image = quay.io/rhdh-community/rhdh:next (must exist locally;
# pull it first if missing). The Go image must also exist locally.

set -euo pipefail

GO_IMAGE="${1:?usage: parity-go-vs-typescript.sh <go-image> [ts-image]}"
TS_IMAGE="${2:-quay.io/rhdh-community/rhdh:next}"
read -ra TOOL <<< "${CONTAINER_TOOL:-podman}"
PORT_BASE="${PARITY_PORT_BASE:-5001}"
PORT_SPAN="${PARITY_PORT_SPAN:-10}"
RUN_ID="rhdh-parity-$$-$(date +%s)"
REPO="parity/my-plugin"

command -v yq >/dev/null 2>&1 || { echo "yq (mikefarah v4) is required for the structural config comparison" >&2; exit 1; }

for img in "$GO_IMAGE" "$TS_IMAGE" "docker.io/library/registry:2"; do
  if ! "${TOOL[@]}" image inspect "$img" >/dev/null 2>&1; then
    echo "missing required local image: $img (pull or build it first; this script never pulls or pushes)" >&2
    exit 1
  fi
done

# Fail-safe cleanup: only this run's registry container and fixture images are
# ever removed. $REG_CTR/$FIXTURE_IMG/$REF are empty until set by this run.
REG_CTR=""
FIXTURE_IMG=""
REF=""
fx="$(mktemp -d)"
trap '
  if [ -n "$REG_CTR" ]; then "${TOOL[@]}" rm -f "$REG_CTR" >/dev/null 2>&1 || true; fi
  for img in "$FIXTURE_IMG" "$REF"; do
    if [ -n "$img" ]; then "${TOOL[@]}" rmi "$img" >/dev/null 2>&1 || true; fi
  done
  rm -rf "$fx" 2>/dev/null || true
' EXIT

mkdir -p "$fx/fixture/my-plugin" "$fx/out-go" "$fx/out-ts"
chmod 777 "$fx/out-go" "$fx/out-ts"
printf '{"name":"@myorg/parity-plugin","version":"1.0.0"}\n' > "$fx/fixture/my-plugin/package.json"
printf 'console.log("parity-plugin loaded")\n' > "$fx/fixture/my-plugin/index.js"
cat > "$fx/fixture/Containerfile" <<'CF'
FROM scratch
LABEL io.backstage.dynamic-packages=my-plugin
COPY my-plugin /my-plugin
CF
# Single-layer image: required by the Go fetcher (layers[0] only).
FIXTURE_IMG="localhost/${RUN_ID}/my-plugin:parity"
"${TOOL[@]}" build --no-cache -t "$FIXTURE_IMG" -f "$fx/fixture/Containerfile" "$fx/fixture" >/dev/null

# Start the fixture registry on the first free host-network port. If the
# port is taken INSIDE the (remote) container network namespace the registry
# exits and we detect it via its running state and logs; nothing is pushed
# anywhere until a verified-running registry exists.
PORT=""
end=$((PORT_BASE + PORT_SPAN - 1))
for p in $(seq "$PORT_BASE" "$end"); do
  ctr="$("${TOOL[@]}" run -d --name "$RUN_ID" --network host -e "REGISTRY_HTTP_ADDR=:$p" docker.io/library/registry:2 2>/dev/null)" || { echo "note: could not start registry on port $p (conflict or capacity); trying next" >&2; continue; }
  ok=0
  for _ in $(seq 1 20); do
    if "${TOOL[@]}" inspect -f '{{.State.Running}}' "$ctr" 2>/dev/null | grep -q true && \
       "${TOOL[@]}" logs "$ctr" 2>&1 | grep -q "listening on"; then
      ok=1
      break
    fi
    sleep 0.5
  done
  if [ "$ok" = 1 ]; then
    PORT="$p"
    REG_CTR="$ctr"
    break
  fi
  echo "note: registry on port $p did not become ready (port conflict); removing it and trying next" >&2
  "${TOOL[@]}" rm -f "$ctr" >/dev/null 2>&1 || true
done
if [ -z "$PORT" ]; then
  echo "no free port for the fixture registry in $PORT_BASE-$end; aborting without touching anything" >&2
  exit 1
fi
echo "fixture registry: container $REG_CTR on host port $PORT (run id $RUN_ID)"

REF="localhost:${PORT}/${REPO}:${RUN_ID}"
"${TOOL[@]}" tag "$FIXTURE_IMG" "$REF"
"${TOOL[@]}" push --tls-verify=false "$REF" >/dev/null

# Same dynamic-plugins.yaml for both. The !plugin-path suffix is REQUIRED by
# the TypeScript installer and accepted unchanged by the Go installer.
cat > "$fx/dynamic-plugins.yaml" <<YAML
plugins:
  - package: oci://localhost:${PORT}/${REPO}:${RUN_ID}!my-plugin
    enabled: true
    pluginConfig:
      parityCheck:
        key: value
YAML
# TypeScript-only: allow the plain-HTTP fixture registry (skopeo).
printf '[[registry]]\nlocation = "localhost:%s"\ninsecure = true\n' "$PORT" > "$fx/registries.conf"

echo "=== Go installer: $GO_IMAGE ==="
"${TOOL[@]}" run --rm --network host --read-only --workdir /opt/app-root/src -e INSECURE=true \
  -v "$fx/dynamic-plugins.yaml:/opt/app-root/src/dynamic-plugins.yaml:ro" \
  -v "$fx/out-go:/dynamic-plugins-root" \
  --entrypoint ./install-dynamic-plugins.sh \
  "$GO_IMAGE" /dynamic-plugins-root

echo
echo "=== TypeScript installer (unchanged): $TS_IMAGE ==="
"${TOOL[@]}" run --rm --network host --workdir /opt/app-root/src \
  -v "$fx/dynamic-plugins.yaml:/opt/app-root/src/dynamic-plugins.yaml:ro" \
  -v "$fx/out-ts:/dynamic-plugins-root" \
  -v "$fx/registries.conf:/etc/containers/registries.conf.d/fixture.conf:ro" \
  --entrypoint ./install-dynamic-plugins.sh \
  "$TS_IMAGE" /dynamic-plugins-root

echo
echo "=== comparison ==="
fail=0

# Structural YAML comparison; fails closed on missing/empty/unreadable/unparseable.
cfg_go="$fx/out-go/app-config.dynamic-plugins.yaml"
cfg_ts="$fx/out-ts/app-config.dynamic-plugins.yaml"
cfg_ok=1
for side in go ts; do
  if [ "$side" = go ]; then cfg="$cfg_go"; else cfg="$cfg_ts"; fi
  if [ ! -e "$cfg" ]; then
    echo "MISSING OUTPUT: $side produced no app-config.dynamic-plugins.yaml at $cfg" >&2
    cfg_ok=0
  elif [ ! -r "$cfg" ]; then
    echo "UNREADABLE OUTPUT: cannot read $cfg" >&2
    cfg_ok=0
  elif [ ! -s "$cfg" ]; then
    echo "EMPTY OUTPUT: $cfg is empty" >&2
    cfg_ok=0
  fi
done
for side in go ts; do
  if [ "$side" = go ]; then cfg="$cfg_go"; side_tag=go; else cfg="$cfg_ts"; side_tag=ts; fi
  [ -e "$cfg" ] && [ -r "$cfg" ] && [ -s "$cfg" ] || continue
  if ! yq -o=json 'sort_keys(..)' "$cfg" > "$fx/app-config.$side_tag.json" 2>"$fx/yq.$side_tag.err"; then
    echo "UNPARSEABLE OUTPUT: $cfg is not valid YAML:" >&2
    cat "$fx/yq.$side_tag.err" >&2
    cfg_ok=0
  fi
done

for f in package.json index.js; do
  if [ ! -f "$fx/out-go/my-plugin/$f" ] || [ ! -f "$fx/out-ts/my-plugin/$f" ]; then
    echo "MISSING PAYLOAD: my-plugin/$f (go: $fx/out-go/my-plugin/$f, ts: $fx/out-ts/my-plugin/$f)" >&2
    fail=1
  elif ! cmp -s "$fx/out-go/my-plugin/$f" "$fx/out-ts/my-plugin/$f"; then
    echo "MISMATCH: my-plugin/$f" >&2
    fail=1
  else
    echo "payload identical: my-plugin/$f"
  fi
done

if [ "$cfg_ok" = 1 ]; then
  if diff "$fx/app-config.go.json" "$fx/app-config.ts.json" > "$fx/app-config.diff"; then
    echo "app-config.dynamic-plugins.yaml identical (structural YAML comparison, key order irrelevant)"
  else
    echo "MISMATCH: app-config.dynamic-plugins.yaml:" >&2
    cat "$fx/app-config.diff" >&2
    fail=1
  fi
else
  fail=1
fi

# Go writes the payload directly from the single layer; the TypeScript
# installer additionally leaves dynamic-plugin-*.hash marker files, so only
# the shared payload files and the merged app-config are compared.

echo
echo "=== expected differences (not failures) ==="
echo "- TypeScript adds dynamic-plugin-config.hash / dynamic-plugin-image.hash; Go does not."
echo "- Go leaves an unlocked install-dynamic-plugins.lock behind; TypeScript removes it."
echo "- YAML key order and formatting may differ between installers (structural comparison used)."
echo "- Fixture registry is plain HTTP and the yaml uses !plugin-path, both required only for a local registry test."

if [ "$fail" -ne 0 ]; then
  echo
  echo "PARITY CHECK FAILED" >&2
  exit 1
fi
echo
echo "PARITY CHECK PASSED: Go and TypeScript installers agree on payload and merged config for the common path"
