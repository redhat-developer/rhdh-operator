# Go Versioning Policy for the RHDH Operator

## TL;DR

| Control | Main branch | Release branches |
|---|---|---|
| `go` directive in `go.mod` | Aligned to the `constraints.go` pin: repaired down when above it, raised only after the pin is raised and go-toolset carries the new minor | Frozen at branch-cut value; do not bump, except for a security fix, which the `godebug` pin keeps to GODEBUG-gated changes (see [Preserving GODEBUG-Gated Semantics](#preserving-godebug-gated-semantics-when-the-go-directive-must-be-bumped)) |
| `toolchain` directive in `go.mod` | Track the latest patch release of the declared `go` version; repaired down to the pin's line when above it | Patch-level updates via Renovate while the declared `go` version is supported |
| `godebug` directive in `go.mod` | Must equal the `go` directive value; the two are updated together when the directive is deliberately bumped | Inherited at branch cut and frozen; never update |
| go-toolset builder image | Track the latest available image | Track the latest available image |
| `constraints.go` in Renovate config | Source of truth for the Go minor line; raised deliberately, never by automation | Same value; Renovate reads its configuration from the default branch only, so this setting is not per-branch |
| Dependency updates requiring a `go` bump | Raise the pin first (once go-toolset has the version), then let the directive follow | Skip the update, except for security fixes, which land on top of the `godebug` pin without needing a case-by-case evaluation of the directive change |

## Purpose and Scope

This policy governs how the Install team manages Go versions in the [rhdh-operator](https://github.com/redhat-developer/rhdh-operator) repository. It applies to all maintainers who review or approve changes to the operator's `go.mod` file, its Dockerfile base images, the Renovate configuration that automates updates to both, or the `godebug` directive that pins the module's GODEBUG-gated behaviour.

The operator's build process involves two independent Go version controls. The [`go` directive](https://go.dev/doc/modules/gomod-ref) in `go.mod` declares the minimum Go language version required by the module's source code. The [go-toolset](https://catalog.redhat.com/en/software/containers/ubi9/go-toolset/61e5c00b4ec9945c18787690) container image provides the Go compiler and standard library that are linked into the shipped binary. These two controls are deliberately decoupled and follow different update rules. Understanding the distinction is essential to applying this policy correctly; the Go project's [toolchain management documentation](https://go.dev/doc/toolchain) explains the underlying mechanism in detail.

## Language Version Policy on the Main Branch

On every branch, including main, the [`constraints.go`](https://docs.renovatebot.com/golang/#go-binary-version) pin in the Renovate configuration at [`.github/renovate.json`](../.github/renovate.json) is the source of truth for the Go 1.y minor line. The `go`, `toolchain`, and `godebug` directives in `go.mod` are aligned to it: the weekly automation repairs all three back down to the pin's line whenever they sit above it (for example after a bad merge or an image-driven toolchain bump), and never raises the `go` directive past the pin. The pin itself is never edited by automation; raising it is a deliberate maintainer change tracked via a Jira issue each release cycle (for example, [RHIDP-12020](https://redhat.atlassian.net/browse/RHIDP-12020) tracked the update to Go 1.26). This constraint controls which Go dependency versions Renovate is permitted to propose, and a directive above the pin will cause Renovate to offer updates incompatible with the declared language version.

A new Go minor is considered available for the operator when a go-toolset image containing that version appears in the [Red Hat Ecosystem Catalog](https://catalog.redhat.com/en/software/containers/ubi9/go-toolset/61e5c00b4ec9945c18787690). Maintainers can monitor availability by checking the catalog for new tags or by observing when Renovate opens a Docker minor update pull request for the go-toolset image in the operator repository. Availability, not upstream Go release dates, is what unlocks a minor bump.

A minor bump has one valid sequence: wait for a go-toolset image carrying the new minor, then edit `constraints.go`. The next automation run aligns the `go`, `toolchain`, and `godebug` directives upward to the new pin, with `toolchain` tracking the latest patch release of the declared version. A pin raised before the image carries the minor is pulled back down to the line the branch actually builds — a pin ahead of the image is a promise the branch cannot keep, because the compiler it declares does not exist in the build image yet.

When a dependency update on main requires a newer Go version, the pin is raised first (once go-toolset carries that version) and the directives follow; the `go` directive is never edited above the pin directly.

The `godebug` directive on the main branch always carries the `go` directive value, so that the default branch compiles with the declared version's GODEBUG defaults; for example, a module declaring `go 1.26.0` carries `godebug default=go1.26`. The line is a no-op there, and it is updated in the same change whenever the `go` directive is bumped deliberately — or realigned by the weekly automation together with a repaired or raised directive, which keeps the three lines moving as one. This is the only place the line is updated. Lagging behind would silently keep the default branch on the previous version's GODEBUG defaults. A release branch cut from that point inherits the pin already in place and does not update it, as described in [Preserving GODEBUG-Gated Semantics](#preserving-godebug-gated-semantics-when-the-go-directive-must-be-bumped).

## Language Version Policy on Release Branches

The `go` directive on release branches is frozen at the value present when the branch was cut. Maintainers must not bump the `go` directive on release branches, even if the declared Go version becomes unsupported by the upstream Go project. The only exception is a security fix, whose GODEBUG-gated behaviour is held in place by the pin every release branch inherits at branch cut (see [Preserving GODEBUG-Gated Semantics](#preserving-godebug-gated-semantics-when-the-go-directive-must-be-bumped)). The `toolchain` directive is also set at branch-cut time, but patch-level updates (for example, `go1.25.9` to `go1.25.10`) are permitted and automated by Renovate for as long as the declared `go` version remains supported.

This is safe because the Go version declared in `go.mod` does not determine the standard library linked into the shipped binary. The binary's standard library comes from the go-toolset compiler used at build time. As long as the go-toolset image is kept current (see [Build Image Policy](#build-image-policy)), the shipped binary continues to receive Go standard library and compiler security patches regardless of what `go.mod` declares.

The [GODEBUG mechanism](https://go.dev/doc/godebug) ensures that a newer compiler building a module with an older `go` directive will respect the behavior semantics of the declared version. When a Go release introduces a backward-incompatible change, the new behavior is gated behind a GODEBUG setting whose default is derived from the `go` directive in `go.mod`. A binary compiled with a newer toolchain against a module declaring an older `go` version will therefore use the older behavior for any GODEBUG-controlled changes, preserving the expected runtime semantics without requiring a directive bump.

This is also the reason the directive is frozen: bumping it re-pins every GODEBUG default compiled into the binary. When a security fix nevertheless requires a newer directive, the branch keeps the behaviour of its original version using the mechanism described in the next section.

## Preserving GODEBUG-Gated Semantics When the `go` Directive Must Be Bumped

The `go` directive also selects the GODEBUG defaults baked into every binary, dependency code included, so raising it on a release branch changes runtime behaviour even though the compiler and standard library come from go-toolset.

Every release branch therefore inherits a `godebug` pin from the default branch, which carries it set to its own `go` directive value (for example, `godebug default=go1.26` while the module declares `go 1.26.0`).

On the branch, the line is a no-op until the `go` directive is raised, and then it keeps every GODEBUG default at the branch-cut value. Because it is evaluated independently of the language version, a security fix that requires a newer `go` directive — for example, `golang.org/x/net` v0.59.0 and later declare `go 1.26.0` — can be taken without changing the gated behaviour, and without a case-by-case risk evaluation with the RHDH Security team. The vulnerability itself still follows the usual severity and release decision process. The language version rises as well, which is acceptable on a branch that receives no feature work.

The pin bounds the compatibility risk rather than eliminating it. It covers only the behaviour Go chose to gate: settings added for security releases apply to every version regardless, gated settings expire over time, and non-gated changes still arrive through the go-toolset update. The nightly test suites remain the safety net for those.

The line is updated together with the `go` directive on the main branch only; release branches inherit it and never touch it. It preserves only GODEBUG-gated behaviour and does not lower the minimum compiler version, so prerequisites documented in the README must follow the `go` directive.

The defaults it preserves are listed in the [GODEBUG history](https://go.dev/doc/godebug#history), and the semantics of a release are described in its release notes (for example, [Go 1.26](https://go.dev/doc/go1.26)).

## Build Image Policy

The go-toolset image must track the latest available version on all branches, including release branches. This is the primary mechanism by which the operator's shipped binary receives security patches in the Go standard library and compiler. Holding back the go-toolset image to match the `go.mod` version would deprive release branches of security fixes and is explicitly not part of this policy.

UBI images are rebuilt and distributed on approximately a six-week cadence, or sooner when triggered by a Critical or Important CVE. The go-toolset image inherits this cadence. When a new RHEL minor version is released, the go-toolset image is rebuilt on the updated UBI, and the image tag reflects the new RHEL version. These updates may also include a newer Go compiler version.

The operator's Dockerfile references the go-toolset image from the unauthenticated registry (currently `registry.access.redhat.com/ubi9/go-toolset`; the UBI base version will change when the project transitions to a newer UBI). The `#@follow_tag` annotation in the Dockerfile indicates the corresponding authenticated registry path and is used by automated tooling to track the latest available tag. The image reference is pinned by digest for reproducibility; the digest is updated when a new go-toolset image becomes available.

The runtime stage of the Dockerfile uses a UBI Micro image in a distroless-style pattern. An intermediate rpm-builder stage uses the full UBI image to install minimal runtime dependencies (openssl for FIPS support) into an isolated rootfs via `dnf install --installroot`. This rootfs is then overlaid onto a UBI Micro base image, and the compiled operator binary is copied from the builder stage. This approach produces a smaller final image with a reduced attack surface compared to UBI Minimal, while still providing the RPM-based packages required for Red Hat certification.

A version gap between the `go.mod` directive and the go-toolset compiler is expected and intentional. On release branches, it is a direct consequence of freezing `go.mod` while continuing to update the build image, and it is the mechanism that allows release branches to remain secure without destabilizing the module's declared compatibility. On the main branch the gap is held deliberately as well: when the go-toolset image's Go crosses the `constraints.go` pin, the `go` directive is not raised past the pin and the automation reports the gap instead. The gap is closed by raising the pin once the image carries the new minor (see the main-branch sequence above).

## Dependency Updates on Release Branches

When a dependency update on a release branch requires bumping the `go` directive in `go.mod` to a newer Go version, the update should be skipped. This commonly occurs with pseudo-versioned dependencies tied to newer upstream Git commits that have adopted a higher Go language version. Skipping the update preserves the stability of the release branch's declared compatibility surface.

The exception to this rule is a security fix in a dependency. If a security vulnerability in a dependency can only be resolved by pulling in a version that requires a newer `go` directive, the update is not skipped. Because every release branch inherits `godebug default=go<branch-cut version>` at cut time (see [Preserving GODEBUG-Gated Semantics](#preserving-godebug-gated-semantics-when-the-go-directive-must-be-bumped)), bumping the `go` and `toolchain` directives only re-pins GODEBUG-gated defaults and does not need a case-by-case evaluation with the RHDH Security team. The dependency update and the directive bump land in a single pull request, so that they are reviewed together. The vulnerability itself still follows the usual severity and release decision process.

When evaluating whether a dependency security fix truly requires a `go` directive bump, maintainers should check whether the fix is available in an older version of the dependency that remains compatible with the current `go` directive. The bump should be treated as a last resort, not a default response to a dependency update conflict.

## Renovate Behavior and Review Guidance

The operator repository uses [Renovate](https://docs.renovatebot.com/) to automate dependency and base image updates. The Renovate configuration at `.github/renovate.json` defines separate rules for Go dependencies and Docker base images, and reviewers should understand how each category behaves.

Docker base image updates to the go-toolset image are classified by Renovate as minor updates when the RHEL version component of the tag changes (for example, `9.7` to `9.8`). However, a Docker minor update can carry a major Go version change inside the image. The go-toolset `9.7` image shipped Go 1.25, while go-toolset `9.8` ships Go 1.26. The pull request diff will only show the image tag and digest change; it will not indicate the Go version change. Reviewers must check the Go version inside the image before approving, using the `skopeo inspect` command described in the Verification section below.

Docker minor updates to go-toolset are not automerged by the Renovate configuration. They produce a pull request that requires manual review and approval. This is intentional and must not be changed, because these updates may introduce a new Go compiler version that should be verified against the nightly test suite before merging. Docker patch updates (digest-only changes within the same tag), by contrast, are automerged. These patch updates can still carry Go compiler patch bumps, so maintainers should monitor the nightly test results after they merge.

Go dependency updates are governed by the [`constraints.go`](https://docs.renovatebot.com/golang/#go-binary-version) setting in the Renovate configuration. This setting specifies the Go binary version that Renovate uses when running `go mod tidy` and other Go commands to evaluate dependency updates. Renovate reads its configuration from the repository's default branch only, even when it opens pull requests against release branches, so a copy of `.github/renovate.json` on a release branch is not read; the setting therefore applies to every branch. The pin is the source of truth and the `go` directive is aligned to it (see the main-branch section above); the weekly automation repairs the directive back down to the pin when it finds drift, because a directive above the pin makes Renovate's `go mod tidy` runs use the wrong Go version, producing incorrect dependency resolutions or failures.

The `go` and `toolchain` directive bumps in `go.mod` are tracked and executed separately from go-toolset image updates. They are deliberate changes managed through the Jira release cycle process, not automated by Renovate. On a release branch, a security-driven bump follows the procedure in [Preserving GODEBUG-Gated Semantics](#preserving-godebug-gated-semantics-when-the-go-directive-must-be-bumped) and is covered by the `godebug` pin inherited at branch cut. Renovate does automate patch-level updates to the `toolchain` directive (for example, `go1.25.9` to `go1.25.10`) and opens pull requests for these changes. These pull requests require manual review and are not automerged, which gives maintainers an opportunity to verify the patch before it reaches a release branch.

## Compatibility Guarantee

This policy relies on Go's strong backward compatibility guarantees. The [Go 1 compatibility promise](https://go.dev/doc/go1compat) states that `it is intended that programs written to the Go 1 specification will continue to compile and run correctly, unchanged, over the lifetime of that specification.`.

The [GODEBUG mechanism](https://go.dev/doc/godebug), described in the Release Branches section above, provides an additional safety layer. The nightly test suite provides further coverage against compatibility regressions. If a go-toolset update introduces a behavioral change that affects the operator despite the compatibility promise and GODEBUG protection, the nightly tests are expected to surface the issue before it reaches a release.

This policy was first established during the discussion captured in [RHIDP-12347](https://redhat.atlassian.net/browse/RHIDP-12347), when go-toolset shipped Go 1.24 but the release-1.6 branch declared `go 1.22` in its `go.mod`. The conclusion at that time, which this document formalizes, was that building with a newer go-toolset is safe, that the "one version behind" policy applies to the `go` directive and not to the compiler, and that security fixes in the standard library are received through the go-toolset compiler regardless of the `go.mod` version.

## Verification

To confirm the GODEBUG defaults that a module compiles into its binaries — for example, to verify that a `godebug` pin is in effect on a release branch — run:

```
go list -f '{{.DefaultGODEBUG}}' ./cmd
```

The output lists only the settings that differ from the toolchain defaults, so it is empty when the pin matches the `go` directive, as it does on the main branch. On a release branch whose directive was raised it reports the pinned values: for example, with `godebug default=go1.25` and `go 1.26.0`, `cryptocustomrand=1,httpservecontentmaxranges=1,tlssecpmlkem=0,urlstrictcolons=0`. The same value is recorded in the build information of the resulting binary, which can be inspected with `go version -m <binary>`.

The pin itself can be read with:

```
go mod edit -json | jq -r '.GoDebug[] | "\(.Key)=\(.Value)"'
```

To check the Go compiler version inside a go-toolset image tag before approving a Renovate pull request, run:

```
skopeo inspect docker://registry.access.redhat.com/ubi9/go-toolset:<tag> | \
  python3 -c "import sys,json; print(json.load(sys.stdin)['Labels']['version'])"
```

Replace `<tag>` with the tag from the pull request (for example, `9.8-1777889793`).

To confirm the Go version linked into a shipped operator binary, inspect the software bill of materials:

```
cosign download sbom --platform=linux/amd64 quay.io/rhdh/rhdh-rhel10-operator:<tag> | \
  jq -r '.packages[] | select(.name == "stdlib") | .versionInfo'
```

Replace `<tag>` with the operator image tag (for example, `1.8` or `1.8-91`).

To check available go-toolset versions and determine when a new Go version has become available for the operator, browse the [Go Toolset](https://catalog.redhat.com/en/software/containers/ubi9/go-toolset/61e5c00b4ec9945c18787690) page in the Red Hat Ecosystem Catalog. The catalog lists all available tags and their associated Go versions. Alternatively, query the registry directly using the registry path from the operator's Dockerfile:

```
skopeo inspect docker://registry.access.redhat.com/ubi9/go-toolset:latest | \
  python3 -c "import sys,json; print(json.load(sys.stdin)['Labels']['version'])"
```

## References

- [Go 1 and the Future of Go Programs](https://go.dev/doc/go1compat) — the Go 1 compatibility promise
- [Go, Backwards Compatibility, and GODEBUG](https://go.dev/doc/godebug) — how GODEBUG settings preserve backward compatibility
- [GODEBUG History](https://go.dev/doc/godebug#history) — the settings introduced or changed in each Go release
- [Go 1.26 Release Notes](https://go.dev/doc/go1.26) — the language and runtime semantics introduced by a Go release
- [Go Toolchains](https://go.dev/doc/toolchain) — the `go` and `toolchain` directives in `go.mod`
- [Go Release Policy](https://go.dev/doc/devel/release) — Go's release cadence and supported version policy
- [go.mod File Reference](https://go.dev/doc/modules/gomod-ref) — specification of all `go.mod` directives
- [Red Hat UBI: Images, Repositories, Packages, and Source Code](https://access.redhat.com/articles/4238681) — comprehensive UBI reference
- [Universal Base Images FAQ](https://developers.redhat.com/articles/ubi-faq) — licensing, redistribution, and certification requirements
- [Go Toolset for UBI 9 — Red Hat Ecosystem Catalog](https://catalog.redhat.com/en/software/containers/ubi9/go-toolset/61e5c00b4ec9945c18787690) — available go-toolset image tags and metadata
- [UBI 9 Micro — Red Hat Ecosystem Catalog](https://catalog.redhat.com/en/software/containers/ubi9/ubi-micro/615bd480b75f4efe6f60e1a0) — the runtime base image
- [RHIDP-14096](https://redhat.atlassian.net/browse/RHIDP-14096) — the Jira issue that prompted this policy document
