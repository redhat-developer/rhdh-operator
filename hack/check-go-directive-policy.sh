#!/bin/bash
#
# Enforce the RHDH Go version policy: a release branch's `go` directive in
# go.mod is frozen at branch cut and may not be raised by a pull request. It is
# the branch's declared compatibility floor for every consumer, and it selects
# the GODEBUG defaults compiled into the binary. `toolchain` is not checked: it
# follows the go-toolset image on every branch.
#
# A security fix that cannot land without raising the directive is the one
# exception. Such a PR carries the `kind/security` label, which Renovate adds to
# its vulnerability alerts. The label is the contract: without it this fails, so
# a reviewer who accepts the raise adds it deliberately. The raise must keep the
# base branch's `godebug default=` pin unchanged when the base carries one: the
# pin is what preserves the branch-cut GODEBUG defaults across the raise. A base
# without a pin, a branch cut before the pin existed, has nothing to preserve
# and is not required to grow one.
#
# This script reads two files and nothing else. The workflow fetches the
# proposed head's go.mod as data and never checks the pull request out, so a
# pull request cannot weaken the check that judges it.
#
# --base-ref is the branch the pull request targets, never its own head branch,
# so a topic branch opened against main does not reach the comparison at all.
# Only a pull request that targets a release branch is judged: main is where the
# directive is maintained, and a raise parked on an intermediate branch is
# caught later by the pull request that finally carries it into the release
# branch, because that diff still contains it. A release branch is exactly
# release-<major>.<minor> (e.g. release-2.1): automation parking branches that
# also carry the release- prefix, such as release-1.10-automated-base-images,
# are intermediate branches, not release branches, so their pull requests pass
# here and the raise is judged when it finally targets the release branch.
#
# Usage:
#   hack/check-go-directive-policy.sh --base-ref BRANCH \
#     --base-go-mod PATH --head-go-mod PATH [--labels "label label"]
#
# Exit codes:
#   0 - allowed: not a release branch, no go directive, no raise, a revert, or a kind/security PR
#   1 - the go directive is raised on a release branch, or a kind/security raise moved the godebug pin
#   2 - usage or input error, e.g. a go.mod path that cannot be read

set -euo pipefail

BASE_REF=""
BASE_GO_MOD=""
HEAD_GO_MOD=""
LABELS=""

usage() {
    cat <<'EOF'
Enforce the RHDH Go version policy on release branches.

Usage:
  hack/check-go-directive-policy.sh --base-ref BRANCH \
    --base-go-mod PATH --head-go-mod PATH [--labels "label ..."]

Options:
  --base-ref BRANCH     Branch the pull request targets (e.g. release-2.1)
  --base-go-mod PATH    go.mod at the pull request base
  --head-go-mod PATH    go.mod at the pull request head
  --labels LABELS       Space-separated pull request labels; kind/security allows a raise
  -h, --help            Show this help
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --base-ref) BASE_REF="$2"; shift 2 ;;
        --base-go-mod) BASE_GO_MOD="$2"; shift 2 ;;
        --head-go-mod) HEAD_GO_MOD="$2"; shift 2 ;;
        --labels) LABELS="$2"; shift 2 ;;
        -h|--help) usage; exit 0 ;;
        *) usage >&2; exit 2 ;;
    esac
done

if [[ -z "${BASE_REF}" || -z "${BASE_GO_MOD}" || -z "${HEAD_GO_MOD}" ]]; then
    usage >&2
    exit 2
fi

# A path that cannot be read is an input error, not a go.mod without a go
# directive: the workflow always writes both files (empty when a side has no
# Go module), so a missing or unreadable file means the invocation is wrong.
for go_mod in "${BASE_GO_MOD}" "${HEAD_GO_MOD}"; do
    if [[ ! -f "${go_mod}" || ! -r "${go_mod}" ]]; then
        echo "Cannot read ${go_mod}: it must be a readable go.mod file." >&2
        exit 2
    fi
done

# Print the go directive of a go.mod file, or nothing.
go_directive() {
    local file="$1"
    awk '$1 == "go" && $2 ~ /^[0-9]/ { print $2; exit }' "${file}" 2>/dev/null || true
}

# Print the godebug default= value of a go.mod file, or nothing.
godebug_default() {
    local file="$1"
    awk '$1 == "godebug" && $2 ~ /^default=/ { print substr($2, length("default=") + 1); exit }' \
        "${file}" 2>/dev/null || true
}

