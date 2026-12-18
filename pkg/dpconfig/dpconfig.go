// Package dpconfig holds the shared dynamic-plugins configuration logic used
// by the Operator reconciliation path and the standalone Helm-facing CLI
// (cmd/install-dynamic-plugins). It has no Kubernetes dependencies: callers
// supply defaults and user entries as YAML strings or plugin lists and get
// back resolved, merged plugin entries and merged plugin config fragments.
package dpconfig
