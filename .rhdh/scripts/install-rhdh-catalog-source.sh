#!/bin/bash
#
# Script to streamline installing an IIB image in an OpenShift or Kubernetes cluster for testing.
#
# Requires: oc (OCP) or kubectl (K8s), jq, yq, umoci, base64, opm, skopeo

set -euo pipefail

LOG_LEVEL="${LOG_LEVEL:-info}"
NC='\033[0m'
IS_OPENSHIFT=""
NAMESPACE_SUBSCRIPTION="rhdh-operator"
if [[ -n "${CI_X_VERSION:-}" && -n "${CI_Y_VERSION:-}" ]]; then
  OLM_CHANNEL="fast-${CI_X_VERSION}.${CI_Y_VERSION}"
else
  OLM_CHANNEL="${OLM_CHANNEL:-}"
fi
UPSTREAM_IIB_OVERRIDE=""
INSTALL_PLAN_APPROVAL="Automatic"
OLM_VERSION="auto"
RESOLVED_OLM_VERSION=""
MAX_PARALLEL="${MAX_PARALLEL:-10}"
if ! [[ "$MAX_PARALLEL" =~ ^[0-9]+$ ]] || [[ "$MAX_PARALLEL" -lt 1 ]]; then
  echo "[ERROR] MAX_PARALLEL must be a positive integer, got: '$MAX_PARALLEL'" >&2
  exit 1
fi

function logf() {
  set -euo pipefail

  local prefix=$1
  local color=$2
  local msg=$3
  local fullMsg="[${prefix}] ${msg}"

  local msg_rank=2
  case "${prefix}" in
    ERROR) msg_rank=0 ;;
    WARN) msg_rank=1 ;;
    INFO) msg_rank=2 ;;
    DEBUG) msg_rank=3 ;;
    *)
      ;;
  esac

  local current_rank=2
  case "${LOG_LEVEL}" in
    error) current_rank=0 ;;
    warn) current_rank=1 ;;
    info) current_rank=2 ;;
    debug) current_rank=3 ;;
    *)
      ;;
  esac

  if [[ "${msg_rank}" -gt "${current_rank}" ]]; then
    return 0
  fi

  if [[ "$TERM" == *"color"* ]]; then
    echo -e "${color}${fullMsg}${NC}"
  else
    echo -e "${fullMsg}"
  fi
}

function infof() {
  logf "INFO" "${NC}" "$1"
}

function warnf() {
  logf "WARN" "\033[0;33m" "$1"
}

function debugf() {
  logf "DEBUG" "\033[0;90m" "$1"
}

function errorf() {
  logf "ERROR" "\033[0;31m" "$1"
}

# Run a command. At debug, stream it. Otherwise hide stdout/stderr,
# and print the captured output only if the command fails.
function run_cmd() {
  local out rc=0
  if [[ "${LOG_LEVEL}" == "debug" ]]; then
    "$@"
    return $?
  fi
  out="$(mktemp)"
  "$@" >"${out}" 2>&1 || rc=$?
  if [[ "${rc}" -ne 0 ]]; then
    errorf "Command failed (${rc})"
    cat "${out}" >&2
  fi
  rm -f "${out}"
  return "${rc}"
}

function usage() {
  echo "
This script streamlines testing IIB images by configuring an OpenShift or Kubernetes cluster to enable it to use the specified IIB image
as a catalog source. On OLM v0, a CatalogSource is created in 'openshift-marketplace' (OpenShift) or 'olm' (Kubernetes). On OLM v1,
a ClusterCatalog is created (cluster-scoped); when --install-operator is also provided, a ClusterExtension, ServiceAccount, and
ClusterRoleBinding are created in the '${NAMESPACE_SUBSCRIPTION}' namespace. By default, the OLM version is auto-detected based on
the presence of the ClusterExtension CRD. When installing an operator, the script waits for readiness before exiting successfully.
The default catalog/resource name is 'operatorName-channelName' (eg., rhdh-fast-2.2).

If IIB installation fails, see https://docs.engineering.redhat.com/display/CFC/Test and
follow steps in section 'Adding Brew Pull Secret'

Usage:
  $0 [OPTIONS]

Options:
  -v X.Y (2.2+)                       : Install from iib quay.io/rhdh/iib:X.Y-\$OCP_VER (eg., 2.2-v4.21)
  --latest                            : Install from iib quay.io/rhdh/iib:latest-\$OCP_VER (eg., latest-v4.21) [default]
  --next                              : Install from iib quay.io/rhdh/iib:next-\$OCP_VER (eg., next-v4.21)
  --catalog-source                    : Install from specified catalog source, like brew.registry.redhat.io/rh-osbs/iib-pub-pending:v4.18
  --install-operator <NAME>           : Install operator named \$NAME after creating CatalogSource
  --install-plan-approval <STRATEGY>  : Specify the install plan strategy for the subscription (default: Automatic)
  --olm-version v0|v1|auto            : Force OLM version for catalog/operator resources (default: auto-detect)
  --log-level error|warn|info|debug   : Log verbosity (default: info)

Examples:
  $0 \\
    --install-operator rhdh          # RC release, auto-detect OLM version

  $0 \\
    --next --install-operator rhdh   # CI future release (from next tag and upstream main branch)

  $0 \\
    --latest --install-operator rhdh \\
    --olm-version v1                 # Force OLM v1 path (ClusterCatalog + ClusterExtension)
"
}

function is_openshift() {
  set -euo pipefail

  oc get routes.route.openshift.io &> /dev/null || kubectl get routes.route.openshift.io &> /dev/null
}

function detect_ocp_and_set_env_var() {
  set -euo pipefail

  if [[ "${IS_OPENSHIFT}" = "" ]]; then
    IS_OPENSHIFT=$(is_openshift && echo 'true' || echo 'false')
  fi
}

