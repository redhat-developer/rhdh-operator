# rhdh-operator

Operator for deploying Red Hat Developer Hub (Backstage) on Kubernetes and OpenShift.
Manages `Backstage` CRs and reconciles them into Deployments, ConfigMaps, and related resources.

This file only lists what cannot be reliably discovered by reading the code. For build/test/lint targets, read the `Makefile`; for architecture, see `docs/design.md`; for developer workflows, see `docs/developer.md`.

## Non-obvious gotchas

- **Always use the Make targets (`make test`, `make integration-test`), never bare `go test`.** The targets are load-bearing: they re-run codegen and formatting first, download envtest binaries (`KUBEBUILDER_ASSETS` via `setup-envtest`), copy profile config into `$(LOCALBIN)/default-config` and `$(LOCALBIN)/plugin-deps` via `hack/copy-local-dynamic-plugins.sh` (runtime code and tests resolve config through the `LOCALBIN` env var — see `pkg/utils/utils.go`), and export required test env vars (`DISABLE_CATALOG_CONTROLLER=true`, `OPERATOR_DP_PROCESSING`, `RELATED_IMAGE_plugin_installer`). Bare `go test ./...` also picks up `tests/` and `api/v1alpha[1-3]`, which the Makefile's `PKGS` deliberately excludes.
- **Default test data is overlaid**: with the defaults (`OPERATOR_DP_PROCESSING=true`, `PROFILE=rhdh`), `hack/copy-local-dynamic-plugins.sh` replaces `default-config/dynamic-plugins.yaml` with `config/profile/rhdh/local-test/dynamic-plugins.yaml` — tests do not see the checked-in default file.
- **Do not migrate SSA call sites off the deprecated `client.Apply` patch option.** The deprecation in controller-runtime is known and deliberately kept (`SA1019` suppressed as "Further investigation needed" — see `internal/controller/backstage_controller.go`); follow the existing `r.Patch(ctx, obj, client.Apply, ...)` pattern until maintainers decide on a move to `client.Client.Apply()`.
- **Configuration profiles**: `rhdh` (Makefile default) is the full downstream configuration with dynamic-plugins; `backstage.io` is the bare upstream Backstage image and much faster. CI runs integration tests with `PROFILE=backstage.io` for this reason. See `docs/profiles.md`.
- **Integration tests** (`integration_tests/`) run against envtest by default; to run them against a real cluster with an already-running controller, pass `USE_EXISTING_CLUSTER=true USE_EXISTING_CONTROLLER=true` (CI's mode — the test harness then skips its own reconciles). E2E tests (`tests/e2e/`) always need a real cluster; see `tests/e2e/README.md`.

## Curated references

- `best_practices.md`: coding patterns captured from past PR reviews — check it before writing controller code.
- `examples/`: runnable `Backstage` CR examples, including the dependent resources they reference.
- `docs/design.md`, `docs/developer.md`, `docs/profiles.md`: architecture, dev workflows, and profiles.

## PR conventions

- PR descriptions follow `.github/PULL_REQUEST_TEMPLATE.md`: link the related Jira ticket when one exists (GitHub issues are disabled in this repo; not required for small chores with no ticket), and keep the test and documentation checkboxes.
- Agent-assisted commits should include an `Assisted-by: <model>` footer.