# True when $1 is a higher Go version than $2. Compares component by component,
# so 1.26 and 1.26.0 rank equal. Non-numeric input never counts as a raise.
go_version_gt() {
    local left="$1" right="$2" index max
    local -a a b

    if [[ ! "${left}" =~ ^[0-9]+(\.[0-9]+)*$ || ! "${right}" =~ ^[0-9]+(\.[0-9]+)*$ ]]; then
        return 1
    fi

    IFS=. read -r -a a <<< "${left}"
    IFS=. read -r -a b <<< "${right}"
    max=${#a[@]}
    if (( ${#b[@]} > max )); then
        max=${#b[@]}
    fi

    for ((index = 0; index < max; index++)); do
        if (( 10#${a[index]:-0} > 10#${b[index]:-0} )); then
            return 0
        fi
        if (( 10#${a[index]:-0} < 10#${b[index]:-0} )); then
            return 1
        fi
    done
    return 1
}

# Only release-<major>.<minor> counts (e.g. release-2.1, release-1.10). The
# automation parking branches that also carry the release- prefix, such as
# release-1.10-automated-base-images, match the release-* glob but are not
# release branches: whatever they carry is judged by the pull request that
# finally targets the release branch. Anything else — main, topic branches, the
# legacy X.Y.x branches — is out of scope.
if [[ ! "${BASE_REF}" =~ ^release-[0-9]+(\.[0-9]+)*$ ]]; then
    echo "Not a release branch (${BASE_REF}); the go directive may move here. Nothing to check."
    exit 0
fi

base_go=$(go_directive "${BASE_GO_MOD}")
head_go=$(go_directive "${HEAD_GO_MOD}")

if [[ -z "${base_go}" || -z "${head_go}" ]]; then
    echo "No go directive in the base or head go.mod; nothing to compare."
    exit 0
fi

if ! go_version_gt "${head_go}" "${base_go}"; then
    if [[ "${head_go}" == "${base_go}" ]]; then
        echo "The go directive is unchanged (go ${base_go})."
    else
        echo "The go directive moved from ${base_go} to ${head_go} on ${BASE_REF}; not a raise, so allowed."
    fi
    exit 0
fi

if [[ " ${LABELS} " == *" kind/security "* ]]; then
    # The label allows the raise, not a semantics change: when the base carries
    # a godebug default= pin, the raise must keep it unchanged, because that
    # pin is what preserves the branch-cut GODEBUG defaults across the raise.
    base_godebug=$(godebug_default "${BASE_GO_MOD}")
    head_godebug=$(godebug_default "${HEAD_GO_MOD}")
    if [[ -n "${base_godebug}" && "${head_godebug}" != "${base_godebug}" ]]; then
        cat >&2 <<EOF
The go directive is raised from ${base_go} to ${head_go} on ${BASE_REF} with
kind/security, but the godebug default= pin moved from ${base_godebug} to
${head_godebug:-removed}.

The pin preserves the branch-cut GODEBUG defaults across a security-driven
raise. Keep godebug default=${base_godebug} unchanged in this raise; move the
pin itself on main, where the go directive is maintained.
EOF

        if [[ "${GITHUB_ACTIONS:-}" == "true" ]]; then
            echo "::error title=Go directive policy::${BASE_REF}: this kind/security raise must keep godebug default=${base_godebug} unchanged." >&2
        fi
        exit 1
    fi

    echo "The go directive is raised from ${base_go} to ${head_go} on ${BASE_REF}; allowed because this pull request carries kind/security."
    echo "Confirm the security fix cannot land without it; the godebug default= pin is unchanged (${base_godebug:-none on the base})."
    exit 0
fi

cat >&2 <<EOF
${BASE_REF} raises the go directive from ${base_go} to ${head_go}.

The go directive is frozen at branch cut on release branches: it is the
branch's compatibility floor for every consumer and selects the GODEBUG
defaults compiled into the binary. Raise it on main instead, where it is
maintained, and raise toolchain here if the go-toolset image moved.

A security fix that cannot land without it is the one exception: add the
kind/security label to this pull request, which Renovate adds to vulnerability
alerts, and say why in the description. Without the label this check fails.
EOF

if [[ "${GITHUB_ACTIONS:-}" == "true" ]]; then
    echo "::error title=Go directive policy::${BASE_REF}: go ${base_go} -> ${head_go} raises the directive on a release branch. Revert it, or add the kind/security label if a security fix cannot land without it." >&2
fi

exit 1
