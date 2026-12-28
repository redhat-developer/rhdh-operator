# Configuration

It is highly recommended to read the [Design](design.md) document to understand the components that make up Backstage.

## Table of Contents
- [Default Configuration](#default-configuration)
  - [Default Configuration Files](#default-configuration-files)
  - [Default Mount Path](#default-mount-path)
  - [Annotations](#annotations)
    - [rhdh.redhat.com/mount-path](#rhdhredhatcommount-path-to-configure-mount-path)
    - [rhdh.redhat.com/containers](#rhdhredhatcomcontainers-for-mounting-volume-to-specific-containers)
  - [Metadata Generation](#metadata-generation)
  - [Multi Objects](#multi-objects)
  - [Default Base URLs](#default-base-urls)
  - [Flavours](#flavours)
    - [Key Capabilities](#key-capabilities)
    - [Available Flavours](#available-flavours)
    - [Usage](#usage)
    - [Technical Details](#technical-details)
- [Raw Configuration](#raw-configuration)
- [Custom Resource Spec](#custom-resource-spec)
  - [Application Configuration](#application-configuration)
    - [app-config](#app-config)
    - [Extra Files](#extra-files)
      - [PersistentVolumeClaims](#persistentvolumeclaims)
    - [Extra Environment Variables](#extra-environment-variables)
    - [Dynamic Plugins](#dynamic-plugins)
    - [Route](#route)
  - [Deployment Configuration](#deployment-configuration)
    - [Deployment Kind](#deployment-kind) 
    - [Deployment Patching](#deployment-patching)
  - [Database Configuration](#database-configuration)

## Default Configuration
  
The Default Configuration defines the structure of all Backstage instances within a cluster. It consists of a set of YAML manifests that define Kubernetes resources for a Backstage instance. This configuration is located in the `*-default-config` ConfigMap in the Backstage operator namespace (usually called **backstage-system** or **backstage-operator**) and mounted to the `/default-config` directory of the Backstage controller container.

![Backstage Default ConfigMap and CR](images/backstage_admin_configmap_and_cr.jpg)

### Default Configuration Files

| Key/File Name                            | Object Kind                             | Object Name                         | Mandatory    | Multi | Version  | Notes                                                |
|------------------------------------------|-----------------------------------------|-------------------------------------|--------------|-------|----------|------------------------------------------------------|
| deployment.yaml                          | appsv1.Deployment or appsv1.StatefulSet | backstage-<cr-name>                 | Yes          | No    | >=0.1.x* | Backstage deployment, StatefulSet available from 0.9 |
| service.yaml                             | corev1.Service                          | backstage-<cr-name>                 | Yes          | No    | >=0.1.x  | Backstage Service                                    |
| db-statefulset.yaml                      | appsv1.StatefulSet                      | backstage-psql-<cr-name>            | For local DB | No    | >=0.1.x  | PostgreSQL StatefulSet                               |
| db-service.yaml                          | corev1.Service                          | backstage-psql-<cr-name>            | For local DB | No    | >=0.1.x  | PostgreSQL Service                                   |
| db-secret.yaml                           | corev1.Secret                           | backstage-psql-secret-<cr-name>     | For local DB | No    | >=0.1.x  | Secret to connect Backstage to PGSQL                 |
| route.yaml                               | openshift.Route                         | backstage-<cr-name>                 | No (for OCP) | No    | >=0.1.x  | Route exposing Backstage service                     |
| app-config.yaml                          | corev1.ConfigMap                        | backstage-appconfig-<cr-name>       | No           | Yes   | >=0.2.x* | Backstage app-config.yaml, multi-object 0.10         |
| configmap-files.yaml                     | corev1.ConfigMap                        | backstage-files-<cr-name>           | No           | Yes   | >=0.2.x* | File from configMap, multi-object from 0.10          |
| configmap-envs.yaml                      | corev1.ConfigMap                        | backstage-envs-<cr-name>            | No           | Yes   | >=0.2.x  | Env vars from ConfigMap, multi-object from 0.10      |
| secret-files.yaml                        | []corev1.Secret                         | backstage-files-<cr-name>           | No           | Yes   | >=0.2.x  | Backstage config file inclusions from Secret         |
| secret-envs.yaml                         | []corev1.Secret                         | backstage-envs-<cr-name>            | No           | Yes   | >=0.2.x  | Backstage environment variables from Secret          |
| [dynamic-plugins.yaml](#dynamic-plugins) | corev1.ConfigMap                        | backstage-dynamic-plugins-<cr-name> | No           | No    | >=0.2.x  | Dynamic plugins configuration                        |
| pvcs.yaml                                | []corev1.PersistentVolumeClaim          | backstage-<cr-name>-<pvc-name>      | No           | Yes   | >=0.4.x  | List of PVC objects to be mounted to containers      |
| networkpolicy.yaml                       | []networkingv1.NetworkPolicy            | backstage-netpol-<cr-name>-<np-name>, backstage-db-netpol-<cr-name>-<np-name>| No           | Yes   | >=2.0.x | NetworkPolicies for backend and PostgreSQL pods      |

**Meanings of "Mandatory" Column:**
- **Yes** - Must be configured; deployment will fail otherwise.
- **For local DB** - Has to be configured if `spec.enableLocalDb` is `true` (or unset) in the Backstage CR.
- **No** - Optional configuration.
- **No (for OCP)** - Optional configuration, working in Openshift only.
  
You can see examples of default configurations as part of the [Operator Profiles](../config/profile) in the **default-config** directory.

### Default mount path

Some objects, such as: app-config, configmap-files, secret-files, dynamic-plugins, pvcs, are mounted to the Backstage Container as files or directories. Default mount path is Container's WorkingDir, if not defined it falls to "/opt/app-root/src". 

### Annotations

We use annotations to configure some objects. The following annotations are supported:

#### rhdh.redhat.com/mount-path to configure mount path.

If specified, the object will be mounted to the specified path, otherwise [Default mount path](#default-mount-path) will ve used. 
It is possible to specify relative path, which will be appended to the default mount path.

Supported objects: **pvcs, secret-files**, **configmap-files**.

Examples:

_**pvcs.yaml**_
```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: myclaim
  annotations:
    rhdh.redhat.com/mount-path: /mount/path/from/annotation
...
```
  
In the example above the PVC called **myclaim** will be mounted to **/mount/path/from/annotation** directory

_**secret-files.yaml**_
```yaml
apiVersion: v1
kind: Secret
metadata:
  name: mysecret
  annotations:
    rhdh.redhat.com/mount-path: /mount/path/from/annotation
...
```
In the example above the Secret called **mysecret** will be mounted to **/mount/path/from/annotation** directory

#### rhdh.redhat.com/containers for mounting volume to specific container(s)

Supported objects: **pvcs, secret-files, secret-envs**.

Options:

* No or empty annotation: the volume will be mounted to the Backstage container only
* \* (asterisk): the volume will be mounted to all the containers
* Otherwise, container names separated by commas will be used

Examples:

_**pvcs.yaml**_
```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: myclaim
  annotations:
    rhdh.redhat.com/containers: "init-dynamic-plugins,backstage-backend"
...
```
In the example above the PVC called **myclaim** will be mounted to **init-dynamic-plugins** and **backstage-backend** containers

_**secret-envs.yaml**_

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: mysecret
  annotations:
    rhdh.redhat.com/containers: "*"
...
```
In the example above the PVC called **myclaim** will be mounted to all the containers

#### rhdh.redhat.com/sub-path to configure volume mount behavior

This annotation controls whether volumes are mounted as directories or individual files with [subPath](https://kubernetes.io/docs/concepts/storage/volumes/#using-subpath). The annotation value determines the mounting strategy:

Supported objects: **configmap-files**, **secret-files**.

Options:

* No or empty annotation: mount as directory (without subPath)
* `*` (asterisk): mount each key as individual file with subPath
* Specific value (e.g., `"myfile.yaml"`): mount only that specific key as file with subPath

**Important:** Volumes mounted with subPath are not [automatically updated by Kubernetes](https://kubernetes.io/docs/tasks/configure-pod-container/configure-pod-configmap/#mounted-configmaps-are-updated-automatically). The Operator watches such ConfigMaps/Secrets and refreshes the Backstage Pod when they change.

Examples:

_**configmap-files.yaml** - Mount all files individually_
```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: my-files
  annotations:
    rhdh.redhat.com/sub-path: "*"
data:
  file1.yaml: |
    content: data1
  file2.yaml: |
    content: data2
```
In the example above, files will be mounted individually as `/opt/app-root/src/file1.yaml` and `/opt/app-root/src/file2.yaml`

_**configmap-files.yaml** - Mount specific file only_
```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: my-config
  annotations:
    rhdh.redhat.com/sub-path: "config.yaml"
data:
  config.yaml: |
    key: value
  other.yaml: |
    ignored: data
```
In the example above, only `config.yaml` will be mounted as `/opt/app-root/src/config.yaml`, `other.yaml` is ignored

_**configmap-files.yaml** - Mount as directory (no subPath)_
```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: my-dir
data:
  file1.yaml: |
    content: data1
  file2.yaml: |
    content: data2
```
In the example above, ConfigMap will be mounted as directory `/opt/app-root/src/my-dir/` containing both files. This mount will be automatically updated by Kubernetes when the ConfigMap changes.

### Metadata Generation
  
For Backstage to function consistently at runtime, certain metadata values need to be predictable. Therefore, the Operator generates values according to the following rules. Any value for these fields specified in either Default or Raw Configuration will be replaced by the generated values.

For All the objects **metadata.name** is generated according to the rules defined in the [Default Configuration files](#default-configuration-files), column **Object name**. <cr-name> means a Name of Backstage Custom Resource owning this configuration.
For example, Backstage CR named **mybackstage** will create K8s Deployment resource called **backstage-mybackstage**. Specific, per-object generated metadata described below.

* deployment.yaml
    - `spec.selector.matchLabels[rhdh.redhat.com/app] = backstage-<cr-name>`
    - `spec.template.metadata.labels[rhdh.redhat.com/app] = backstage-<cr-name>`
* service.yaml
    - `spec.selector[rhdh.redhat.com/app] = backstage-<cr-name>`
* db-statefulset.yaml
    - `spec.selector.matchLabels[rhdh.redhat.com/app] = backstage-psql-<cr-name>`
    - `spec.template.metadata.labels[rhdh.redhat.com/app] = backstage-psql-<cr-name>`
* db-service.yaml
    - `spec.selector[rhdh.redhat.com/app] = backstage-psql-<cr-name>`
* networkpolicy.yaml
    - Backend policies: `spec.podSelector.matchLabels[rhdh.redhat.com/app] = backstage-<cr-name>`
    - DB policies (when local DB is enabled): `spec.podSelector.matchLabels[rhdh.redhat.com/app] = backstage-psql-<cr-name>`
    - The placeholder value in `podSelector.matchLabels` (`backstage` vs `backstage-psql`) determines whether a policy targets the backend or the database at runtime
    - DB-scoped policies are filtered out when `spec.database.enableLocalDb` is `false`
    - When local DB is disabled, the `allow-psql-egress` policy allows egress on port 5432 to any destination (for external databases)
    - The `allow-redis-egress` policy allows egress on port 6379 TCP to any destination (Redis is not deployed by the operator; users bring their own)
    - The `allow-https-egress` policy also allows egress on port 6443 TCP (Kubernetes API server) — needed by plugins that query cluster resources (Tekton, ArgoCD/GitOps, Topology, KServe model catalog, etc.). On some managed platforms (GKE, EKS) the API server listens on port 443 instead.
    - The `allow-metrics-ingress` policy allows ingress on port 9464 from `openshift-monitoring`, `openshift-user-workload-monitoring`, GKE GMP namespaces (`gmp-system`, `gke-gmp-system`), and `monitoring` (kube-prometheus-stack convention)
    - On OpenShift, the `allow-router-ingress` policy's `namespaceSelector` is set to `policy-group.network.openshift.io/ingress: ""`

### Multi objects

Operator supports multi objects which mean the object type(s) marked as Multi=Yes in the table above can be declared and added to the model as the list of objects of certain type. To do so multiple objects are added to the yaml file using "---" delimiter.

The following configuration files support multi-object definitions:
- **app-config.yaml** 
- **configmap-files.yaml** (since 0.10.0)
- **configmap-envs.yaml** (since 0.10.0)
- **secret-files.yaml** 
- **secret-envs.yaml** 
- **pvcs.yaml**
- **networkpolicy.yaml** (since 2.1.0)

For example, adding the following to **pvcs.yaml** will create 2 PVCs and mount them to the Backstage container:

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: myclaim1
...
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: myclaim2
...
```

The same pattern applies to ConfigMaps and Secrets. For instance, **configmap-files.yaml**:

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: cm-files-1
  annotations:
    rhdh.redhat.com/sub-path: "*"
data:
  file1.yaml: |
    config:
      key1: value1
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: cm-files-2
  annotations:
    rhdh.redhat.com/sub-path: "*"
data:
  file2.yaml: |
    config:
      key2: value2
```

### Default base URLs

The Operator may set the base URLs fields in the default app-config ConfigMap (named `backstage-appconfig-<CR_name>`) created per CR, based on the [Route](#route) parameters and the [OpenShift cluster ingress domain](https://docs.redhat.com/en/documentation/openshift_container_platform/4.17/html/networking/networking-operators#nw-ne-openshift-ingress_configuring-ingress).

Below are the rules currently governing this behavior:

- No change if the cluster is not OpenShift.
- No change if `spec.application.route.enabled` is explicitly set to `false` in the CR
- The base URLs are set to `https://<spec.application.route.host>` if `spec.application.route.host` is set in the Backstage CR.
- The base URLs are set to `https://<spec.application.route.subdomain>.<cluster_ingress_domain>` if `spec.application.route.subdomain` is set in the Backstage CR.
- The base URLs are set to `https://backstage-<CR_name>-<namespace>.<cluster_ingress_domain>`, which is the domain set by default for the Route object created by the Operator.

The following app-config fields might be updated in this default app-config ConfigMap:
- `app.baseUrl`
- `backend.baseUrl`
- `backend.cors.origin`

Note that this behavior is done on a best-effort basis and only on OpenShift.

In any case (error or on non-OpenShift clusters), users still have the ability to override such defaults by providing custom app-config ConfigMap(s), as depicted in the [app-config](#app-config) section.

### Flavours

Flavours are pre-packaged configuration sets that bundle together related features and settings, enabling users to deploy pre-configured Red Hat Developer Hub (RHDH) instances with common patterns without manual configuration. Instead of manually configuring each Backstage instance, users can specify which flavours to enable, and the operator automatically applies the appropriate configurations.

These configuration variations extend the base default configuration, allowing teams to quickly deploy Backstage instances tailored for specific use cases.

#### Key Capabilities

- **Multi-Flavour Support**: Enable multiple flavours simultaneously to combine features (e.g., AI + Orchestrator)
- **Smart Defaults**: Flavours can be marked as enabled by default, reducing configuration overhead
- **Flexible Override**: Users can explicitly enable, disable, or override any flavour configuration
- **Configuration Merging**: Flavours merge intelligently with base configurations and user-provided overrides
- **Backward Compatible**: Existing deployments work unchanged; flavours are optional

#### Available Flavours

##### Orchestrator
Workflow orchestration capabilities powered by Serverless Workflow. Disabled by default. See [Orchestrator documentation](orchestrator.md) for details.

##### Intelligent Assistant
AI-powered developer assistance with chat interface and Model Context Protocol (MCP) tools. Enabled by default. See [Intelligent Assistant documentation](intelligent-assistant.md) for details.

#### Usage

##### Default Deployment
Deploy with automatically enabled default flavours:
```yaml
apiVersion: rhdh.redhat.com/v1alpha5
kind: Backstage
metadata:
  name: my-backstage
spec: {}
```

##### Enable Multiple Flavours
```yaml
apiVersion: rhdh.redhat.com/v1alpha5
kind: Backstage
metadata:
  name: my-backstage
spec:
  flavours:
    - name: orchestrator
      enabled: true
    - name: intelligent-assistant
      enabled: true
```

##### Disable All Flavours
```yaml
apiVersion: rhdh.redhat.com/v1alpha5
kind: Backstage
metadata:
  name: my-backstage
spec:
  flavours: []
```

#### Technical Details

##### Configuration Merging with Base

Flavours extend the default configuration system by organizing pre-configured settings in `/default-config/flavours/<flavour-name>/`. Each flavour includes a `metadata.yaml` file controlling default enablement behavior.

**Merge Order Guarantee:**
- Base configuration is **always applied first**
- Enabled flavours are applied in **the exact order specified** in `spec.flavours`
- Each configuration merge is additive — later sources can override earlier ones per field
- This order is deterministic and guaranteed across all reconciliation cycles

##### Supported Objects and Merge Policies

The following table shows which configuration objects support flavours and their merge behavior:

| Configuration File | Kubernetes Kind | Flavour Support | Merge Strategy |
|---|---|---|---|
| **app-config.yaml** | ConfigMap | ✅ Yes | Multi-object |
| **configmap-files.yaml** | ConfigMap | ✅ Yes | Multi-object |
| **configmap-envs.yaml** | ConfigMap | ✅ Yes | Multi-object |
| **dynamic-plugins.yaml** | ConfigMap | ✅ Yes | Package-based merge |
| **deployment.yaml** | Deployment/StatefulSet | ✅ Yes | Deployment merge |
| **secret-files.yaml** | Secret | ❌ No | Base only |
| **secret-envs.yaml** | Secret | ❌ No | Base only |
| **pvcs.yaml** | PersistentVolumeClaim | ❌ No | Base only |
| **service.yaml** | Service | ❌ No | Base only |
| **route.yaml** | Route (OpenShift) | ❌ No | Base only |
| **db-statefulset.yaml** | StatefulSet | ❌ No | Base only |
| **db-service.yaml** | Service | ❌ No | Base only |
| **db-secret.yaml** | Secret | ❌ No | Base only |

##### Merge Strategy Details

**Multi-object Strategy (ConfigMaps/Secrets):**
- Each configuration source creates its own Kubernetes object (base + each enabled flavour)
- **If base and flavour use the same object name:** Kubernetes Server-Side Apply merges them field-by-field; for duplicate fields, last-applied-wins (last source in order wins)
- **If base and flavour use different object names:** separate Kubernetes objects are created

**Package-based Merge (Dynamic Plugins):**
- Plugins from all sources are merged by their `package` field
- For the same package name, later sources override earlier plugin configuration

**Deployment Merge:**
- Deployment/StatefulSet configurations from base and flavours are merged
- Flavour patches are applied sequentially to the base deployment

**Base Only:**
- Only the base configuration from `/default-config/` is used
- Flavour-specific versions of these files (if present) are ignored

## Deployment kind

Starting from version **0.9.0**, the Backstage Operator supports **StatefulSet** as an alternative to **Deployment** for Backstage deployments. To use **StatefulSet**, modify the `deployment.yaml` file in the Default Configuration to define a StatefulSet object instead of a Deployment. Ensure that you adjust any necessary fields specific to StatefulSets, such as volume claims and service names.

## Raw Configuration

Raw Configuration consists of the same YAML manifests as the Default configuration, but is specific to each Custom Resource (CR). You can override any or all Default configuration keys (e.g., for `deployment.yaml`) or add new keys not defined in the Default configuration by specifying them in ConfigMaps.

Here’s a fragment of the Backstage spec containing Raw configuration:

```yaml
spec:
  rawRuntimeConfig:
    backstageConfig: <configMap-name>  # to use for all manifests except db-*.yaml
    localDbConfig: <configMap-name>    # to use for db-*.yaml manifests
```

**NOTE:** While the Backstage Application config is separated from Database Configuration, it makes no difference which ConfigMap you use for which object; they are ultimately merged into one structure. Just avoid using the same keys in both.

## Custom Resource Spec

The desired state of resources created by the Backstage Operator is defined in the Backstage Custom Resource Spec. Here’s an example of a simple Backstage CR:

```yaml
apiVersion: rhdh.redhat.com/v1alpha5
kind: Backstage
metadata:
  name: mybackstage
spec:
  application:
    appConfig:
      configMaps:
        - name: my-app-config
    extraEnvs:
      secrets:
        - name: my-secrets
```

This Custom Resource defines a Backstage instance called **mybackstage** and also:
- Adds additional app-config stored in the **my-app-config** ConfigMap.
- Adds some extra environment variables stored (as key-value pairs) in the Secret called **my-secrets**.

The Backstage CR Spec contains the following top-level elements:

* [application](#application-configuration)
* [deployment](#deployment-configuration)
* [database](#database-configuration)
* [rawRuntimeConfig](#raw-configuration)
  
### Application Configuration

This section explains how the Backstage Application is configured inside the container.
  
#### app-config

As documented in the [Backstage documentation](https://backstage.io/docs/conf/writing/), the Backstage application is configured with one or more app-config files, which are merged from the first to the last. The Operator can contribute to the app-config list by mounting the ConfigMap defined in `default-config/app-config.yaml`, as specified in the [Default Configuration](#default-configuration) section. Additionally, it is possible to define an array of external, user-created ConfigMaps located in the same namespace as the Backstage CR using `spec.application.appConfig`.

For example, consider the following ConfigMaps containing Backstage app-config configuration:

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: my-app-config
data:
  my-app-config.yaml: |
    # Some fragment of app-config here
```

This app-config file can be mounted to the Backstage container as follows:

```yaml
spec:
  application:
    appConfig:
      mountPath: /my/path
      configMaps:
        - name: my-app-config
```

In this example, additional app-config is defined in the ConfigMaps called **my-app-config**, and it is mounted as YAML files to the `/my/path` directory in the Backstage container:

```
/my/path/my-app-config.yaml
```

The ConfigMap key/value defines the file name and content, and this app-config will be applied as the last in the **-app-config** arguments sequence. Therefore, as per this example, the ConfigMap should be created in the namespace as a prerequisite. Then the Operator will create the file `/my/path/my-app-config.yaml` and add it to the end of the Backstage command-line arguments as follows:

```
--config /my/path/my-app-config.yaml
```

**Important**: Each app-config ConfigMap must contain exactly one data entry. This ensures predictable merge order, as Kubernetes does not guarantee iteration order for ConfigMap data entries. ConfigMaps with multiple entries will be rejected with an error. If you need multiple app-config files, define separate single-entry ConfigMaps and reference them in the desired order.

##### Inline app-config

Starting from **v1alpha5**, you can define app-config directly in the Backstage CR using the `spec.application.appConfig.inline` field:

```yaml
spec:
  application:
    appConfig:
      inline: |
        app:
          title: My Developer Hub
```

The Operator does not merge these configurations. Each one becomes a separate file,
passed to Backstage as its own `--config` argument, and **Backstage performs the merge**
exactly as described in the [Backstage documentation](https://backstage.io/docs/conf/writing/).
All the Operator decides is the order the files appear in:

1. **Phase 1**: Base/flavour ConfigMaps + spec ConfigMaps without `injectionOrder`
2. **Phase 2**: Inline config
3. **Phase 3**: Spec ConfigMaps with `injectionOrder: post-spec`

This allows you to provide base configuration inline and selectively override it with ConfigMaps:

```yaml
spec:
  application:
    appConfig:
      inline: |
        app:
          title: My Developer Hub
      configMaps:
        # This ConfigMap is merged AFTER inline config (overrides it)
        - name: custom-override
          injectionOrder: post-spec
```

See examples:
- [examples/inline-app-config.yaml](../examples/inline-app-config.yaml)
- [examples/inline-app-config-with-override.yaml](../examples/inline-app-config-with-override.yaml)

[Includes and Dynamic Data](https://backstage.io/docs/conf/writing/#includes-and-dynamic-data) (including [extra files](#extra-files) and [extra environment variables](#extra-environment-variables)) support configuring additional ConfigMaps and Secrets.

#### Extra Files

Extra files can be mounted from pre-created ConfigMaps or Secrets. By default, they are mounted to the Backstage (**backstage-backend**) container, but starting from **v1alpha4** (**v0.8**) it is possible to specify the container(s) and initContainer(s) names in the **containers** field. For example, consider the following objects in the namespace:

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: cm1
data:
  file11.txt: |
    My file11 content
  file12.txt: |
    My file12 content

---
apiVersion: v1
kind: ConfigMap
metadata:
  name: cm2
data:
  file21.txt: |
    My file21 content
  file22.txt: |
    My file22 content

---
apiVersion: v1
kind: ConfigMap
metadata:
  name: cm3
data:
  file31.txt: |
    My file31 content
  file32.txt: |
    My file32 content
---
apiVersion: v1
kind: Secret
metadata:
  name: secret1
stringData:
  secret11.txt: |
    secret-content
---
apiVersion: v1
kind: Secret
metadata:
  name: secret2
stringData:
  secret21.txt: |
    secret-content
  secret22.txt: |
    secret-content
```

These objects can be mounted to the Backstage container as follows:

```yaml
spec:
  application:
    extraFiles:
      mountPath: /my/path
      configMaps:
        - name: cm1
        - name: cm2
          key: file21.txt
          containers:
            - "*"
        - name: cm3
          mountPath: /my/cm3/path
          containers:
            - backstage-backend
            - install-dynamic-plugins
      secrets:
        - name: secret1
          key: file3.txt
          containers:
            - install-dynamic-plugins
        - name: secret2
          mountPath: /my/secret2/path
```

The Operator will either get all entries from the specified object (if no key is specified) or will pick the specified one, creating volumes per object and mounting the files to the Backstage container.

**Mount Path and SubPath Behavior:**

The combination of **key** and **mountPath** fields in the CR spec determines whether volumes are mounted with or without [subPath](https://kubernetes.io/docs/concepts/storage/volumes/#using-subpath):

* **Nothing specified** (`key: ""`, `mountPath: ""`): All keys mounted as individual files with subPath to `spec.application.extraFiles.mountPath` (or default mount path)
* **Only key specified** (`key: "file.yaml"`, `mountPath: ""`): Specific key mounted as individual file with subPath to `spec.application.extraFiles.mountPath` (or default mount path)
* **Only mountPath specified** (`key: ""`, `mountPath: "/custom/path"`): All keys mounted as directory without subPath to the specified path
* **Both key and mountPath specified** (`key: "file.yaml"`, `mountPath: "/custom/path"`): Specific key mounted as individual file with subPath to the specified path

**Important:** Volumes mounted with subPath are not [automatically updated by Kubernetes](https://kubernetes.io/docs/tasks/configure-pod-container/configure-pod-configmap/#mounted-configmaps-are-updated-automatically). The Operator watches such ConfigMaps/Secrets and refreshes the Backstage Pod when they change.

**Container Selection:**

Since **v1alpha4 (v0.8)** it is possible to specify the container(s) and initContainer(s) names in the **containers** field. If not specified, the volume will be mounted to the Backstage container only. The following options are supported:
* No or empty field: the volume will be mounted to the Backstage container only
* \* (asterisk) as the first and only array element: the volume will be mounted to all the containers
* explicit container names as the array elements

**Note:** To limit read access to Secrets by the Operator Service Account (for security reasons), we do not support mounting files from Secrets without mountPath and key specified.

In our example, the following files will be mounted:

```
// Each file is mounted individually (related resources are watched by Operator):
/my/path/
  file11.txt - to backstage-backend container only
  file12.txt - to backstage-backend container only
  file21.txt - to all containers
  file3.txt - to install-dynamic-plugins container only
// Directory mounted (related resources are auto-updated):
/my/cm3/path/ - to backstage-backend and install-dynamic-plugins containers
  file31.txt 
  file32.txt 
/my/secret2/path/ - to backstage-backend container only
  file1 
  file2  
```

##### PersistentVolumeClaims

It possible to mount directory from pre-created [PersistentVolumeClaim](https://kubernetes.io/docs/concepts/storage/persistent-volumes/) using **spec.application.extraFiles.pvcs** field. PersistentVolumeClaims are mounted as a directory to the container's path defined as following:
* **spec.application.extraFiles.pvcs[].mountPath** if defined
* Then **spec.application.extraFiles.mountPath**/<pvc-name> if defined
* Then Backstage container's **WorkingDir** if defined
* And if nothing defined it falls to default path (**/opt/app-root/src**)

Same as for ConfigMaps and Secrets, since **v1alpha4 (v0.8)** it is possible to specify the container(s) and initContainer(s) names in the **containers** field. If not specified, the volume will be mounted to the Backstage container only. The following options are supported:
* No or empty field: the volume will be mounted to the Backstage container only
* \* (asterisk) as the first and only array element: the volume will be mounted to all the containers
* explicit container names as the array elements

For example, consider the following objects in the namespace:

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: myclaim1
spec:
  accessModes:
    - ReadWriteOnce
  resources:
    requests:
      storage: 2Gi
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: myclaim2
spec:
  accessModes:
    - ReadWriteOnce
  resources:
    requests:
      storage: 2Gi
```
These objects can be mounted to the Backstage container as follows:

```yaml
spec:
  application:
    extraFiles:
      mountPath: /my/path
      pvcs:
        - name: myclaim1
        - name: myclaim2
          mountPath: /vol/my/claim
```
As a result, the following directories will be mounted:

```
/my/path/myclaim1
/vol/my/claim
```

#### Extra Environment Variables

Extra environment variables can be injected into the Backstage container from pre-created ConfigMaps or Secrets, as well as specified directly in the Custom Resource. 

Since **v1alpha4 (v0.8)** it is possible to specify the container(s) and initContainer(s) names in the **containers** field. If not specified, the environment variables will be injected to the Backstage container only. The following options are supported:
* No or empty field: the volume will be mounted to the Backstage container only
* \* (asterisk) as the first and only array element: the volume will be mounted to all the containers
* explicit container names as the array elements

For instance, consider the following objects in the namespace:

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: cm1
data:
  ENV_VAR1: "1"
  ENV_VAR2: "2"

---
apiVersion: v1
kind: Secret
metadata:
  name: secret1
data:
  ENV_VAR3: "base64encoded3"
  ENV_VAR4: "base64encoded4"
```

In addition, we may want to create the environment variable `MY_VAR=my-value` by declaring it directly in the Custom Resource:

```yaml
spec:
  application:
    extraEnvs:
      configMaps:
        - name: cm1
          key: ENV_VAR1
          containers:
            - "*" 
      secrets:
        - name: secret1
      envs:
        - name: MY_VAR
          value: "my-value"
          containers:
           - install-dynamic-plugins
```

Similar to **extraFiles**, you can specify a key name to inject only a particular environment variable. In our example, the following environment variables will be injected:

```
ENV_VAR1 = 1 - to all containers
ENV_VAR3 = 3 - to backstage-backend container only
ENV_VAR4 = 4 - to backstage-backend container only
MY_VAR = my-value - to install-dynamic-plugins container only
```

#### Dynamic Plugins

The Operator can configure [Dynamic Plugins](https://github.com/redhat-developer/rhdh/blob/main/docs/dynamic-plugins/index.md). To support Dynamic Plugins, the Backstage deployment should contain a dedicated initContainer called **install-dynamic-plugins** (see [RHDH deployment.yaml](../config/manager/deployment.yaml)).

**Plugin Configuration Fields:**

Each plugin can be configured with the following fields:
- `package` (required): Plugin package reference. Supported formats:
  - **Production (Recommended):**
    - `oci://registry/image@sha256:digest` - OCI image with digest (most secure)
    - `https://example.com/plugin.tgz` - HTTPS URL (use with `integrity` field)
    - `ref://plugin-name` - Reference from the default catalog
    - `@scope/package-name` - npm package
    - `./dynamic-plugins/dist/plugin` - Pre-bundled plugin in container image
  - **Development/Testing Only:**
    - `http://example.com/plugin.tgz` - HTTP URL (blocked by default, vulnerable to MITM)
    - `file:/path/to/plugin` - Absolute file path (blocked by default, no integrity verification)
- `enabled` (optional): Enable/disable the plugin. Defaults to `true` if not specified.
- `pluginConfig` (optional): Plugin-specific configuration as arbitrary YAML.
- `integrity` (optional): Integrity checksum for the plugin package.
- `includes` (optional, ConfigMap only): Array of local dynamic plugin files to include (e.g., `dynamic-plugins.default.yaml`). Only supported in init container processing mode. Not supported when using operator-processed dynamic plugins (`OPERATOR_DP_PROCESSING=true`).

**Note:** The legacy per-plugin `disabled` key in `dynamic-plugins.yaml` remains supported but is deprecated. Use `enabled` for new or updated entries.

**Package URL Security:**

Since version 2.2.0, the operator enforces secure package sources by default to prevent security vulnerabilities. In earlier versions, `file:` and `http://` URLs were allowed without restriction.

- ✅ **Allowed in production:** `oci://` with digest, `https://`, `ref://`, npm packages, `./` paths
- ❌ **Blocked by default:** `file:` URLs (no integrity verification), `http://` URLs (MITM attacks)

If you use `file:` or `http://` package URLs, reconciliation will fail with an error message indicating the plugin name and suggesting alternatives.

**For Development/Testing Only:**

Since version 2.2.0, to allow insecure package URLs in development or testing environments, set the `ALLOW_INSECURE_PACKAGE_URLS` environment variable to `true` on the operator deployment.

**If using Operator Lifecycle Manager (OLM):**

Edit the Subscription resource:

```yaml
apiVersion: operators.coreos.com/v1alpha1
kind: Subscription
metadata:
  name: rhdh-operator
  namespace: rhdh-operator
spec:
  config:
    env:
      - name: ALLOW_INSECURE_PACKAGE_URLS
        value: "true"
```

**If managing the operator deployment directly:**

```bash
kubectl set env deployment/operator -n backstage-system ALLOW_INSECURE_PACKAGE_URLS=true
```

**Warning:** `ALLOW_INSECURE_PACKAGE_URLS=true` disables production safety checks. Only use in development/testing environments with trusted sources.

**Production Best Practices:**
- Use `oci://` URLs with SHA256 digests for cryptographic verification
- Use `https://` URLs with `integrity` field for checksum verification
- Never use `http://` or `file:` URLs in production clusters

**Configuration Options:**

There are two mutually exclusive ways to configure Dynamic Plugins in the Backstage CR:

1. **Inline Configuration** (`spec.application.dynamicPlugins`) - Configure plugins directly in the CR
2. **ConfigMap Reference** (`spec.application.dynamicPluginsConfigMapName`) - Reference an external ConfigMap

You must choose one approach - using both fields simultaneously is not supported.

##### Option 1: Inline Configuration

Configure plugins directly in the Backstage CR:

```yaml
apiVersion: rhdh.redhat.com/v1alpha5
kind: Backstage
metadata:
  name: my-backstage
spec:
  application:
    dynamicPlugins:
      - package: 'ref://backstage-community-plugin-catalog-backend-module-keycloak-dynamic'
      - package: 'oci://quay.io/rhdh/backstage-plugin-github-actions:1.0.0'
        pluginConfig:
        ...
```

**Note:** The inline `dynamicPlugins` field is mutually exclusive with `dynamicPluginsConfigMapName`.

See [examples/inline-dynamic-plugins.yaml](../examples/inline-dynamic-plugins.yaml) for a complete example.

##### Option 2: ConfigMap Reference

Reference an external ConfigMap containing the Dynamic Plugins configuration.

For example, the **dynamic-plugins-config** ConfigMap contains a simple Dynamic Plugins configuration, which includes predefined default plugins in **dynamic-plugins.default.yaml** and the GitHub plugin provided in the package located at `./dynamic-plugins/dist/backstage-plugin-catalog-backend-module-github-dynamic`.

```yaml
kind: ConfigMap
apiVersion: v1
metadata:
  name: dynamic-plugins-config
data:
  dynamic-plugins.yaml: |
    includes:
      - dynamic-plugins.default.yaml
    plugins:
      - package: 'oci://quay.io/rhdh/backstage-plugin-catalog-backend-module-github:1.0.0'
        enabled: true
        pluginConfig:
        ... 
```

To configure it with the Backstage CR:

```yaml
spec:
  application:
    dynamicPluginsConfigMapName: "dynamic-plugins-config"
```

##### Default Plugin Configuration

The Operator provides default plugins that are automatically merged with your configuration. The source of these defaults depends on the plugin processing mode:

**Init Container Processing (Default Mode):**
- Defaults are read from `config/profile/rhdh/default-config/dynamic-plugins.yaml`
- The `includes` field is respected and processed by the init container

**Operator Processing Mode (`OPERATOR_DP_PROCESSING=true`):**
- **Production**: Defaults come from `DevHubPluginCatalog` Custom Resources (overrides `default-config/dynamic-plugins.yaml`)
- **Testing**: Defaults come from `config/profile/rhdh/local-test/dynamic-plugins.yaml`

##### Configuring Plugins Without Defaults (testing only)

To disable default plugins:

**Init Container Processing:**
- Set `includes: []` in your ConfigMap's `dynamic-plugins.yaml`

**Operator Processing Mode:**
- **Testing**: Remove or empty the `config/profile/rhdh/local-test/dynamic-plugins.yaml` file
- **Production (not recommended)**: Delete all `DevHubPluginCatalog` CRs: `kubectl delete devhubplugincatalog --all -n rhdh-operator`

The Operator supports dynamic plugins dependencies. For more details, refer to [Dynamic Plugins Dependencies](dynamic-plugins.md).

##### Private Plugin Registry Authentication

To install plugins from private OCI registries, you need to provide authentication credentials and optionally custom CA certificates to the `install-dynamic-plugins` init container.

**1. Create a Secret with registry credentials:**

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: plugin-registry-auth
type: kubernetes.io/dockerconfigjson
data:
  .dockerconfigjson: <base64-encoded-docker-config>
```

The docker config.json format:
```json
{
  "auths": {
    "registry.example.com": {
      "auth": "dXNlcm5hbWU6cGFzc3dvcmQ="
    }
  }
}
```

**2. (Optional) Create a ConfigMap with CA certificate:**

For registries using self-signed or private CA certificates:

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: plugin-registry-ca
data:
  ca.crt: |
    -----BEGIN CERTIFICATE-----
    ...
    -----END CERTIFICATE-----
```

**3. Configure the Backstage CR:**

Mount the credentials and set environment variables for the `install-dynamic-plugins` init container:

```yaml
apiVersion: rhdh.redhat.com/v1alpha5
kind: Backstage
metadata:
  name: my-backstage
spec:
  application:
    # Mount credentials and CA cert
    extraFiles:
      secrets:
        - name: plugin-registry-auth
          key: .dockerconfigjson
          mountPath: /run/secrets/plugin-registry
          containers:
            - install-dynamic-plugins
      configMaps:
        - name: plugin-registry-ca
          key: ca.crt
          mountPath: /run/secrets/plugin-registry-ca
          containers:
            - install-dynamic-plugins
    # Set environment variables pointing to mounted files
    extraEnvs:
      envs:
        - name: DOCKER_CONFIG
          value: /run/secrets/plugin-registry
          containers:
            - install-dynamic-plugins
        - name: CA_FILE
          value: /run/secrets/plugin-registry-ca/ca.crt
          containers:
            - install-dynamic-plugins
```

**Environment Variables:**

| Variable | Description |
|----------|-------------|
| `DOCKER_CONFIG` | Path to directory containing docker config.json (or auth.json) |
| `CA_FILE` | Path to CA certificate file for TLS verification. For OCI it replaces the trust roots, pinning to that CA; for HTTPS and NPM downloads it is added to the system roots |
| `SKIP_TLS_VERIFY` | Set to `true` to skip TLS certificate verification for OCI registries only; the connection stays encrypted (not recommended for production) |
| `INSECURE` | Set to `true` to enable the plain HTTP protocol for OCI registries only. Exposes registry credentials in plain text (development only). Does not skip certificate verification, and is not needed to reach a registry with an untrusted certificate — use `CA_FILE` or `SKIP_TLS_VERIFY` for that |

A plugin list often mixes sources: a private OCI registry alongside public HTTPS
archives and npmjs.org. The transport settings are scoped accordingly, so that an
override needed to reach the private registry does not weaken the public downloads in
the same list. `INSECURE` and `SKIP_TLS_VERIFY` apply to OCI only, and `CA_FILE` is
added to the system roots for HTTPS and NPM rather than replacing them.

Archive and NPM downloads have no certificate-verification override; trust a private
HTTPS or NPM host by supplying its CA through `CA_FILE`. For plaintext, they follow one
rule instead of a flag: **a transfer never gets weaker than the user asked for.**

An endpoint you declare is your choice and is honoured as written — a package URL in
the CR (admitted by the operator through `ALLOW_INSECURE_PACKAGE_URLS`), or an
`http://` value for `NPM_REGISTRY`. `INSECURE` is not involved in either; it applies to
OCI, whose references carry no scheme and so cannot express the choice inline.

An endpoint *chosen for you* may not downgrade the transfer. That covers a redirect
target and the tarball URL an NPM registry returns in its metadata:

- `https://` → `http://` is refused; a download that started out authenticated cannot
  silently finish in the clear.
- `http://` → `http://` is followed; nothing was protected to begin with, so the hop
  takes nothing away.
- `http://` → `https://` → `http://` is refused at the last hop. Once a transfer has
  been secured it may not return to plaintext.
- An NPM registry returning an `http://` tarball URL is refused whenever its metadata
  arrived over HTTPS, for the same reason as a redirect — it is just expressed in JSON
  rather than a `Location` header. This follows the connection, not the configuration:
  a plaintext `NPM_REGISTRY` that redirects to its HTTPS address has secured the
  transfer, so a plaintext tarball from that point on is still a downgrade.

Registry credentials are never sent over a plaintext connection, whichever form they
take. That covers `NPM_AUTH_TOKEN` and credentials embedded in a URL as
`http://user:pass@registry/` — Go turns the latter into a `Basic` header automatically
whenever none is already set, so both are removed at the transport, on the first
request and on every redirect hop. A plaintext registry is therefore usable
unauthenticated; an authenticated one answers `401` rather than disclosing the
credential.

#### Route

To support Backstage service routing on OpenShift, the Operator can create a `route.openshift.io` resource, as specified in the **spec.application.route** field. Here’s an example:

```yaml
spec:
  application:
    route:
      enabled: true
      host: my.host
      subdomain: mysubdomain
      tls:
        certificate: "certificatecontent"
        externalCertificateSecretName: "my-certificate"
        key: "keycontent"
        caCertificate: "caCertificatecontent"
```
  
Here, the user can specify some of the OpenShift Route specifications fields. The names of the Backstage `spec.application.route` fields correspond to the names of Route specification fields and follow the same default rules if not specified.

**Changing `host` or `subdomain` after creation**: these fields can be set when the Route is first created, but the Operator cannot change them on an existing Route. Editing them on a deployed instance makes reconciliation fail with `you do not have permission to set the host field of the route`, which is reported in the Backstage CR status. This is intentional: on OpenShift a hostname conflict is resolved in favour of the **older** Route, so permitting updates would let an existing Route take over a hostname already serving another application. To change the hostname, delete the Route; the Operator recreates it from the updated CR.

Also note that securing Routes with external certificates in TLS secrets (via the `spec.application.route.tls.externalCertificateSecretName` CR field) is a Technology Preview feature in OpenShift. It requires enabling the `RouteExternalCertificate` OpenShift Feature Gate and might not be functionally complete. See [Creating a route with externally managed certificate](https://docs.openshift.com/container-platform/4.16/networking/routes/secured-routes.html#nw-ingress-route-secret-load-external-cert_secured-routes) for more details.

### Deployment Configuration

The Backstage CRD contains **spec.deployment** field, allowing to change the shape of the Backstage Deployment resource

#### Deployment Kind

By default, the Operator creates a resource of Kind, defined in default configuration, (usually 'Deployment') for Backstage instances. Starting from version **0.9.0**, it is possible to choose between `Deployment` and `StatefulSet`. To use `StatefulSet`, set the following field in the Backstage CR::

```yaml
spec:
  deployment:
    kind: StatefulSet
```

The motivation for this feature is to allow using StatefulSet-specific capabilities, such as Pod Management Policies or Volume Claim Templates.

#### Deployment Patching

`spec.deployment.patch` field contains a fragment of the `apps.Deployment` or `StatefulSet` resource. This patching is performed via [strategic merge patch](https://github.com/kubernetes/community/blob/master/contributors/devel/sig-api-machinery/strategic-merge-patch.md) using Kustomize's library. 

For example, the following specification fragment will:
- Set an additional volume named **my-volume** and mount it to **/my/path** of the Backstage container.
- Replace existed **dynamic-plugins-root** volume 
- Set the CPU request for Backstage containers to 250m.
- Set the label **my=true** for the Backstage Pod.
- Adds another **my-sidecar** container

**Note:** It is assumed that the Backstage container name as defined in the default configuration is **backstage-backend**.

```yaml
spec:
  deployment:
    patch:
      spec:
        template:
          metadata:
            labels:
              my: true
          spec:
            containers:
              - name: backstage-backend
                volumeMounts:
                  - mountPath: /my/path
                    name: my-volume
                resources:
                  requests:
                    cpu: 250m
              - name: my-sidecar
                image: quay.io/my-org/my-sidecar:latest
            volumes:
              - ephemeral:
                  volumeClaimTemplate:
                    spec:
                      storageClassName: "special"
                name: my-volume
              - $patch: replace
                name: dynamic-plugins-root
                persistentVolumeClaim:
                  claimName: dynamic-plugins-root
```

##### List ordering

By default, new list items in the patch (containers, init containers, volumes, etc.) are **appended** after existing items. Items that match an existing entry by name are merged in-place and retain their original position — their placement in the patch does not reorder them in the result.

If the ordering of list items matters (e.g., init containers, where execution order is [significant](https://kubernetes.io/docs/concepts/workloads/pods/init-containers/#detailed-behavior)), you can opt in to **prepend** mode by setting the `rhdh.redhat.com/deployment-patch-list-merge-mode` annotation on the Backstage CR. In prepend mode, you can control the exact ordering by listing all items (including existing ones) explicitly in the patch in the desired order.

> **Note:** The `$setElementOrder`, `$deleteFromPrimitiveList`, and `$retainKeys` directives from the Kubernetes Strategic Merge Patch specification are **not supported** by the [kyaml](https://github.com/kubernetes-sigs/kustomize/tree/master/kyaml) (kustomize) library used by this operator. Listing all items explicitly in the patch is the recommended way to control ordering.

For example, to run a custom init container **before** `install-dynamic-plugins`:

```yaml
apiVersion: rhdh.redhat.com/v1alpha5
kind: Backstage
metadata:
  name: my-rhdh
  annotations:
    rhdh.redhat.com/deployment-patch-list-merge-mode: prepend
spec:
  deployment:
    patch:
      spec:
        template:
          spec:
            initContainers:
              - name: my-init
                image: busybox
                command: ["sh", "-c", "echo preparing"]
              - name: install-dynamic-plugins
```

The resulting init container order will be: `my-init`, then `install-dynamic-plugins`.

To run a custom init container **after** `install-dynamic-plugins`:

```yaml
apiVersion: rhdh.redhat.com/v1alpha5
kind: Backstage
metadata:
  name: my-rhdh
  annotations:
    rhdh.redhat.com/deployment-patch-list-merge-mode: prepend
spec:
  deployment:
    patch:
      spec:
        template:
          spec:
            initContainers:
              - name: install-dynamic-plugins
              - name: my-init
                image: busybox
                command: ["sh", "-c", "echo preparing"]
```

The resulting init container order will be: `install-dynamic-plugins`, then `my-init`. Listing `install-dynamic-plugins` by name (without any other fields) anchors it in position, and new items listed after it are placed accordingly.

##### Handling Discriminated Unions

When patching Kubernetes resources that contain **discriminated unions** (fields where one field determines which other fields are valid), you may need to use the `$patch: delete` directive to remove conflicting fields.

A common example is changing the Deployment strategy from `RollingUpdate` to `Recreate`. The `strategy.type` field acts as a discriminator:
- When `type: RollingUpdate`, the `rollingUpdate` field is valid
- When `type: Recreate`, the `rollingUpdate` field must not be present

To change from RollingUpdate to Recreate strategy, use the `$patch: delete` directive:

```yaml
spec:
  deployment:
    patch:
      spec:
        strategy:
          type: Recreate
          rollingUpdate:
            $patch: delete
```

### Database Configuration

Backstage uses PostgreSQL as a storage solution. The Operator can:
- Pre-create and manage a local database (i.e., created as a StatefulSet in the same namespace as the Backstage Deployment).
- Allow Backstage to use an external PostgreSQL database.

This is dictated by the following configuration:

```yaml
spec:
  database:
    enableLocalDb: [true] or false
```

If local DB is enabled (which is simpler but not recommended for production), the Operator will:
- Create a StatefulSet according to the template defined in either the default or raw `db-statefulset.yaml`.
- Create a Service for accessing the DB.
- Generate a password for this DB.
- Inject corresponding environment variables containing DB connection information (host, port, username, password) into the Backstage container.

If local DB is disabled (`enableLocalDb: false`), then the secret with DB connection information must be created manually and specified in either **spec.database.authSecretName** or one of **spec.application.extraEnvs.secrets**.
  
For more information, refer to the [External DB Integration](external-db.md) manual.

To upgrade the local PostgreSQL database or move its data to an external server, see [Local database migration](db_migration.md).
