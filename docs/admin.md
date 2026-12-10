# Administrator Guide

This guide is intended for the Backstage Operator administrator who:

* Possesses sufficient knowledge and rights to configure Kubernetes clusters and cluster-scoped objects.
* Has acquired enough understanding to configure and support the Backstage Operator (with the assistance of this document).
* Is not necessarily an expert in Backstage functionality and configuration.

## Default Backstage instance configuration

The Backstage Operator operates at the cluster level, enabling management of multiple Backstage instances (Custom Resources).

Each Backstage Custom Resource (CR) governs the creation, modification, and deletion of a set of Kubernetes objects.

The default shape of these objects is configured at the Operator level using YAML files containing Kubernetes manifests.

Default Configuration is implemented as a ConfigMap named `backstage-default-config`, deployed within the Kubernetes namespace where the operator is installed (usually `backstage-system` or `rhdh-operator`). This ConfigMap is mounted to the `/default-config` directory of the Backstage controller container.

See [Configuration](configuration.md) -> Default Configuration for more details.

### Operator Bundle configuration 

With Backstage Operator's Makefile you can generate bundle descriptor using *make bundle* command

Along with CSV manifest it generates default-config ConfigMap manifest, which can be modified and applied to Backstage Operator.

[//]: # (TODO: document how an administrator can make changes to the default operator configuration, using their own configuration file (perhaps based on the generated one), and apply it using `kubectl` or `oc`.

### Kustomize deploy configuration

Make sure use the current context in your kubeconfig file is pointed to correct place, change necessary part of your config/manager/default-config or just replace some of the file(s) with yours and run
``
make deploy
``

### Direct ConfigMap configuration

You can change default configuration by directly changing the default-config ConfigMap with kubectl like:

 - retrieve the current `default-config` from the cluster

``
kubectl get -n backstage-system configmap default-config > my-config.yaml
``

- modify the file in your editor of choice

- apply the updated configuration to your cluster

``
  kubectl apply -n backstage-system -f my-config.yaml
``

It has to be re-applied to the controller's container after being reconciled by kubernetes processes.

### Recommended Namespace for Operator Installation
It is recommended to deploy the Backstage Operator in a dedicated default namespace `backstage-system`. The cluster administrator can restrict access to the operator resources through RoleBindings or ClusterRoleBindings. On OpenShift, you can choose to deploy the operator in the `openshift-operators` namespace instead. However, you should keep in mind that the Backstage Operator shares the namespace with other operators and therefore any users who can create workloads in that namespace can get their privileges escalated from all operators' service accounts.

## Security Considerations

### Operator Namespace RBAC

The operator namespace (rhdh-operator) should be treated as a **privileged administrative zone**. Write access to resources in this namespace can affect all Backstage instances cluster-wide.

**Best Practices:**

1. **Restrict write access to cluster administrators only**
   - Application teams should **not** have edit rights in the operator namespace
   - Use separate namespaces for deploying Backstage instances (where application teams have full control)
   - Operator namespace access should be limited to platform/infrastructure teams

2. **Critical resources to protect:**
   - **Operator Deployment** - Controls operator behavior and configuration
   - **ConfigMaps** (`default-config`, `plugin-deps`, `plugin-registry-mirror`) - Define default configuration and plugin sources for all instances
   - **DevHubPluginCatalog CRs** - Define plugin catalogs merged into default configuration for all instances
   - **ServiceAccount and RBAC resources** - Control operator permissions
   - **Secrets** - May contain sensitive operator configuration

3. **Enable audit logging:**

   Monitor all changes to operator namespace resources. Example OpenShift audit policy rule:

   ```yaml
   - level: RequestResponse
     namespaces: ["rhdh-operator"]  
     verbs: ["create", "update", "patch", "delete"]
   ```

4. **Principle of least privilege:**
   - **Application teams**: Write access to their own namespace only (create/modify Backstage CRs)
   - **Platform team**: Write access to operator namespace (manage operator configuration)
   - Separation prevents a compromised application namespace from affecting other Backstage instances

**Why this matters:**

Any write access to the operator namespace allows modifying operator behavior and default configurations, which can affect all Backstage instances cluster-wide. For example:

- Modifying `default-config` changes the default deployment template for all instances
- Modifying `plugin-registry-mirror` can redirect plugin downloads for all instances
- Creating/modifying `DevHubPluginCatalog` CRs can inject malicious plugin definitions into the default configuration
- Modifying the operator Deployment can change operator behavior entirely

**Additional best practices for DevHubPluginCatalog:**

- Never use `skipTLSVerify: true` in production (default is `false`)
- Use `certificateAuthority` field for internal registries with custom CA certificates
- Consider digest-pinning catalog references for immutability: `oci://registry/catalog@sha256:...`

**Recommended RBAC setup:**

```yaml
# Example: Grant operator namespace admin to platform team only
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: platform-team-operator-admin
  namespace: rhdh-operator
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: admin
subjects:
- kind: Group
  name: platform-admins
  apiGroup: rbac.authorization.k8s.io

---
# Application teams get admin in their own namespaces only
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: app-team-namespace-admin
  namespace: my-backstage-namespace
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: admin
subjects:
- kind: Group
  name: app-team-developers
  apiGroup: rbac.authorization.k8s.io
```

### Plugin Source Security

**Recommended approach: OCI artifacts**

The primary and recommended method for distributing dynamic plugins is **OCI artifacts** (`oci://` references). Other formats (HTTPS, NPM, local files) are supported for compatibility.

**Production best practices:**

1. **Use digest-pinned OCI references**
   ```yaml
   # Recommended: immutable digest
   - package: oci://quay.io/rhdh/plugin@sha256:abc123...

   # Avoid: mutable tag
   - package: oci://quay.io/rhdh/plugin:latest
   ```

2. **For HTTPS: provide integrity hashes**
   ```yaml
   - package: https://example.com/plugin-1.0.0.tgz
     integrity: sha512-...
   ```

3. **For NPM: integrity from registry metadata**

   NPM packages use integrity from registry metadata when available. Consider providing explicit hashes:
   ```yaml
   - package: @backstage/plugin-catalog@1.0.0
     integrity: sha512-...  # optional
   ```

4. **Never use insecure options in production**
   - `INSECURE=true` - plaintext HTTP for OCI
   - `SKIP_TLS_VERIFY=true` - disables TLS verification
   - `SKIP_INTEGRITY_CHECK=true` - disables NPM integrity checks

### Use Cases

#### Airgapped environment

When creating the Backstage CR, the Operator will try to create a Backstage Pod, deploying:
- Backstage Container from the image, configured in *(deployment.yaml).spec.template.spec.Containers[].image*
- Init Container (applied for RHDH configuration, usually the same as Backstage Container)

Also, if Backstage CR configured with *EnabledLocalDb*,  it will create a PostgreSQL container pod, configured in *(db-statefulset.yaml).spec.template.spec.Containers[].image*

By default, the Backstage Operator is configured to use publicly available images.
If you plan to deploy to a [restricted environment](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/disconnected_environments/olm-restricted-networks),
you will need to configure your cluster or network to allow these images to be pulled.
For the list of related images deployed by the Operator, see the `RELATED_IMAGE_*` env vars or `relatedImages` section of the [CSV](../bundle/manifests/backstage-operator.clusterserviceversion.yaml).
See also https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/disconnected_environments/olm-restricted-networks

#### Plugin Registry Mirroring

In air-gapped environments, Backstage dynamic plugins distributed as OCI artifacts need to be mirrored to internal registries. The Backstage Operator supports optional plugin registry mirroring that automatically transforms plugin package URLs to use your internal mirror registries.

The mirror configuration uses the same format and matching rules as OpenShift's [ImageDigestMirrorSet (IDMS)](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/images/image-configuration-classic#images-configuration-registry-mirror_image-configuration) and [ImageTagMirrorSet (ITMS)](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/images/image-configuration-classic#images-configuration-registry-mirror_image-configuration), making it familiar to OpenShift administrators and allowing direct reuse of existing IDMS/ITMS configurations.

**Important:** Unlike OpenShift's IDMS (digest-only) and ITMS (tag-only) which only mirror specific pull types, the operator's mirror configuration works for **both tag-based** (`:v1.0`) **and digest-based** (`@sha256:...`) plugin references. This is because the operator performs application-level URL transformation before the init container pulls plugins, rather than container runtime-level mirroring like IDMS/ITMS.

**How it works:**

- The operator reads mirror configuration from an optional ConfigMap mounted at `/plugins-mirror/mirrors.yaml`
- Plugin package URLs with `oci://` prefix are transformed using IDMS-style matching rules before being written to the init container's package list
- Only OCI URLs are transformed - npm packages, HTTP URLs, and file paths remain unchanged
- The transformed URLs are visible in the Backstage CR status under `status.plugins`

**Configuration:**

1. Create a ConfigMap named `plugin-registry-mirror` in the operator's namespace (usually `backstage-system` or `rhdh-operator`):

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: plugin-registry-mirror
  namespace: rhdh-operator  # Must be in operator namespace
data:
  mirrors.yaml: |
    # Mirror configuration for plugin OCI images
    # Works for both tag-based (:v1.0) and digest-based (@sha256:...) references
    imageMirrors:
    # Mirror quay.io to internal registry
    - source: quay.io
      mirrors:
      - my-registry.example.com/quay-mirror

    # Mirror Red Hat registry
    - source: registry.redhat.io
      mirrors:
      - my-registry.example.com/redhat-mirror

    # Multiple mirrors (first is used, others ignored)
    - source: ghcr.io
      mirrors:
      - primary-mirror.example.com/ghcr
      - backup-mirror.example.com/ghcr
```

2. Restart the operator pod to load the configuration:

```bash
kubectl rollout restart deployment rhdh-operator -n rhdh-operator
```

3. Verify the transformed URLs in your Backstage CR status:

```bash
kubectl get backstage my-backstage -o jsonpath='{.status.plugins}' | jq
```

**Mirroring rules (based on IDMS):**

- **Most specific namespace match**: When multiple sources match a plugin URL, the longest/most specific source wins. For example, if you have both `quay.io` and `quay.io/rhdh` configured, a plugin from `oci://quay.io/rhdh/plugin:1.0` will use the `quay.io/rhdh` mirror configuration.
- **Only OCI URLs are mirrored**: Plugins specified as `oci://registry.example.com/plugin:tag` or `oci://registry.example.com/plugin@sha256:...` are transformed. npm packages (`@scope/package`), HTTP URLs (`https://...`), and file paths are not affected.
- **First mirror is used**: If multiple mirrors are specified for a source, only the first one is used (fallback support may be added in future versions).

**For OpenShift users with existing IDMS/ITMS:**

You can copy mirror entries from your existing ImageDigestMirrorSet or ImageTagMirrorSet:

```bash
# Extract entries from IDMS
oc get imagedigestmirrorset rhdh-plugins -o jsonpath='{.spec.imageDigestMirrors}' | \
  yq -P 'imageMirrors: .' > mirrors.yaml

# OR extract entries from ITMS
oc get imagetagmirrorset rhdh-plugins -o jsonpath='{.spec.imageTagMirrors}' | \
  yq -P 'imageMirrors: .' > mirrors.yaml

# Create ConfigMap from the mirror configuration
oc create configmap plugin-registry-mirror \
  --from-file=mirrors.yaml \
  -n rhdh-operator
```

**Important notes:**

- The ConfigMap must be created **before** the operator starts, or the operator must be restarted after creating/updating the ConfigMap
- Configuration changes require operator pod restart (acceptable for air-gap scenarios where mirrors rarely change)
- If the ConfigMap doesn't exist, no mirroring is applied (default behavior)
- The operator deployment already includes the volume mount configuration with `optional: true`, so the operator will start successfully whether or not the ConfigMap exists


### Installing Operator on Openshift cluster
https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/operators/administrator-tasks#olm-adding-operators-to-a-cluster 

## Memory Optimization for Large Clusters

The Backstage Operator watches Secrets and ConfigMaps to detect changes to external configuration referenced by Backstage CRs. While the controller uses predicates to filter which resources trigger reconciliation events, the underlying controller-runtime cache loads metadata for ALL Secrets and ConfigMaps in the cluster regardless of labels. On large clusters with tens of thousands of Secrets/ConfigMaps, this metadata-only cache can consume significant memory, even though only a small fraction of these resources are actually used by Backstage instances.
To address this, the Backstage Operator supports an optional cache-level label filtering mechanism. 
This allows the operator to only cache Secrets and ConfigMaps that are explicitly labeled for use with Backstage, significantly reducing memory consumption on clusters with many unused resources.

**NOTE: Enabling cache label filtering is a breaking change. Once enabled, any Secret or ConfigMap that should be visible to the operator must be labeled accordingly. Existing Backstage instances that reference unlabeled resources will fail to function correctly until those resources are labeled.**

#### Configuration

Cache-level label filtering can be enabled through:
* `ENABLE_CACHE_LABEL_FILTER=true` environment variable
* `--enable-cache-label-filter` command-line flag.

When enabled, the manager's cache is configured to only store Secrets and ConfigMaps that have the label `rhdh.redhat.com/external-config=true`. This happens at the cache initialization level, preventing unwanted resources from ever being loaded into memory, rather than just filtering events after caching.

**For OLM-based deployments:**

**Option 1:**
Edit the Subscription to add the environment variable:

```yaml
spec:
  config:
    env:
      - name: "ENABLE_CACHE_LABEL_FILTER"
        value: "true"
```

**Option 2:**
Edit the CSV to add the argument:
```yaml
spec:
  template:
    spec:
      containers:
      - name: manager
        args:
        - --enable-cache-label-filter
```

**For direct deployments (kustomize):**

Edit `config/manager/manager.yaml`:
```yaml
spec:
  template:
    spec:
      containers:
      - name: manager
        args:
        - --enable-cache-label-filter
```

Then deploy:
```bash
make deploy
```

**For local testing:**

```bash
make run ARGS="--enable-cache-label-filter"
```

#### Labeling Resources

When cache label filtering is enabled, you must label any Secret or ConfigMap that should be visible to the operator. In particular all the ConfigMaps and Secrets referenced in a Backstage CR spec.application, such as those used for app-config, external configuration, database credentials, etc should be labeled:

```yaml
metadata:
  name: my-backstage-secret
  namespace: my-namespace
  labels:
    rhdh.redhat.com/external-config: "true"
...
```

## Profiling the operator

From operator 2.2.0, the manager can serve Go pprof profiles. The endpoint stays off unless `PPROF_BIND_ADDRESS` is set. The operator reads that variable when the process starts. A running pod does not pick up a later change.

Set the value to `127.0.0.1:6060`. That listens on the pod loopback, which is what a port-forward and must-gather use. Do not create a Service or a Route for port 6060. A value of `:6060` listens on every interface. An empty value or `0` leaves the endpoint off.

After the new pod is running, the log says `pprof endpoint enabled` with the address, or `pprof endpoint disabled (default)`.

**For OLM-based deployments:**

Edit the Subscription and add the variable next to any existing entries under `spec.config.env`:

```yaml
spec:
  config:
    env:
      - name: PPROF_BIND_ADDRESS
        value: 127.0.0.1:6060

```

Saving the Subscription rolls the operator pod. The new pod reads the variable at startup.

### Collect a profile

The operator image does not include curl. Forward the port from your machine:

```bash
oc port-forward -n rhdh-operator deploy/rhdh-operator 6060:6060
```

In another terminal:

```bash
curl -sS http://127.0.0.1:6060/debug/pprof/heap -o heap.pb
curl -sS http://127.0.0.1:6060/debug/pprof/allocs -o allocs.pb
```

`kubectl exec` into the operator container cannot collect the profile, because that container has no HTTP client. The endpoint is on pod loopback, so a port-forward is the way to reach it.

### Analyze a profile

`heap` is memory currently in use. `allocs` is memory allocated since the process started.

```bash
go tool pprof -top heap.pb
go tool pprof -http=:8080 heap.pb
```

Use these when the operator is close to its memory limit or its memory keeps growing. The profile shows where the memory is held. It does not by itself prove a leak.

### Security

The profile contains stack traces from the operator process. Keep `PPROF_BIND_ADDRESS` on `127.0.0.1:6060`. Reach it with `oc port-forward` or `kubectl port-forward`. Do not publish port 6060 with a Service or a Route.

## Resource Deletion Policy

When the Backstage CR configuration changes in a way that makes certain resources no longer needed (for example, switching from local database to external database), the operator **does not automatically delete** those orphaned resources.

This is by design: automatic deletion of resources could lead to unexpected data loss. For example, deleting a local PostgreSQL PersistentVolumeClaim would permanently destroy all Backstage data stored in that database.

**Users are responsible for manually cleaning up resources they no longer need.**

To identify resources created by the operator for a specific Backstage instance, look for resources with matching labels in the same namespace:

```bash
oc get all,configmap,pvc,secret -l app.kubernetes.io/name=backstage,app.kubernetes.io/instance=<cr-name> -n <namespace>
```

This command queries multiple resource types at once: `all` covers common resources (Pods, Services, Deployments, StatefulSets), while `configmap`, `pvc` and `secret` are added explicitly as they're not included in `all`.

**Note:** The local PostgreSQL PVC (created via StatefulSet volumeClaimTemplates) uses different labels and is not included in the above query. To find it:

```bash
oc get pvc -n <namespace> | grep backstage-psql-<cr-name>
```

Review carefully before deleting, especially PersistentVolumeClaims which contain data.

## Instance Idling

The Operator supports idling and waking Backstage instances via the `rhdh.redhat.com/idle` annotation on the Backstage CR. When set to `"true"`, the Operator scales all managed workloads (Backstage Deployment or StatefulSet, and the local DB StatefulSet if enabled) to zero replicas in the same namespace as the CR.

When the annotation is removed, the next reconciliation restores replicas to their normal values.

When the local DB is disabled (`spec.database.enableLocalDb: false`), only the Backstage Deployment is affected.

### Idling an instance

```bash
kubectl annotate backstage <cr-name> rhdh.redhat.com/idle=true
```

After reconciliation, the status condition will show:

```yaml
- type: Deployed
  status: "True"
  reason: Deployed
  message: "0/0 replicas ready (Idled)"
```

> **Note:** To determine if an instance is idled, check the `rhdh.redhat.com/idle` annotation on the Backstage CR. Absence of this annotation means the instance is not idled.

### Waking an instance

```bash
kubectl annotate backstage <cr-name> rhdh.redhat.com/idle-
```

The status condition transitions back to its normal deployed state.