# True for X.Y versions from 2.2 on, the oldest stream published with arch-less IIB tags.
function is_supported_version() {
  set -euo pipefail

  local version="$1"
  local major
  local minor

  if ! [[ "${version}" =~ ^([0-9]+)\.([0-9]+)$ ]]; then
    return 1
  fi
  major=$((10#${BASH_REMATCH[1]}))
  minor=$((10#${BASH_REMATCH[2]}))
  if ((major < 2 || (major == 2 && minor < 2))); then
    return 1
  fi
  return 0
}

# Wrapper function to call kubectl or oc
function invoke_cluster_cli() {
  set -euo pipefail

  local command=$1
  shift

  detect_ocp_and_set_env_var
  if [[ "${IS_OPENSHIFT}" = "true" ]]; then
    if command -v oc &> /dev/null; then
      oc "$command" "$@"
    else
      kubectl "$command" "$@"
    fi
  else
    kubectl "$command" "$@"
  fi
}

function detect_olm_v1() {
  invoke_cluster_cli get crd clusterextensions.olm.operatorframework.io &> /dev/null
}

function resolve_olm_version() {
  set -euo pipefail

  if [[ "${OLM_VERSION}" == "v0" ]]; then
    RESOLVED_OLM_VERSION="v0"
    infof "Using OLM v0 (forced via --olm-version)"
  elif [[ "${OLM_VERSION}" == "v1" ]]; then
    if ! detect_olm_v1; then
      errorf "OLM v1 requested but ClusterExtension CRD not found on this cluster"
      exit 1
    fi
    RESOLVED_OLM_VERSION="v1"
    infof "Using OLM v1 (forced via --olm-version)"
  else
    # auto-detect based on CRD presence, regardless of platform
    if detect_olm_v1; then
      RESOLVED_OLM_VERSION="v1"
      infof "Auto-detected OLM v1 (ClusterExtension CRD found)"
    else
      RESOLVED_OLM_VERSION="v0"
      infof "Auto-detected OLM v0 (ClusterExtension CRD not found)"
    fi
  fi

  if [[ "${RESOLVED_OLM_VERSION}" == "v1" && "${INSTALL_PLAN_APPROVAL}" != "Automatic" ]]; then
    warnf "--install-plan-approval is only relevant with OLM v0 and will be ignored with OLM v1"
  fi
}

function cleanup() {
  rm -fr "${TMPDIR}" || true
  jobs -p | xargs -r kill 2>/dev/null || true
  wait 2>/dev/null || true
}

# On failure, print ClusterCatalog / ClusterExtension status so CI logs show why Serving/Installed never became True.
function dump_olm_v1_diagnostics() {
  local catalog_name="${1:-}"
  local extension_name="${2:-}"

  errorf "===== OLM v1 diagnostics ====="
  [[ -n "${catalog_name}" ]] && invoke_cluster_cli describe clustercatalog "${catalog_name}" 2>&1 || true
  if [[ -n "${extension_name}" ]]; then
    invoke_cluster_cli describe clusterextension "${extension_name}" 2>&1 || true
    invoke_cluster_cli get clusterextension "${extension_name}" -o jsonpath='{.status.conditions}' 2>&1 || true
    echo
  fi
  errorf "===== end OLM v1 diagnostics ====="
}

# OLM v1 catalogd authenticates via openshift-config/pull-secret (--global-pull-secret),
# not ClusterCatalog pullSecret fields or image-puller alone.
function prepare_olm_v1_secrets() {
  set -euo pipefail

  local catalogd_ns="$1"
  local controller_ns="$2"
  local image_namespace="${3:-rhdh}"

  if [[ "${IS_OPENSHIFT}" != "true" ]]; then
    return 0
  fi

  local internal_registry_url="image-registry.openshift-image-registry.svc:5000"
  # External route is optional; ClusterCatalog pulls via the internal svc URL.
  local external_registry_url
  external_registry_url=$(oc get route default-route -n openshift-image-registry --template='{{ .spec.host }}' 2>/dev/null || true)

  local token
  token=$(oc whoami -t)
  # macOS base64 has no -w0; Linux does. Strip newlines for both.
  local internal_auth
  internal_auth=$(echo -n "kubeadmin:${token}" | base64 | tr -d '\n')

  local existing_pull_secret
  existing_pull_secret=$(oc get secret pull-secret -n openshift-config -o jsonpath='{.data.\.dockerconfigjson}' | base64 -d)

  local merged
  merged=$(echo "${existing_pull_secret}" | jq \
    --arg url "${internal_registry_url}" \
    --arg auth "${internal_auth}" \
    '.auths[$url] = {auth: $auth}')
  if [[ -n "${external_registry_url}" ]]; then
    merged=$(echo "${merged}" | jq \
      --arg url "${external_registry_url}" \
      --arg auth "${internal_auth}" \
      '.auths[$url] = {auth: $auth}')
  else
    warnf "OpenShift registry default-route not found; merged credentials for ${internal_registry_url} only"
  fi

  echo "${merged}" | oc set data secret/pull-secret -n openshift-config --from-file=.dockerconfigjson=/dev/stdin >&2
  infof "Merged internal registry credentials into global pull secret (openshift-config/pull-secret)"

  # Namespace-scoped secrets for the operator/installer SA (marketplace secrets already created by ocp_install).
  if ! invoke_cluster_cli get namespace "${NAMESPACE_SUBSCRIPTION}" &>/dev/null; then
    invoke_cluster_cli create namespace "${NAMESPACE_SUBSCRIPTION}" >&2
  fi
  invoke_cluster_cli -n "${NAMESPACE_SUBSCRIPTION}" delete secret internal-reg-auth-for-rhdh --ignore-not-found >&2
  invoke_cluster_cli -n "${NAMESPACE_SUBSCRIPTION}" create secret docker-registry internal-reg-auth-for-rhdh \
    --docker-server="${internal_registry_url}" \
    --docker-username=kubeadmin \
    --docker-password="${token}" \
    --docker-email="admin@internal-registry.example.com" >&2
  if [[ -n "${external_registry_url}" ]]; then
    invoke_cluster_cli -n "${NAMESPACE_SUBSCRIPTION}" delete secret internal-reg-ext-auth-for-rhdh --ignore-not-found >&2
    invoke_cluster_cli -n "${NAMESPACE_SUBSCRIPTION}" create secret docker-registry internal-reg-ext-auth-for-rhdh \
      --docker-server="${external_registry_url}" \
      --docker-username=kubeadmin \
      --docker-password="${token}" \
      --docker-email="admin@internal-registry-ext.example.com" >&2
  fi

  local catalogd_sa
  catalogd_sa=$(invoke_cluster_cli get deployment -n "${catalogd_ns}" -l 'app.kubernetes.io/name=catalogd' \
    -o jsonpath='{.items[0].spec.template.spec.serviceAccountName}' 2>/dev/null || true)
  catalogd_sa="${catalogd_sa:-catalogd-controller-manager}"

  local controller_sa
  controller_sa=$(invoke_cluster_cli get deployment -n "${controller_ns}" -l 'app.kubernetes.io/name=operator-controller' \
    -o jsonpath='{.items[0].spec.template.spec.serviceAccountName}' 2>/dev/null || true)
  controller_sa="${controller_sa:-operator-controller-controller-manager}"

  # Image project for the rebuilt IIB (created by ocp_install); ensure it exists before grants.
  if ! oc get namespace "${image_namespace}" &>/dev/null; then
    oc create namespace "${image_namespace}" >&2
  fi

  debugf "Granting image-puller in namespace '${image_namespace}' to OLM v1 service accounts"
  if ! oc policy add-role-to-user system:image-puller "system:serviceaccount:${catalogd_ns}:${catalogd_sa}" -n "${image_namespace}" || \
     ! oc policy add-role-to-user system:image-puller "system:serviceaccount:${controller_ns}:${controller_sa}" -n "${image_namespace}"; then
    errorf "Failed to grant image-puller to OLM v1 controller SAs in namespace ${image_namespace}"
    return 1
  fi
}

function render_iib() {
  set -euo pipefail

  mkdir -p "${TMPDIR}/rhdh/rhdh"
  debugf "Rendering IIB $UPSTREAM_IIB as a local file..."
  local render_err
  render_err="$(mktemp)"
  if [[ "${LOG_LEVEL}" == "debug" ]]; then
    opm render "$UPSTREAM_IIB" --output=yaml > "${TMPDIR}/rhdh/rhdh/render.yaml"
  else
    if ! opm render "$UPSTREAM_IIB" --output=yaml > "${TMPDIR}/rhdh/rhdh/render.yaml" 2>"${render_err}"; then
      errorf "opm render failed"
      cat "${render_err}" >&2
      rm -f "${render_err}"
      return 1
    fi
  fi
  rm -f "${render_err}"
  if [ ! -s "${TMPDIR}/rhdh/rhdh/render.yaml" ]; then
    errorf "
[ERROR] 'opm render $UPSTREAM_IIB' returned an empty output, which likely means that this IIB Image does not contain any operators in it.
Please reach out to the RHDH Productization team.
"
    return 1
  fi
}

function k8s_check_bundle_manifest_default_config() {
  set -euo pipefail

  if [[ "${IS_OPENSHIFT}" = "true" ]]; then
    debugf "Skipping k8s_update_bundle_manifest_default_config handling on OCP cluster" >&2
    return 0
  fi

  local file="$1"
  if ! yq --exit-status 'tag == "!!map"' "$file" &>/dev/null; then
    # https://mikefarah.gitbook.io/yq/usage/tips-and-tricks#validating-yaml-files
    debugf "Skipping $file for k8s_update_bundle_manifest_default_config (for K8s compatibility): not a valid YAML file" >&2
    return 0
  fi
  if [[ $(yq '.kind' "$file") != "ConfigMap" ]]; then
    debugf "Skipping $file k8s_update_bundle_manifest_default_config (for K8s compatibility): not a ConfigMap manifest" >&2
    return 0
  fi

  if [[ ! "$(yq '.metadata.name' "$file")" =~ -default-config$ ]]; then
    debugf "Skipping $file for k8s_update_bundle_manifest_default_config (for K8s compatibility): not the operator default config ConfigMap" >&2
    return 0
  fi

  echo "ok"
}

# Writes sed replacement commands to sed_commands_dir for the caller to batch-apply after all bundles complete.
function process_bundle() {
  set -euo pipefail

  local bundleImg="$1"
  local originalBundleImg="$2"
  local digest="$3"
  local my_registry="$4"
  local internal_registry_url="$5"
  local sed_commands_dir="$6"
  local bundle_id="$7"

  local bundle_dir="bundles/${digest}"
  mkdir -p "${bundle_dir}"

  local max_retries="${SKOPEO_RETRIES:-3}"
  local retry_delay="${SKOPEO_RETRY_DELAY:-5}"

  local pull_attempt
  local pull_ok=false
  for pull_attempt in $(seq 1 "$max_retries"); do
    if run_cmd skopeo copy "docker://$bundleImg" "oci:./${bundle_dir}/src:latest"; then
      pull_ok=true
      break
    fi
    debugf "bundle #${bundle_id}: pull attempt ${pull_attempt}/${max_retries} failed, retrying in ${retry_delay}s..." >&2
    sleep "$retry_delay"
  done
  if [[ "$pull_ok" != "true" ]]; then
    debugf "bundle #${bundle_id}: skopeo copy failed after ${max_retries} attempts, skipping" >&2
    return 0
  fi
  debugf "bundle #${bundle_id}: pulled ${bundleImg}" >&2

  run_cmd umoci unpack --image "./${bundle_dir}/src:latest" "./${bundle_dir}/unpacked" --rootless

  for folder in manifests metadata; do
    for file in "./${bundle_dir}/unpacked/rootfs/${folder}"/*; do
      if [ -f "$file" ]; then
        sed -i 's#registry.redhat.io/rhdh#quay.io/rhdh#g' "$file"
        sed -i 's#registry.stage.redhat.io/rhdh#quay.io/rhdh#g' "$file"
        sed -i 's#registry-proxy.engineering.redhat.com/rh-osbs/rhdh-#quay.io/rhdh/#g' "$file"
      fi
    done
  done

  run_cmd umoci repack --image "./${bundle_dir}/src:latest" "./${bundle_dir}/unpacked"

  local newBundleImage="${my_registry}/rhdh/rhdh-operator-bundle:${digest}"
  local push_attempt
  local push_ok=false
  for push_attempt in $(seq 1 "$max_retries"); do
    if run_cmd skopeo copy --dest-tls-verify=false "oci:./${bundle_dir}/src:latest" "docker://${newBundleImage}"; then
      push_ok=true
      break
    fi
    debugf "bundle #${bundle_id}: push attempt ${push_attempt}/${max_retries} failed, retrying in ${retry_delay}s..." >&2
    sleep "$retry_delay"
  done
  if [[ "$push_ok" != "true" ]]; then
    errorf "bundle #${bundle_id}: push to registry failed after ${max_retries} attempts" >&2
    return 1
  fi
  debugf "bundle #${bundle_id}: pushed to ${newBundleImage}" >&2

  local newBundleImageAsInt="${internal_registry_url}/rhdh/rhdh-operator-bundle:${digest}"
  # Each worker writes to its own file (keyed by digest) — no locking needed.
  echo "s#${originalBundleImg}#${newBundleImageAsInt}#g" > "${sed_commands_dir}/${digest}.sed"
}

function update_refs_in_iib_bundles() {
  set -euo pipefail

  local internal_registry_url="$1"
  local my_registry="$2"

  local bundle_images
  bundle_images=$(grep -E '^image: .*operator-bundle' "${TMPDIR}/rhdh/rhdh/render.yaml" | awk '{print $2}' | uniq)

  local total_bundles
  total_bundles=$(echo "$bundle_images" | wc -l | tr -d ' ')
  infof "Processing ${total_bundles} bundles (max ${MAX_PARALLEL} parallel)..." >&2

  local sed_commands_dir="${TMPDIR}/sed_commands"
  mkdir -p "$sed_commands_dir"

  local bundle_count=0
  local pids=()

  for bundleImg in $bundle_images; do
    bundle_count=$((bundle_count + 1))
    local originalBundleImg="$bundleImg"
    local digest="${originalBundleImg##*@sha256:}"
    bundleImg="${bundleImg/registry.stage.redhat.io/quay.io}"
    bundleImg="${bundleImg/registry.redhat.io/quay.io}"
    bundleImg="${bundleImg/registry-proxy.engineering.redhat.com\/rh-osbs\/rhdh-/quay.io\/rhdh\/}"
    debugf "bundle #${bundle_count}/${total_bundles}: $originalBundleImg => $bundleImg" >&2

    # Portable alternative to `wait -n` (not available in all bash versions)
    while true; do
      local running=0
      for pid in ${pids[@]+"${pids[@]}"}; do
        if kill -0 "$pid" 2>/dev/null; then
          running=$((running + 1))
        fi
      done
      if [[ $running -lt $MAX_PARALLEL ]]; then
        break
      fi
      sleep 0.2
    done

    process_bundle "$bundleImg" "$originalBundleImg" "$digest" "$my_registry" "$internal_registry_url" "$sed_commands_dir" "$bundle_count" &
    pids+=($!)
  done

  local failed=0
  for pid in ${pids[@]+"${pids[@]}"}; do
    if ! wait "$pid"; then
      failed=$((failed + 1))
    fi
  done
  if [[ $failed -gt 0 ]]; then
    errorf "${failed} bundle(s) failed to process" >&2
    return 1
  fi

  local sed_files
  sed_files=$(find "$sed_commands_dir" -name '*.sed' 2>/dev/null)
  if [[ -n "$sed_files" ]]; then
    local combined_sed="${TMPDIR}/combined_sed_commands.txt"
    cat "$sed_commands_dir"/*.sed > "$combined_sed"
    local replacement_count
    replacement_count=$(wc -l < "$combined_sed" | tr -d ' ')
    infof "Applying ${replacement_count} image ref replacements to render.yaml..." >&2
    sed -i -f "$combined_sed" "${TMPDIR}/rhdh/rhdh/render.yaml"
  fi

  debugf "Regenerating IIB Dockerfile with updated refs..." >&2
  run_cmd opm generate dockerfile rhdh/rhdh
}

# Enabling the route does not mean that the router and registry backends are ready.
# Probe with the actual login so we also wait for authentication to become available.
function wait_for_ocp_registry() {
  local registry
  local deadline=$((SECONDS + 300))

  while ((SECONDS < deadline)); do
    if registry=$(oc get route default-route -n openshift-image-registry --request-timeout=10s --template='{{ .spec.host }}' 2>/dev/null) && \
      [[ -n "${registry}" ]] && \
      skopeo --command-timeout=15s login -u kubeadmin -p "$(oc whoami -t)" --tls-verify=false "${registry}" >&2; then
      printf "%s" "${registry}"
      return 0
    fi
    debugf "Waiting for the OpenShift image registry to accept logins; retrying in 5s..." >&2
    sleep 5
  done

  errorf "Timed out waiting for the OpenShift image registry to accept logins (300s)" >&2
  oc get clusteroperator image-registry --request-timeout=10s >&2 || true
  oc get deployment,pods,service,endpointslice -n openshift-image-registry --request-timeout=10s >&2 || true
  oc describe route default-route -n openshift-image-registry --request-timeout=10s >&2 || true
  return 1
}

# The IIB is rebuilt in the cluster from the opm base image, so the result is a single-arch image.
# Record its architecture so the OLM v0 catalog pod can be scheduled on a matching node.
function record_iib_arch() {
  local arch="$1"

  # An empty lookup or a template placeholder means the architecture is unknown.
  case "${arch}" in
    "" | "<no value>" | "null") return 0 ;;
  esac
  printf "%s" "${arch}" > "${TMPDIR}/iib-arch"
  debugf "Rebuilt IIB architecture: ${arch}" >&2
}

function ocp_install() {
  # Clusters with an hosted control plane do not propagate ImageContentSourcePolicy/ImageDigestMirrorSet resources
  # to the underlying nodes, causing an issue mirroring internal images effectively.
  # Also, ImageContentSourcePolicy/ImageDigestMirrorSet only works when the images are pulled by the underlying Kubelet,
  # not if the images need to be pulled inside a container (as is the case with the RHDH init container that needs to
  # pull images like the catalog index image).
  # This function works around this by locally modifying the bundles (replacing all refs to the internal registries
  # with their mirrors on quay.io), rebuilding and pushing the images to the internal cluster registry.
  # TODO: this will work by replacing the catalog index image ref in the operator bundle, but we may need to do the same
  # type of replacement for the plugin references that are mentioned in the catalog index image itself (and rebuild it).

  set -euo pipefail

  # render_iib is independent of registry setup below, so run concurrently.
  render_iib >&2 &
  local render_pid=$!

  # 1. Expose the internal cluster registry if not done already
  debugf "Exposing cluster registry..." >&2
  internal_registry_url="image-registry.openshift-image-registry.svc:5000"
  oc patch configs.imageregistry.operator.openshift.io/cluster --patch '{"spec":{"defaultRoute":true}}' --type=merge >&2
  oc patch configs.imageregistry.operator.openshift.io/cluster --patch '{"spec":{"disableRedirect":true}}' --type=merge >&2
  if ! my_registry=$(wait_for_ocp_registry); then
    return 1
  fi
  run_cmd skopeo login -u kubeadmin -p "$(oc whoami -t)" --tls-verify=false "$my_registry"
  oc -n openshift-marketplace delete secret internal-reg-auth-for-rhdh --ignore-not-found >&2
  oc -n openshift-marketplace delete secret internal-reg-ext-auth-for-rhdh --ignore-not-found >&2
  oc -n openshift-marketplace create secret docker-registry internal-reg-ext-auth-for-rhdh \
    --docker-server="${my_registry}" \
    --docker-username=kubeadmin \
    --docker-password="$(oc whoami -t)" \
    --docker-email="admin@internal-registry-ext.example.com" >&2
  oc -n openshift-marketplace create secret docker-registry internal-reg-auth-for-rhdh \
    --docker-server="${internal_registry_url}" \
    --docker-username=kubeadmin \
    --docker-password="$(oc whoami -t)" \
    --docker-email="admin@internal-registry.example.com" >&2
  for ns in rhdh-operator rhdh; do
    # To be able to push images under this scope in the internal image registry
    if ! oc get namespace "$ns" > /dev/null; then
      oc create namespace "$ns" >&2
    fi
    oc adm policy add-cluster-role-to-user system:image-signer system:serviceaccount:${ns}:default >&2 || true
  done
  oc policy add-role-to-user system:image-puller system:serviceaccount:openshift-marketplace:default -n openshift-marketplace >&2 || true
  oc policy add-role-to-user system:image-puller system:serviceaccount:rhdh-operator:default -n rhdh-operator >&2 || true

  if ! wait "$render_pid"; then
    errorf "opm render failed" >&2
    return 1
  fi

  # 3. Regenerate the IIB image with the local changes to the render.yaml file and build and push it from within the cluster
  update_refs_in_iib_bundles "$internal_registry_url" "$my_registry" >&2

  debugf "Submitting in-cluster build request for the updated IIB..." >&2
  if ! oc -n rhdh get buildconfig.build.openshift.io/iib >& /dev/null; then
    run_cmd oc -n rhdh new-build --strategy docker --binary --name iib
  fi
  oc -n rhdh patch buildconfig.build.openshift.io/iib -p '{"spec": {"strategy": {"dockerStrategy": {"dockerfilePath": "rhdh.Dockerfile"}}}}' >&2
  run_cmd oc -n rhdh start-build iib --wait --follow --from-dir=rhdh
  local imageStreamWithTag="rhdh/iib:${IIB_TAG}"
  oc tag rhdh/iib:latest "${imageStreamWithTag}" >&2

  local built_arch
  built_arch="$(oc -n rhdh get istag "iib:${IIB_TAG}" -o jsonpath='{.image.dockerImageMetadata.Architecture}' 2>/dev/null || true)"
  record_iib_arch "${built_arch}"

  local result="${internal_registry_url}/${imageStreamWithTag}"
  debugf "IIB built and pushed to internal cluster registry: $result..." >&2
  printf "%s" "${result}"
}

function k8s_install() {
  set -euo pipefail

  local namespace="rhdh-operator"
  local image="registry:2"
  local registry_name="local-registry"
  local username="registryuser"
  local password
  password=$(echo "$RANDOM" | base64 | head -c 20)

  render_iib >&2

  if ! invoke_cluster_cli get namespace "${namespace}" &> /dev/null; then
    invoke_cluster_cli create namespace "${namespace}" >&2
  fi

  # We cannot use ICSP/IDMS resources here => deploy a registry where the updated IIBs will be pushed to
  if invoke_cluster_cli -n "${namespace}" get secret "${registry_name}-auth-creds" &> /dev/null; then
    username=$(invoke_cluster_cli -n "${namespace}" get secret "${registry_name}-auth-creds" -o json | jq -r '.data.username' | base64 -d)
    password=$(invoke_cluster_cli -n "${namespace}" get secret "${registry_name}-auth-creds" -o json | jq -r '.data.password' | base64 -d)
  else
    debugf "Generating auth secret for mirror registry. FYI, those creds will be stored in a secret named '${registry_name}-auth-creds' in ${namespace} ..." >&2
    cat <<EOF | invoke_cluster_cli apply -f - >&2
apiVersion: v1
kind: Secret
type: Opaque
metadata:
  name: "${registry_name}-auth-creds"
  namespace: "${namespace}"
stringData:
  username: "${username}"
  password: "${password}"
EOF
  fi

  registry_htpasswd=$(htpasswd -Bbn "${username}" "${password}")
  cat <<EOF | invoke_cluster_cli apply -f - >&2
apiVersion: v1
kind: Secret
type: Opaque
metadata:
  name: "${registry_name}-auth"
  namespace: "${namespace}"
stringData:
  htpasswd: "${registry_htpasswd}"
EOF

  debugf "Creating the registry Deployment: deployment/${registry_name} ..." >&2
  cat <<EOF | invoke_cluster_cli apply -f - >&2
apiVersion: apps/v1
kind: Deployment
metadata:
  name: "${registry_name}"
  namespace: "${namespace}"
  labels:
    app: "${registry_name}"
spec:
  replicas: 1
  selector:
    matchLabels:
      app: "${registry_name}"
  template:
    metadata:
      labels:
        app: "${registry_name}"
    spec:
      containers:
        - image: "${image}"
          name: "${registry_name}"
          imagePullPolicy: IfNotPresent
          env:
            - name: REGISTRY_AUTH
              value: "htpasswd"
            - name: REGISTRY_AUTH_HTPASSWD_REALM
              value: "RHDH Private Registry"
            - name: REGISTRY_AUTH_HTPASSWD_PATH
              value: "/auth/htpasswd"
            - name: REGISTRY_STORAGE_DELETE_ENABLED
              value: "true"
          ports:
            - containerPort: 5000
          volumeMounts:
            - name: auth-vol
              mountPath: "/auth"
              readOnly: true
      # -----------------------------------------------------------------------
      volumes:
        - name: auth-vol
          secret:
            secretName: "${registry_name}-auth"
EOF

  debugf "Creating the registry Service: service/${registry_name} ..." >&2
  # NOTE: We need a NodePort here, for the kubelet to be able to pull insecurely from localhost.
  # We cannot use the internal Service DNS name (ending with .svc.cluster.local) because the Kubelet is responsible for
  # pulling the images and does not seem able to resolve such internal DNS names.
  cat <<EOF | invoke_cluster_cli apply -f - >&2
apiVersion: v1
kind: Service
metadata:
  name: "${registry_name}"
  namespace: "${namespace}"
  labels:
    app: "${registry_name}"
spec:
  type: NodePort
  ports:
    - port: 5000
      protocol: TCP
      targetPort: 5000
  selector:
    app: "${registry_name}"
EOF
  debugf "Waiting for service $registry_name in namespace $namespace to become ready..." >&2
  sleep 7
  local registrySvcNodePort
  registrySvcNodePort=$(invoke_cluster_cli -n "${namespace}" get service "$registry_name" -o jsonpath='{.spec.ports[0].nodePort}')
  if [[ -z "$registrySvcNodePort" ]]; then
    errorf "NodePort not allocated for service/$registry_name or Service not found"
    return 1
  fi

  debugf "Waiting for deployment $registry_name in namespace $namespace to become ready..." >&2
  if ! invoke_cluster_cli rollout status deployment/$registry_name -n $namespace --timeout=5m &>/dev/null; then
    errorf "Timed out waiting for deployment $registry_name to be ready." >&2
    return 1
  fi

  local registry_port_fwd_out="${TMPDIR}/k8s.registry_port_fwd.out.txt"
  invoke_cluster_cli port-forward "service/$registry_name" -n "$namespace" :5000 &> "${registry_port_fwd_out}" &
  local port_fwd_pid
  port_fwd_pid=$!
  debugf "Port-forwarding process: $port_fwd_pid" >&2
  sleep 7
  # Check if the port-forward is running
  if ! kill -0 $port_fwd_pid &> /dev/null; then
      errorf "Port-forwarding to the cluster registry failed to start. Logs:" >&2
      cat "${registry_port_fwd_out}"
      return 1
  fi

  local portFwdLocalPort
  portFwdLocalPort=$(grep -oP '127\.0\.0\.1:\K[0-9]+' "${registry_port_fwd_out}")
  if [[ -z "$portFwdLocalPort" ]]; then
      errorf "Failed to determine the local port. Logs:" >&2
      cat "${registry_port_fwd_out}"
      return 1
  fi
  debugf "Port-forwarding from localhost:${portFwdLocalPort} to the cluster registry..." >&2
  local internal_registry_url
  internal_registry_url="localhost:${registrySvcNodePort}"
  run_cmd skopeo login -u "${username}" -p "${password}" --tls-verify=false "localhost:$portFwdLocalPort"

  local kaniko_internal_registry_url
  kaniko_internal_registry_url="${registry_name}.${namespace}.svc.cluster.local:5000"

  invoke_cluster_cli -n olm create secret docker-registry internal-reg-ext-auth-for-rhdh \
      --docker-server="${internal_registry_url}" \
      --docker-username="${username}" \
      --docker-password="${password}" \
      --docker-email="admin@internal-registry-ext.example.com" \
      --dry-run=client -o=yaml | \
      invoke_cluster_cli apply -f - >&2
  invoke_cluster_cli -n olm create secret docker-registry internal-reg-auth-for-rhdh \
      --docker-server="${internal_registry_url}" \
      --docker-username="${username}" \
      --docker-password="${password}" \
      --docker-email="admin@internal-registry.example.com" \
      --dry-run=client -o=yaml | \
      invoke_cluster_cli apply -f - >&2

  # 3. Regenerate the IIB image with the local changes to the render.yaml file and build and push it from within the cluster
  update_refs_in_iib_bundles "$internal_registry_url" "localhost:$portFwdLocalPort" >&2

  local imageStreamWithTag="rhdh/iib:${IIB_TAG}"
  local result="${internal_registry_url}/${imageStreamWithTag}"
  local kanikoResult="${kaniko_internal_registry_url}/${imageStreamWithTag}"

  # 4. Rebuild the IIB image in the cluster using Kaniko
  debugf "Rebuilding the IIB Image using Kaniko in the cluster..." >&2
  invoke_cluster_cli -n "${namespace}" create secret docker-registry kaniko-registry-secret \
      --docker-server="${kaniko_internal_registry_url}" \
      --docker-username="${username}" \
      --docker-password="${password}" \
      --docker-email="admin@internal-registry-ext.kaniko.example.com" \
      --dry-run=client -o=yaml | \
      invoke_cluster_cli apply -f - >&2
  local timestamp
  local kanikoJobName
  local kanikoPod
  local localContext
  timestamp=$(date +%s)
  kanikoJobName="kaniko-build-${timestamp}"
  cat <<EOF | invoke_cluster_cli apply -f - >&2
apiVersion: batch/v1
kind: Job
metadata:
  name: "${kanikoJobName}"
  namespace: "${namespace}"
spec:
  backoffLimit: 0
  ttlSecondsAfterFinished: 3600
  parallelism: 1
  completions: 1
  template:
    spec:
      containers:
      - name: kaniko
        image: gcr.io/kaniko-project/executor:debug
        command: ["/bin/sh", "-c"]
        args:
        - |
            while [ ! -f /workspace/context.tar.gz ]; do echo 'Waiting for the build context archive...'; sleep 2; done
            /kaniko/executor --context=tar:///workspace/context.tar.gz --dockerfile=rhdh.Dockerfile --destination="\$1"
        - kaniko-build
        - "${kanikoResult}"
        #resources:
        #  requests:
        #    cpu: 250m
        #    memory: 512Mi
        #  limits:
        #    cpu: 500m
        #    memory: 1Gi
        volumeMounts:
        - name: build-context
          mountPath: /workspace
        - name: registry-secret
          mountPath: /kaniko/.docker/
          readOnly: true
      restartPolicy: Never
      volumes:
      - name: build-context
        emptyDir: {}
      - name: registry-secret
        secret:
          secretName: kaniko-registry-secret
          items:
          - key: .dockerconfigjson
            path: config.json
EOF

  # RHDHBUGS-2478: the job pod might not be scheduled right away after job creation
  if ! invoke_cluster_cli -n "${namespace}" wait "job/${kanikoJobName}" --for=jsonpath='{.status.active}'=1 --timeout=300s >&2; then
    errorf "unable to get Kaniko job active. Something might be preventing Jobs from being scheduled properly in this cluster"
    invoke_cluster_cli -n "${namespace}" describe job "${kanikoJobName}" >&2
    return 1
  fi
  kanikoPod=$(invoke_cluster_cli -n "${namespace}" get pods --selector=job-name="${kanikoJobName}" -o jsonpath='{.items[0].metadata.name}')
  if [ -z "$kanikoPod" ]; then
    errorf "unable to determine the Kaniko Pod"
    return 1
  fi
  debugf "Waiting for Kaniko pod $kanikoPod to be ready..." >&2

  run_cmd invoke_cluster_cli -n "${namespace}" wait --for=condition=Ready "pod/$kanikoPod" --timeout=60s
  if [[ "${LOG_LEVEL}" == "debug" ]]; then
    invoke_cluster_cli -n "${namespace}" logs -f "${kanikoPod}" >&2 &
  fi

  localContext=context.tar.gz
  tar -czf "${localContext}" -C rhdh . >&2
  invoke_cluster_cli -n "${namespace}" cp "${localContext}" "${kanikoPod}:/workspace/${localContext}" >&2

  if ! run_cmd invoke_cluster_cli -n "${namespace}" wait --for=condition=complete "job/${kanikoJobName}" --timeout=300s; then
    invoke_cluster_cli -n "${namespace}" logs "${kanikoPod}" >&2
    return 1
  fi

  local build_node build_arch
  build_node="$(invoke_cluster_cli -n "${namespace}" get pod "${kanikoPod}" -o jsonpath='{.spec.nodeName}' 2>/dev/null || true)"
  build_arch=""
  if [[ -n "${build_node}" ]]; then
    # The with guard keeps a missing label from printing "<no value>".
    build_arch="$(invoke_cluster_cli get node "${build_node}" -o go-template='{{with index .metadata.labels "kubernetes.io/arch"}}{{.}}{{end}}' 2>/dev/null || true)"
  fi
  record_iib_arch "${build_arch}"

  debugf "IIB built and pushed to internal cluster registry: $result..." >&2
  printf "%s" "${result}"
}

##########################################################################################
# Script start
##########################################################################################
if [[ "$#" -lt 1 ]]; then
  usage
  exit 0
fi

IIB_STREAM="latest"
TO_INSTALL=""

while [[ "$#" -gt 0 ]]; do
  case $1 in
    '--install-operator')
      TO_INSTALL="$2"
      shift 1
      ;;
    '--next'|'--latest')
      IIB_STREAM="${1/--/}"
      ;;
    '-v')
      if [[ $# -lt 2 ]]; then
        errorf "-v requires a version like 2.2 (RHDH 2.2 or later)."
        usage
        exit 1
      fi
      if ! is_supported_version "$2"; then
        errorf "Unknown version used: $2. Must be 2.2 or later (e.g. 2.2)."
        usage
        exit 1
      fi
      IIB_STREAM="${2}"
      OLM_CHANNEL="fast-${2}"
      shift 1
      ;;
    '--catalog-source')
      UPSTREAM_IIB_OVERRIDE="$2"
      shift 1
      ;;
    '--install-plan-approval')
      if [[ "$2" != "Manual" && "$2" != "Automatic" ]]; then
        errorf "Unknown parameter used: $2. Must be Manual or Automatic."
        usage
        exit 1
      fi
      INSTALL_PLAN_APPROVAL="$2"
      shift 1
      ;;
    '--olm-version')
      if [[ $# -lt 2 ]]; then
        errorf "--olm-version requires a value: v0, v1, or auto."
        usage
        exit 1
      fi
      case "$2" in
        v0|v1|auto) ;;
        *)
          errorf "Unknown OLM version: $2. Must be v0, v1, or auto."
          usage
          exit 1
          ;;
      esac
      OLM_VERSION="$2"
      shift 1
      ;;
    '--log-level')
      if [[ $# -lt 2 ]]; then
        errorf "--log-level requires a value: error, warn, info, or debug."
        usage
        exit 1
      fi
      case "$2" in
        error|warn|info|debug) ;;
        *)
          errorf "Unknown log level: $2. Must be error, warn, info, or debug."
          usage
          exit 1
          ;;
      esac
      LOG_LEVEL="$2"
      shift 1
      ;;
    '-h'|'--help')
      usage
      exit 0
      ;;
    *)
      errorf "Unknown parameter is used: $1."
      usage
      exit 1
      ;;
  esac
  shift 1
done

# minimum requirements
if ! command -v jq &> /dev/null; then
  errorf "Please install jq 1.2+ from an RPM or https://pypi.org/project/jq/"
  exit 1
fi
if ! command -v skopeo &> /dev/null; then
  errorf "Please install skopeo 1.11+"
  exit 1
fi

TMPDIR=$(mktemp -d)
pushd "${TMPDIR}" > /dev/null
debugf ">>> WORKING DIR: $TMPDIR <<<"

trap cleanup EXIT
trap "exit 1" INT TERM

detect_ocp_and_set_env_var
if [[ "${IS_OPENSHIFT}" = "true" ]]; then
  debugf "Detected an OpenShift cluster"
  if ! command -v oc &> /dev/null; then
    errorf "Please install oc 4.10+ from an RPM or https://mirror.openshift.com/pub/openshift-v4/clients/ocp/"
    exit 1
  fi
  # Check we're logged into a cluster
  if ! oc whoami &> /dev/null; then
    errorf "Not logged into an OpenShift cluster"
    exit 1
  fi
else
  if ! command -v oc &> /dev/null && ! command -v kubectl &> /dev/null; then
    errorf "Please install kubectl or invoke_cluster_cli 4.10+ (from an RPM or https://mirror.openshift.com/pub/openshift-v4/clients/ocp/)"
    exit 1
  fi
  debugf "Falling back to a standard K8s cluster"
  # Check that OLM is installed (v0 or v1)
  if ! invoke_cluster_cli get crd catalogsources.operators.coreos.com &> /dev/null && \
     ! invoke_cluster_cli get crd clusterextensions.olm.operatorframework.io &> /dev/null; then
    errorf "
OLM not installed (neither CatalogSource nor ClusterExtension CRD found) or you don't have enough permissions.
Check that you are correctly logged into the cluster and that OLM is installed.
See https://olm.operatorframework.io/docs/getting-started/#installing-olm-in-your-cluster to install OLM."
    exit 1
  fi
fi

OCP_VER="v4.21"
if [[ "${IS_OPENSHIFT}" = "true" ]]; then
  # log into your OCP cluster before running this or you'll get null values for OCP vars!
  ocpVerJson=$(invoke_cluster_cli version -o json)
  OCP_VER="v$(echo "$ocpVerJson" | jq -r '.openshiftVersion' | sed -r -e "s#([0-9]+\.[0-9]+)\..+#\1#")"
  if [[ $OCP_VER == "vnull" ]]; then # try releaseClientVersion = 4.16.14
    OCP_VER="v$(echo "$ocpVerJson" | jq -r '.releaseClientVersion' | sed -r -e "s#([0-9]+\.[0-9]+)\..+#\1#")"
  fi
fi

# Arch-less multi-arch IIB tag, e.g. latest-v4.21.
IIB_TAG="${IIB_STREAM}-${OCP_VER}"

if [[ $UPSTREAM_IIB_OVERRIDE ]]; then
  UPSTREAM_IIB="$UPSTREAM_IIB_OVERRIDE"
else
  UPSTREAM_IIB="quay.io/rhdh/iib:${IIB_TAG}"
fi

# skopeo writes inspect errors to stderr, so merge them into the captured output.
UPSTREAM_IIB_INSPECT_OK="true"
# shellcheck disable=SC2086
if ! UPSTREAM_IIB_MANIFEST="$(skopeo inspect docker://${UPSTREAM_IIB} --raw 2>&1)"; then
  UPSTREAM_IIB_INSPECT_OK="false"
fi
if [[ "${UPSTREAM_IIB_INSPECT_OK}" != "true" ]] || \
  [[ $UPSTREAM_IIB_MANIFEST == *"Error parsing image name "* ]] || \
  [[ $UPSTREAM_IIB_MANIFEST == *"manifest unknown"* ]]; then
  errorf "Problem with image $UPSTREAM_IIB: $UPSTREAM_IIB_MANIFEST"
  if [[ -z "${UPSTREAM_IIB_OVERRIDE}" ]]; then
    errorf "IIB images are published without an architecture suffix only for RHDH 2.2 and later, e.g. quay.io/rhdh/iib:2.2-${OCP_VER}."
    errorf "For older releases, use the script from the matching release branch (release-x.y) or pass --catalog-source."
  fi
  exit 3
else
  infof "Using IIB from image $UPSTREAM_IIB"
  IIB_IMAGE="${UPSTREAM_IIB}"
fi

resolve_olm_version

# Add CatalogSource for the IIB
IIB_NAME="${UPSTREAM_IIB##*:}"
IIB_NAME="${IIB_NAME//_/-}"
IIB_NAME="${IIB_NAME//./-}"
IIB_NAME="$(echo "$IIB_NAME" | tr '[:upper:]' '[:lower:]')"
OPERATOR_NAME_TO_INSTALL=${TO_INSTALL:-rhdh}
if [[ $UPSTREAM_IIB_OVERRIDE == "brew.registry.redhat.io/rh-osbs/iib-pub-pending"* ]]; then
  CATALOGSOURCE_NAME="brew-registry-stage"
  DISPLAY_NAME_SUFFIX="brew-registry-stage"
else
  CATALOGSOURCE_NAME="${OPERATOR_NAME_TO_INSTALL}-${OLM_CHANNEL:-default}"
  DISPLAY_NAME_SUFFIX="${IIB_NAME}"
fi

OPERATOR_GROUP_NAME="${OPERATOR_NAME_TO_INSTALL}-operator-group"

if [[ -z "${OLM_CHANNEL}" ]]; then
  warnf "OLM channel could not be determined. The catalog's defaultChannel will be used."
fi

# Detect leftover resources from a previous run using the other OLM version
if [[ "${RESOLVED_OLM_VERSION}" == "v1" ]]; then
  NAMESPACE_CATALOGSOURCE_CHECK="olm"
  if [[ "${IS_OPENSHIFT}" = "true" ]]; then
    NAMESPACE_CATALOGSOURCE_CHECK="openshift-marketplace"
  fi
  stale_v0=""
  if invoke_cluster_cli get catalogsource "${CATALOGSOURCE_NAME}" -n "${NAMESPACE_CATALOGSOURCE_CHECK}" &>/dev/null; then
    stale_v0="${stale_v0}  - CatalogSource/${CATALOGSOURCE_NAME} in ${NAMESPACE_CATALOGSOURCE_CHECK}\n"
  fi
  if invoke_cluster_cli get subscription "${OPERATOR_NAME_TO_INSTALL}" -n "${NAMESPACE_SUBSCRIPTION}" &>/dev/null; then
    stale_v0="${stale_v0}  - Subscription/${OPERATOR_NAME_TO_INSTALL} in ${NAMESPACE_SUBSCRIPTION}\n"
  fi
  if invoke_cluster_cli get operatorgroup "${OPERATOR_GROUP_NAME}" -n "${NAMESPACE_SUBSCRIPTION}" &>/dev/null; then
    stale_v0="${stale_v0}  - OperatorGroup/${OPERATOR_GROUP_NAME} in ${NAMESPACE_SUBSCRIPTION}\n"
  fi
  if [[ -n "$stale_v0" ]]; then
    errorf "Found leftover OLM v0 resources from a previous installation:\n${stale_v0}Please remove them before installing with OLM v1."
    exit 1
  fi
elif [[ "${RESOLVED_OLM_VERSION}" == "v0" ]]; then
  stale_v1=""
  if invoke_cluster_cli get clustercatalog "${CATALOGSOURCE_NAME}" &>/dev/null; then
    stale_v1="${stale_v1}  - ClusterCatalog/${CATALOGSOURCE_NAME}\n"
  fi
  if invoke_cluster_cli get clusterextension "${OPERATOR_NAME_TO_INSTALL}" &>/dev/null; then
    stale_v1="${stale_v1}  - ClusterExtension/${OPERATOR_NAME_TO_INSTALL}\n"
  fi
  if invoke_cluster_cli get serviceaccount "${OPERATOR_NAME_TO_INSTALL}-installer" -n "${NAMESPACE_SUBSCRIPTION}" &>/dev/null; then
    stale_v1="${stale_v1}  - ServiceAccount/${OPERATOR_NAME_TO_INSTALL}-installer in ${NAMESPACE_SUBSCRIPTION}\n"
  fi
  if invoke_cluster_cli get clusterrolebinding "${OPERATOR_NAME_TO_INSTALL}-installer-binding" &>/dev/null; then
    stale_v1="${stale_v1}  - ClusterRoleBinding/${OPERATOR_NAME_TO_INSTALL}-installer-binding\n"
  fi
  if [[ -n "$stale_v1" ]]; then
    errorf "Found leftover OLM v1 resources from a previous installation:\n${stale_v1}Please remove them before installing with OLM v0."
    exit 1
  fi
fi

if [[ -n "$TO_INSTALL" ]] && [[ "${RESOLVED_OLM_VERSION}" == "v0" ]]; then
  # OLM allows a single OperatorGroup per namespace.
  # Err out early if there are existing OperatorGroups in the Operator namespace.
  existing_ogs=$(invoke_cluster_cli get operatorgroup -n "${NAMESPACE_SUBSCRIPTION}" --no-headers -o custom-columns=":metadata.name" || true)
  filtered=$(echo "$existing_ogs" | grep -v "^${OPERATOR_GROUP_NAME}$" || true)
  debugf "filtered=$filtered"
  if [[ -n "$filtered" ]]; then
    errorf "
Only one OperatorGroup is allowed per namespace. The following were found in '${NAMESPACE_SUBSCRIPTION}':
---
${filtered}
---
Please remove them so that I can create/update the one I am expecting: '${OPERATOR_GROUP_NAME}'"
    exit 1
  fi
fi

# Using the current working dir, otherwise tools like 'skopeo login' will attempt to write to /run, which
# might be restricted in CI environments.
export REGISTRY_AUTH_FILE="${TMPDIR}/.auth.json"

newIIBImage=${IIB_IMAGE}

if [[ "${IS_OPENSHIFT}" = "true" ]]; then
  # Defaulting to the hosted control plane behavior which has more chances to work
  CONTROL_PLANE_TECH=$(oc get infrastructure cluster -o jsonpath='{.status.controlPlaneTopology}' || \
    (warnf 'Could not determine the cluster type => defaulting to the hosted control plane behavior' >&2 && echo 'External'))
  IS_HOSTED_CONTROL_PLANE="false"
  if [[ "${CONTROL_PLANE_TECH}" == "External" ]]; then
    # 'External' indicates that the control plane is hosted externally to the cluster
    # and that its components are not visible within the cluster.
    IS_HOSTED_CONTROL_PLANE="true"
  fi

  if [[ "${IS_HOSTED_CONTROL_PLANE}" = "true" ]]; then
    infof "Detected an OpenShift cluster with a hosted control plane"
  fi
  if ! command -v umoci &> /dev/null; then
    errorf "Please install umoci 0.4+. See https://github.com/opencontainers/umoci?tab=readme-ov-file#install"
    exit 1
  fi
  if ! command -v opm &> /dev/null; then
    errorf "Please install opm v1.47+. See https://github.com/operator-framework/operator-registry/releases"
    exit 1
  fi
  newIIBImage=$(ocp_install)
else
  # K8s cluster with OLM installed
  infof "Detected a Kubernetes cluster"
  if ! command -v yq &> /dev/null; then
    errorf "Please install yq 4.44+. See https://github.com/mikefarah/yq/#install"
    exit 1
  fi
  if ! command -v umoci &> /dev/null; then
    errorf "Please install umoci 0.4+. See https://github.com/opencontainers/umoci?tab=readme-ov-file#install"
    exit 1
  fi
  if ! command -v opm &> /dev/null; then
    errorf "Please install opm v1.47+. See https://github.com/operator-framework/operator-registry/releases"
    exit 1
  fi
  newIIBImage=$(k8s_install)
fi

debugf "newIIBImage=${newIIBImage}"

# The rebuilt IIB is single-arch; used to pin the OLM v0 catalog pod to a matching node.
IIB_BUILD_ARCH=""
if [[ -s "${TMPDIR}/iib-arch" ]]; then
  IIB_BUILD_ARCH="$(cat "${TMPDIR}/iib-arch")"
fi

# RHIDP-6408: The `spec.name` field in the Subscription has to be `rhdh`, which is the name of the package in the Catalog Source.
# If a CatalogSource is specified ($UPSTREAM_IIB_OVERRIDE), we may want to install a different operator.
# See https://issues.redhat.com/browse/RHIDP-6408
OPERATOR_NAME_IN_CS="rhdh"
if [[ -n "$UPSTREAM_IIB_OVERRIDE" ]]; then
  OPERATOR_NAME_IN_CS="${OPERATOR_NAME_TO_INSTALL}"
fi

CLI_TOOL="kubectl"
if [[ "${IS_OPENSHIFT}" = "true" ]]; then
  CLI_TOOL="oc"
fi

CR_EXAMPLE="
cat <<EOF | ${CLI_TOOL} apply -f -
apiVersion: rhdh.redhat.com/v1alpha5
kind: Backstage
metadata:
  name: developer-hub
  namespace: ${NAMESPACE_SUBSCRIPTION}
spec:
  application:
    appConfig:
      mountPath: /opt/app-root/src
    extraFiles:
      mountPath: /opt/app-root/src
    replicas: 1
    route:
      enabled: true
  database:
    enableLocalDb: true
EOF"

if [[ "${RESOLVED_OLM_VERSION}" == "v1" ]]; then
  # ===== OLM v1 path: ClusterCatalog + ClusterExtension =====

  NAMESPACE_CATALOGD=$(invoke_cluster_cli get deployment -A -l 'app.kubernetes.io/name=catalogd' \
    -o jsonpath='{.items[0].metadata.namespace}' 2>/dev/null || true)
  if [[ -z "${NAMESPACE_CATALOGD}" ]]; then
    if [[ "${IS_OPENSHIFT}" = "true" ]]; then
      NAMESPACE_CATALOGD="openshift-catalogd"
    else
      NAMESPACE_CATALOGD="olmv1-system"
    fi
  fi
  debugf "Using catalogd namespace: ${NAMESPACE_CATALOGD}"

  if ! invoke_cluster_cli get namespace "${NAMESPACE_CATALOGD}" &>/dev/null; then
    errorf "Catalogd namespace '${NAMESPACE_CATALOGD}' not found. Is OLM v1 installed correctly?"
    exit 1
  fi

  # Detect operator-controller namespace
  NAMESPACE_OLM_CONTROLLER=$(invoke_cluster_cli get deployment -A -l 'app.kubernetes.io/name=operator-controller' \
    -o jsonpath='{.items[0].metadata.namespace}' 2>/dev/null || true)
  if [[ -z "${NAMESPACE_OLM_CONTROLLER}" ]]; then
    if [[ "${IS_OPENSHIFT}" = "true" ]]; then
      NAMESPACE_OLM_CONTROLLER="openshift-operator-controller"
    else
      NAMESPACE_OLM_CONTROLLER="olmv1-system"
    fi
  fi
  debugf "Using operator-controller namespace: ${NAMESPACE_OLM_CONTROLLER}"

  # OpenShift IIB is rebuilt into the internal registry under <project>/iib:...
  # (ocp_install uses "rhdh"). Derive the project from the image ref instead of
  # assuming the RHDH app deploy namespace (e.g. showcase).
  IMAGE_NAMESPACE="rhdh"
  if [[ "${newIIBImage}" =~ ^image-registry\.openshift-image-registry\.svc:5000/([^/]+)/ ]]; then
    IMAGE_NAMESPACE="${BASH_REMATCH[1]}"
  fi
  debugf "Using image namespace for OLM v1 puller grants: ${IMAGE_NAMESPACE}"

  if ! prepare_olm_v1_secrets "${NAMESPACE_CATALOGD}" "${NAMESPACE_OLM_CONTROLLER}" "${IMAGE_NAMESPACE}"; then
    dump_olm_v1_diagnostics "${CATALOGSOURCE_NAME}"
    exit 1
  fi

  # Delete existing ClusterCatalog to force re-index
  invoke_cluster_cli delete clustercatalog "${CATALOGSOURCE_NAME}" --ignore-not-found

  echo "apiVersion: olm.operatorframework.io/v1
kind: ClusterCatalog
metadata:
  name: ${CATALOGSOURCE_NAME}
  labels:
    olm.operatorframework.io/metadata.name: ${CATALOGSOURCE_NAME}
spec:
  source:
    type: Image
    image:
      ref: ${newIIBImage}
" > "$TMPDIR"/ClusterCatalog.yml && invoke_cluster_cli apply -f "$TMPDIR"/ClusterCatalog.yml

  infof "Waiting for ClusterCatalog/${CATALOGSOURCE_NAME} Serving (timeout 300s)..."
  if ! invoke_cluster_cli wait "clustercatalog/${CATALOGSOURCE_NAME}" --for=condition=Serving --timeout=300s; then
    errorf "ClusterCatalog/${CATALOGSOURCE_NAME} did not become Serving within 300s (check openshift-config/pull-secret and image-puller RBAC if on OpenShift)"
    dump_olm_v1_diagnostics "${CATALOGSOURCE_NAME}"
    exit 1
  fi

  if [[ -z "${TO_INSTALL}" ]]; then
    echo
    echo "Done. ClusterCatalog '${CATALOGSOURCE_NAME}' is Serving."
    echo "To install the operator, create a ClusterExtension, ServiceAccount, and ClusterRoleBinding."
    exit 0
  fi

  # Create namespace if needed
  if ! invoke_cluster_cli get namespace "$NAMESPACE_SUBSCRIPTION" > /dev/null 2>&1; then
    debugf "Namespace $NAMESPACE_SUBSCRIPTION does not exist; creating it"
    invoke_cluster_cli create namespace "$NAMESPACE_SUBSCRIPTION"
  fi

  # ServiceAccount for ClusterExtension installer
  SA_NAME="${OPERATOR_NAME_TO_INSTALL}-installer"
  echo "apiVersion: v1
kind: ServiceAccount
metadata:
  name: ${SA_NAME}
  namespace: ${NAMESPACE_SUBSCRIPTION}
" > "$TMPDIR"/ServiceAccount.yml && invoke_cluster_cli apply -f "$TMPDIR"/ServiceAccount.yml

  # ClusterRoleBinding: cluster-admin is used because deriving the minimal RBAC for
  # each operator version is fragile and OLM v1 does not yet provide tooling to
  # auto-discover required permissions. This script is intended for CI/testing only.
  CRB_NAME="${OPERATOR_NAME_TO_INSTALL}-installer-binding"
  echo "apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: ${CRB_NAME}
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: cluster-admin
subjects:
- kind: ServiceAccount
  name: ${SA_NAME}
  namespace: ${NAMESPACE_SUBSCRIPTION}
" > "$TMPDIR"/ClusterRoleBinding.yml && invoke_cluster_cli apply -f "$TMPDIR"/ClusterRoleBinding.yml

  if [[ "${IS_OPENSHIFT}" = "true" ]]; then
    if ! oc policy add-role-to-user system:image-puller "system:serviceaccount:${NAMESPACE_SUBSCRIPTION}:${SA_NAME}" -n "${IMAGE_NAMESPACE}"; then
      errorf "Failed to grant image-puller to installer SA '${SA_NAME}' in namespace ${IMAGE_NAMESPACE}"
      dump_olm_v1_diagnostics "${CATALOGSOURCE_NAME}" "${OPERATOR_NAME_TO_INSTALL}"
      exit 1
    fi
  fi

  # Create ClusterExtension
  echo "apiVersion: olm.operatorframework.io/v1
kind: ClusterExtension
metadata:
  name: ${OPERATOR_NAME_TO_INSTALL}
spec:
  namespace: ${NAMESPACE_SUBSCRIPTION}
  serviceAccount:
    name: ${SA_NAME}
  source:
    sourceType: Catalog
    catalog:
      packageName: ${OPERATOR_NAME_IN_CS}$(if [[ -n "${OLM_CHANNEL}" ]]; then echo "
      channels:
      - ${OLM_CHANNEL}"; fi)
      selector:
        matchLabels:
          olm.operatorframework.io/metadata.name: ${CATALOGSOURCE_NAME}
  install:
    preflight:
      crdUpgradeSafety:
        enforcement: None
" > "$TMPDIR"/ClusterExtension.yml && invoke_cluster_cli apply -f "$TMPDIR"/ClusterExtension.yml

  infof "Waiting for ClusterExtension/${OPERATOR_NAME_TO_INSTALL} Installed (timeout 300s)..."
  if ! invoke_cluster_cli wait "clusterextension/${OPERATOR_NAME_TO_INSTALL}" --for=condition=Installed --timeout=300s; then
    errorf "ClusterExtension/${OPERATOR_NAME_TO_INSTALL} did not become Installed within 300s"
    dump_olm_v1_diagnostics "${CATALOGSOURCE_NAME}" "${OPERATOR_NAME_TO_INSTALL}"
    exit 1
  fi

  # When installing RHDH, wait until the Backstage CRD is Established (not merely present).
  if [[ "${OPERATOR_NAME_IN_CS}" == "rhdh" || "${OPERATOR_NAME_TO_INSTALL}" == "rhdh" ]]; then
    infof "Waiting for CRD backstages.rhdh.redhat.com Established (timeout 300s)..."
    if ! invoke_cluster_cli wait --for=condition=Established crd/backstages.rhdh.redhat.com --timeout=300s; then
      errorf "CRD backstages.rhdh.redhat.com was not Established within 300s"
      dump_olm_v1_diagnostics "${CATALOGSOURCE_NAME}" "${OPERATOR_NAME_TO_INSTALL}"
      exit 1
    fi
  fi

  # Post-install output
  CLUSTER_ROUTER_BASE=$(invoke_cluster_cli get ingress.config.openshift.io/cluster '-o=jsonpath={.spec.domain}' 2>/dev/null || true)

  echo "
Done. ClusterExtension '${OPERATOR_NAME_TO_INSTALL}' is Installed via OLM v1.

To create an RHDH instance:
${CR_EXAMPLE}
"

  if [[ -n "${CLUSTER_ROUTER_BASE}" ]]; then
    echo "
Once deployed, Developer Hub will be available at
https://backstage-developer-hub-${NAMESPACE_SUBSCRIPTION}.${CLUSTER_ROUTER_BASE}
"
  fi

else
  # ===== OLM v0 path: CatalogSource + Subscription + OperatorGroup =====

  NAMESPACE_CATALOGSOURCE="olm"
  if [[ "${IS_OPENSHIFT}" = "true" ]]; then
    NAMESPACE_CATALOGSOURCE="openshift-marketplace"
  fi

  # Delete existing CatalogSource first to force OLM to re-pull the image.
  # Without this, if the tag is unchanged but the digest changed (rebuilt IIB), OLM reports "unchanged" and never re-indexes.
  invoke_cluster_cli delete catalogsource "${CATALOGSOURCE_NAME}" -n "${NAMESPACE_CATALOGSOURCE}" --ignore-not-found

  GRPC_POD_CONFIG=""
  if [[ -n "${IIB_BUILD_ARCH}" ]]; then
    # The rebuilt IIB only runs on its build architecture, so keep the catalog pod off nodes of other architectures.
    grpc_node_selector="    nodeSelector:
      kubernetes.io/os: linux
      kubernetes.io/arch: ${IIB_BUILD_ARCH}
"
    # Setting grpcPodConfig at all makes the CatalogSource CRD default
    # securityContextConfig to "legacy", and OLM then builds a catalog pod that
    # PodSecurity "restricted" rejects before it is created (reported as a
    # RegistryServerError). Pin the restricted profile when the catalog
    # namespace enforces it; on namespaces without that label leave the field
    # alone so the pre-existing legacy behavior is unchanged.
    psa_enforce=""
    psa_enforce="$(invoke_cluster_cli get namespace "${NAMESPACE_CATALOGSOURCE}" -o jsonpath='{.metadata.labels.pod-security\.kubernetes\.io/enforce}' 2>/dev/null || true)"
    grpc_security_context=""
    if [[ "${psa_enforce}" == "restricted" ]]; then
      grpc_security_context="    securityContextConfig: restricted
"
    fi
    GRPC_POD_CONFIG="  grpcPodConfig:
${grpc_security_context}${grpc_node_selector}"
  else
    warnf "Could not determine the architecture of the rebuilt IIB; the catalog pod may fail to start on clusters with nodes of multiple architectures" >&2
  fi

  echo "apiVersion: operators.coreos.com/v1alpha1
kind: CatalogSource
metadata:
  name: ${CATALOGSOURCE_NAME}
  namespace: ${NAMESPACE_CATALOGSOURCE}
spec:
  sourceType: grpc
  image: ${newIIBImage}
${GRPC_POD_CONFIG}  secrets:
  - internal-reg-auth-for-rhdh
  - internal-reg-ext-auth-for-rhdh
  publisher: ${DISPLAY_NAME_SUFFIX}
  displayName: ${DISPLAY_NAME_SUFFIX}
" > "$TMPDIR"/CatalogSource.yml && invoke_cluster_cli apply -f "$TMPDIR"/CatalogSource.yml

  OPERATOR_GROUP_MANIFEST="
apiVersion: operators.coreos.com/v1
kind: OperatorGroup
metadata:
  name: ${OPERATOR_GROUP_NAME}
  namespace: ${NAMESPACE_SUBSCRIPTION}
"

  SUBSCRIPTION_MANIFEST="
apiVersion: operators.coreos.com/v1alpha1
kind: Subscription
metadata:
  name: ${OPERATOR_NAME_TO_INSTALL}
  namespace: ${NAMESPACE_SUBSCRIPTION}
spec:
$(if [[ -n "${OLM_CHANNEL}" ]]; then echo "  channel: ${OLM_CHANNEL}"; fi)
  installPlanApproval: ${INSTALL_PLAN_APPROVAL}
  name: ${OPERATOR_NAME_IN_CS}
  source: ${CATALOGSOURCE_NAME}
  sourceNamespace: ${NAMESPACE_CATALOGSOURCE}
"

  if [[ -z "${TO_INSTALL}" ]]; then
    echo
    echo -n "Done. "
    if [[ "${IS_OPENSHIFT}" = "true" ]]; then
      echo "Now log into the OCP web console as an admin, then go to Operators > OperatorHub, search for Red Hat Developer Hub, and install the Red Hat Developer Hub Operator."
    else
      echo "To install the operator, you will need to create an OperatorGroup and a Subscription. You can do so with the following command:

cat <<EOF | kubectl -n ${NAMESPACE_SUBSCRIPTION} apply -f -
${OPERATOR_GROUP_MANIFEST}
---
${SUBSCRIPTION_MANIFEST}
EOF
"
    fi
    exit 0
  fi

  # Create project if necessary
  if ! invoke_cluster_cli get namespace "$NAMESPACE_SUBSCRIPTION" > /dev/null 2>&1; then
    debugf "Namespace $NAMESPACE_SUBSCRIPTION does not exist; creating it"
    invoke_cluster_cli create namespace "$NAMESPACE_SUBSCRIPTION"
  fi

  # Create OperatorGroup to allow installing all-namespaces operators in $NAMESPACE_SUBSCRIPTION
  debugf "Creating OperatorGroup to allow all-namespaces operators to be installed"
  echo "${OPERATOR_GROUP_MANIFEST}" > "$TMPDIR"/OperatorGroup.yml && invoke_cluster_cli apply -f "$TMPDIR"/OperatorGroup.yml

  # Create subscription for operator
  echo "${SUBSCRIPTION_MANIFEST}" > "$TMPDIR"/Subscription.yml && invoke_cluster_cli apply -f "$TMPDIR"/Subscription.yml

  if [[ "${IS_OPENSHIFT}" = "true" ]]; then
    OCP_CONSOLE_ROUTE_HOST=$(invoke_cluster_cli get route console -n openshift-console -o=jsonpath='{.spec.host}')
    CLUSTER_ROUTER_BASE=$(invoke_cluster_cli get ingress.config.openshift.io/cluster '-o=jsonpath={.spec.domain}')
    echo -n "

To install, go to:
https://${OCP_CONSOLE_ROUTE_HOST}/catalog/ns/${NAMESPACE_SUBSCRIPTION}?catalogType=OperatorBackedService

Or "
  else
    echo -n "

To install on Kubernetes:

1. Register an account on registry.redhat.io if you don't already have one.

2. Create an image pull secret to enable pulling the RHDH Database image from registry.redhat.io:

kubectl -n ${NAMESPACE_SUBSCRIPTION} create secret docker-registry rh-pull-secret \\
    --docker-server=registry.redhat.io \\
    --docker-username=\"<user_name>\" \\
    --docker-password=\"<password>\" \\
    --docker-email=\"<email>\"

3. Add the pull secret to the namespace default service account:

kubectl -n ${NAMESPACE_SUBSCRIPTION} patch serviceaccount default -p '{\"imagePullSecrets\": [{\"name\": \"rh-pull-secret\"}]}'

4. And then "
  fi

  echo "run this to create an RHDH instance:
${CR_EXAMPLE}
"

  if [[ "${IS_OPENSHIFT}" = "true" ]]; then
    echo "
Once deployed, Developer Hub will be available at
https://backstage-developer-hub-${NAMESPACE_SUBSCRIPTION}.${CLUSTER_ROUTER_BASE}
"
  fi
fi
