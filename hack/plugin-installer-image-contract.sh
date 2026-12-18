#!/usr/bin/env bash
# Image contract test for the plugin-installer image (also published as
# rhdh-helm-chart-init for the Helm chart's install-dynamic-plugins init
# container).
#
# Verifies, using the exact command the Helm chart runs
# (./install-dynamic-plugins.sh /dynamic-plugins-root with working directory
# /opt/app-root/src):
#   1. the image runs as a non-root user (1001),
#   2. the command exists at that exact relative path and executes,
#   3. a real plugin payload (file: URL) is installed end to end,
#   4. the generated app-config.dynamic-plugins.yaml contains the
#      dynamicPlugins.rootDirectory setting and the merged pluginConfig fragment,
#   5. the filesystem can be read-only (the chart sets readOnlyRootFilesystem),
#   6. the plugin-fetch entrypoint (Operator path) still works.
#
# Usage: hack/plugin-installer-image-contract.sh <image>
# Set CONTAINER_TOOL (may include arguments, e.g. CONTAINER_TOOL="podman --connection hal2") to use podman instead of docker.

set -euo pipefail

IMAGE="${1:?usage: plugin-installer-image-contract.sh <image>}"
read -ra TOOL <<< "${CONTAINER_TOOL:-docker}"

root="$(mktemp -d)"
# Best-effort cleanup: on remote/rootless container runtimes the payload files
# may be owned by the container uid and unremovable by this user.
trap 'rm -rf "$root" 2>/dev/null || true' EXIT

echo "==> image user is non-root"
user="$("${TOOL[@]}" image inspect -f '{{.Config.User}}' "$IMAGE")"
if [ "$user" != "1001" ]; then
  echo "FAIL: expected image user 1001, got '${user:-<unset>}'" >&2
  exit 1
fi
echo "ok: image user is 1001"

echo "==> building fixture (real plugin payload)"
mkdir -p "$root/payload/my-plugin" "$root/out-cli" "$root/out-fetch"
# The container runs as uid 1001; make the writable mount points usable.
chmod 777 "$root/out-cli" "$root/out-fetch"
printf '{"name":"@myorg/my-plugin","version":"1.0.0"}\n' > "$root/payload/my-plugin/package.json"
printf 'console.log("my-plugin loaded")\n' > "$root/payload/my-plugin/index.js"
cat > "$root/dynamic-plugins.yaml" <<'YAML'
plugins:
  - package: file:///plugins/my-plugin
    enabled: true
    pluginConfig:
      contractTest:
        key: value
YAML

echo "==> running the chart's exact command (./install-dynamic-plugins.sh /dynamic-plugins-root, workdir /opt/app-root/src, read-only rootfs)"
set +e
out="$("${TOOL[@]}" run --rm --read-only \
  --workdir /opt/app-root/src \
  -v "$root/payload/my-plugin:/plugins/my-plugin:ro,z" \
  -v "$root/dynamic-plugins.yaml:/opt/app-root/src/dynamic-plugins.yaml:ro,z" \
  -v "$root/out-cli:/dynamic-plugins-root:z" \
  --entrypoint ./install-dynamic-plugins.sh \
  "$IMAGE" /dynamic-plugins-root 2>&1)"
rc=$?
set -e
printf '%s\n' "$out"
if [ "$rc" -ne 0 ]; then
  echo "FAIL: chart command exited with $rc" >&2
  exit 1
fi

echo "==> checking installed payload"
test -f "$root/out-cli/my-plugin/package.json" || { echo "FAIL: plugin not installed at /dynamic-plugins-root/my-plugin" >&2; exit 1; }
grep -q '@myorg/my-plugin' "$root/out-cli/my-plugin/package.json" || { echo "FAIL: installed package.json has unexpected content" >&2; exit 1; }
echo "ok: real plugin payload installed"

echo "==> checking generated backend config"
cfg="$root/out-cli/app-config.dynamic-plugins.yaml"
test -f "$cfg" || { echo "FAIL: $cfg not generated" >&2; exit 1; }
grep -q 'rootDirectory: dynamic-plugins-root' "$cfg" || { echo "FAIL: rootDirectory missing in generated config" >&2; cat "$cfg" >&2; exit 1; }
grep -q 'key: value' "$cfg" || { echo "FAIL: merged pluginConfig missing in generated config" >&2; cat "$cfg" >&2; exit 1; }
echo "ok: generated config contains rootDirectory and merged pluginConfig"

echo "==> plugin-fetch entrypoint (Operator path) still works"
printf '# no plugins requested\n' > "$root/packages.txt"
fetch_out="$("${TOOL[@]}" run --rm --read-only \
  -v "$root/packages.txt:/input/packages.txt:ro,z" \
  -v "$root/out-fetch:/dynamic-plugins-root:z" \
  "$IMAGE" 2>&1)"
printf '%s\n' "$fetch_out"
printf '%s' "$fetch_out" | grep -q '=== Complete' || { echo "FAIL: plugin-fetch did not complete" >&2; exit 1; }
echo "ok: plugin-fetch entrypoint ran successfully"

echo "PASS: image contract satisfied for $IMAGE"
