# install-dynamic-plugins

Standalone Go installer for RHDH dynamic plugins, used by Helm through the
unchanged `./install-dynamic-plugins.sh <dynamic-plugins-root>` init-container
invocation. It shares its configuration semantics with the Operator
(`pkg/dpconfig`) and its install loop with `cmd/plugin-fetch`
(`pkg/installer`), so the Operator Go path and the Helm path resolve, merge
and install identically. It requires no Kubernetes API access and no
user-supplied `packages.txt`.

The `plugin-installer` image ships exactly two binaries, both Go:
`plugin-fetch` (its default entrypoint) and this CLI, placed at
`/opt/app-root/src/install-dynamic-plugins.sh` — the path the chart's
unchanged `./install-dynamic-plugins.sh /dynamic-plugins-root` command
invokes. The image contains no shell and no TypeScript installer; the
TypeScript path stays available only by running the init container from the
RHDH application image instead (the chart's `dynamicPlugins.initContainer.image: main`
fallback), never from this image.

## Inputs

| Input | Source |
| --- | --- |
| `<dynamic-plugins-root>` | positional argument; plugins are installed here |
| `dynamic-plugins.yaml` | read from the working directory (chart mounts it at `/opt/app-root/src/dynamic-plugins.yaml`) |
| `includes:` entries | loaded relative to the working directory, in declared order |
| `CATALOG_INDEX_IMAGE` | primary catalog index; its `dynamic-plugins.default.yaml` substitutes the include with that file name and its `catalog-entities` supply Extensions metadata |
| `EXTRA_CATALOG_INDEX_IMAGES` | comma-separated `[name=]imageRef` entries; metadata only, never install defaults |
| `CATALOG_ENTITIES_EXTRACT_DIR` | Extensions metadata directory (chart: `/extensions`) |

Fetcher settings (same names as `cmd/plugin-fetch`): `DOCKER_CONFIG`,
`CA_FILE`, `INSECURE`, `SKIP_TLS_VERIFY`, `NPM_REGISTRY`, `NPM_AUTH_TOKEN`,
`NPM_CONFIG_USERCONFIG`, `SKIP_INTEGRITY_CHECK`, `PARALLEL`,
`TERMINATION_LOG`. Registry authentication is also discovered from
`$HOME/.config/containers/auth.json`, the file the chart's
`dynamic-plugins-registry-auth` secret mounts into the working directory's
`.config/containers` directory.

## Outputs

- installed plugin directories in `<dynamic-plugins-root>`
- `<dynamic-plugins-root>/app-config.dynamic-plugins.yaml` with the
  `dynamicPlugins.rootDirectory` setting and the merged `pluginConfig`
  fragments of the enabled plugins (written on success only, including when no
  plugin contributes a fragment)
- `catalog-entities` from the primary index at
  `<CATALOG_ENTITIES_EXTRACT_DIR>/catalog-entities`, from extra indexes at
  `<CATALOG_ENTITIES_EXTRACT_DIR>/extra/<name>/catalog-entities`

A failed fetch exits nonzero without writing the backend config; Go never
falls back to the TypeScript installer automatically.

## Standalone invocation

Any OCI registry can serve the fixture (for example a local `registry:2`
container on `localhost:5010`):

```sh
cat dynamic-plugins.yaml <<'EOF'
includes:
  - ./dynamic-plugins.default.yaml
plugins:
  - package: ref://backstage-plugin-demo
    pluginConfig:
      demo:
        greeting: hello
EOF

CATALOG_INDEX_IMAGE=localhost:5010/catalog-index/primary:1.0 \
CATALOG_ENTITIES_EXTRACT_DIR=$PWD/extensions \
INSECURE=true \
install-dynamic-plugins $PWD/dynamic-plugins-root
```

The run resolves `ref://backstage-plugin-demo` against the primary catalog
index defaults, installs the plugin payload into
`dynamic-plugins-root/backstage-plugin-demo`, writes
`dynamic-plugins-root/app-config.dynamic-plugins.yaml` and extracts the
catalog entities into `extensions/catalog-entities`. Exit code 0 means the
backend config was written; a nonzero exit means the install failed and the
config was left untouched.

## Semantics notes

The full package string is the merge key (a tag-only override adds an entry
rather than replacing the default; both versions can be selected and target
the same directory), conflicting `pluginConfig` leaves are overwritten
rather than rejected, and references must resolve against the defaults —
npm-style package specs in the main file are rejected when includes are
present. These are the Operator Go semantics, kept deliberately; differences
against the TypeScript installer belong in release notes, not in this CLI.
