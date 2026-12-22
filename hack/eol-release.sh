#!/usr/bin/env bash
#
# Mark a release branch as end-of-life in the CI and Renovate configuration.
#
# Given the EOL branch (e.g. release-1.10), remove it from:
#   - .github/workflows/nightly.yaml                          (nightly matrix)
#   - .github/workflows/nightly-upgrade-test.yaml             (upgrade paths)
#   - .github/renovate.json                                   (disable updates)
#
# The caller names the branch; no assumption is made about release cadence
# or how many streams are supported in parallel. The branch must exist on
# the queried remote (--remote, origin by default), and the stream must
# have shipped at least one x.y.* release tag.
#
# When .github/workflows/nightly-postgresql-upgrade-test.yaml tests an
# upgrade path that involves the EOL branch, the whole workflow file is
# removed: it exists to test exactly that one path.
#
# Dry-run by default; pass --write to apply the edits.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/eol-release.XXXXXX")"

cleanup() {
    local exit_code=$?
    rm -rf -- "${WORK}" || true
    return "${exit_code}"
}

trap cleanup EXIT

REMOTE="origin"
BRANCH=""
WRITE=0
CHANGED=0

log()  { printf '%s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die()  { printf 'error: %s\n' "$*" >&2; exit 2; }

usage() {
    cat <<'EOF'
Usage:
  ./hack/eol-release.sh --branch <release branch> [--write] [--root <dir>]

Options:
  --branch <release-x.y>   EOL branch, e.g. release-1.10 (required)
  --remote <name>          Remote to validate against (default: origin)
  --write                  Apply the edits (default: dry-run, prints a diff)
  --root <dir>             Repository root (default: parent of this script)
  -h, --help               Show this help
EOF
}

parse_args() {
    local argument
    while [[ $# -gt 0 ]]; do
        argument="$1"
        case "${argument}" in
            --branch)    [[ $# -ge 2 ]] || die "--branch needs a value"; BRANCH="$2"; shift 2 ;;
            --remote)    [[ $# -ge 2 ]] || die "--remote needs a value"; REMOTE="$2"; shift 2 ;;
            --root)      [[ $# -ge 2 ]] || die "--root needs a value"; ROOT="$2"; shift 2 ;;
            --write)     WRITE=1; shift ;;
            --dry-run)   WRITE=0; shift ;;
            -h|--help)   usage; exit 0 ;;
            *) die "unknown argument: ${argument}" ;;
        esac
    done
    [[ -n "${BRANCH}" ]] || { usage >&2; die "--branch is required"; }
    [[ "${BRANCH}" =~ ^release-[0-9]+\.[0-9]+$ ]] || die "not a release branch (expected release-x.y): ${BRANCH}"
    [[ -d "${ROOT}/.github" ]] || die "not a repository root: ${ROOT}"
}

# The branch must exist on origin, and the stream must have shipped at least
# one x.y.* release tag. Read-only remote queries; they make no assumption
# about release cadence or the number of supported streams.
validate_branch() {
    local minor="${BRANCH#release-}" refs
    if ! refs="$(git -C "${ROOT}" ls-remote "${REMOTE}" "refs/heads/${BRANCH}" 2>&1)"; then
        die "could not query ${REMOTE} branches: ${refs}"
    fi
    [[ -n "${refs}" ]] || die "branch ${BRANCH} does not exist on ${REMOTE}"
    if ! refs="$(git -C "${ROOT}" ls-remote "${REMOTE}" "refs/tags/${minor}.*" 2>&1)"; then
        die "could not query ${REMOTE} tags: ${refs}"
    fi
    [[ -n "${refs}" ]] || die "no ${minor}.* release tag on ${REMOTE}; ${BRANCH} has not shipped a release"
}

# Swap $1 for $2, respecting dry-run and recording whether anything changed.
commit_file() {
    local file="$1" tmp="$2" rel
    rel="${file#"${ROOT}"/}"
    if cmp -s "${file}" "${tmp}"; then
        log "unchanged  ${rel}"
        return 0
    fi
    CHANGED=1
    log "update     ${rel}"
    if (( WRITE )); then
        mv "${tmp}" "${file}"
    else
        diff -u "${file}" "${tmp}" || true
    fi
}

# Drop "- <branch>" from a YAML matrix list.
edit_nightly_matrix() {
    local file="$1" branch="$2" tmp
    tmp="${WORK}/nightly.yaml.new"
    if ! grep -qE "^[[:space:]]*-[[:space:]]*${branch}[[:space:]]*$" "${file}"; then
        log "no nightly matrix entry for ${branch} (already removed)"
        return 0
    fi
    awk -v b="${branch}" '
        $0 ~ "^[[:space:]]*-[[:space:]]*" b "[[:space:]]*$" { next }
        { print }
    ' "${file}" > "${tmp}"
    commit_file "${file}" "${tmp}"
}

# Drop "- from_branch: X" / "to_branch: Y" pairs mentioning $branch.
# Leaves the file untouched (with a warning) if this would empty the matrix.
edit_upgrade_matrix() {
    local file="$1" branch="$2" tmp remaining
    tmp="${WORK}/$(basename "${file}").new"
    if ! grep -qE "^[[:space:]]*(-[[:space:]]*)?(from|to)_branch:[[:space:]]*${branch}[[:space:]]*$" "${file}"; then
        log "no upgrade path for ${branch} in $(basename "${file}") (already removed)"
        return 0
    fi
    awk -v b="${branch}" '
        { line[NR] = $0 }
        END {
            removed = 0
            for (i = 1; i <= NR; i++) {
                if (line[i] ~ /^[[:space:]]*-[[:space:]]*from_branch:/ && line[i+1] ~ /^[[:space:]]*to_branch:/) {
                    f = line[i];   sub(/.*from_branch:[[:space:]]*/, "", f); sub(/[[:space:]]+$/, "", f)
                    t = line[i+1]; sub(/.*to_branch:[[:space:]]*/, "", t);   sub(/[[:space:]]+$/, "", t)
                    if (f == b || t == b) { i++; removed++; continue }
                }
                print line[i]
            }
            if (removed == 0) exit 3
        }
    ' "${file}" > "${tmp}" || die "failed to rewrite ${file}"
    remaining="$(grep -cE '^[[:space:]]*-[[:space:]]*from_branch:' "${tmp}" || true)"
    if [[ "${remaining}" -eq 0 ]]; then
        warn "$(basename "${file}") would have an empty matrix; left unchanged, fix it by hand"
        rm -f "${tmp}"
        return 0
    fi
    commit_file "${file}" "${tmp}"
}

# Append an "enabled: false" rule for the branch to packageRules.
# Appended last on purpose: in Renovate, later matching rules win.
edit_renovate() {
    local file="$1" branch="$2" tmp
    tmp="${WORK}/renovate.json.new"
    # Whitespace-insensitive match: the rule may be single- or multi-line.
    if tr -d '[:space:]' < "${file}" | grep -qF "[\"${branch}\"]"; then
        log "renovate already disables ${branch}"
        return 0
    fi
    awk -v b="${branch}" '
        { line[NR] = $0 }
        END {
            depth = 0; endline = 0
            for (i = 1; i <= NR && !endline; i++) {
                if (depth == 0 && line[i] !~ /"packageRules"[[:space:]]*:[[:space:]]*\[/) continue
                n = length(line[i]); instr = 0
                for (j = 1; j <= n; j++) {
                    c = substr(line[i], j, 1)
                    if (c == "\"") instr = !instr
                    else if (!instr) {
                        if (c == "[") depth++
                        else if (c == "]") { depth--; if (depth == 0) { endline = i; break } }
                    }
                }
            }
            if (!endline) exit 5
            if (line[endline-1] !~ /^[[:space:]]*\}[[:space:]]*$/) exit 4
            for (i = 1; i < endline; i++) {
                if (i == endline - 1) print line[i] ","; else print line[i]
            }
            print "    {"
            print "      \"description\": \"" b " is end-of-life: no dependency updates\","
            print "      \"matchBaseBranches\": [\"" b "\"],"
            print "      \"enabled\": false"
            print "    }"
            for (i = endline; i <= NR; i++) print line[i]
        }
    ' "${file}" > "${tmp}" || die "could not insert packageRules entry in ${file}"
    if command -v jq >/dev/null 2>&1; then
        jq -e . "${tmp}" >/dev/null || die "renovate.json would be invalid JSON"
    fi
    commit_file "${file}" "${tmp}"
}

# The postgresql upgrade workflow tests exactly one upgrade path. When
# either of its branches reaches EOL, the whole file goes.
remove_postgresql_workflow() {
    local file="${ROOT}/.github/workflows/nightly-postgresql-upgrade-test.yaml" branch="$1"
    [[ -f "${file}" ]] || return 0
    if ! grep -qE "^[[:space:]]*(-[[:space:]]*)?(from|to)_branch:[[:space:]]*${branch}[[:space:]]*$" "${file}"; then
        return 0
    fi
    if (( WRITE )); then
        rm "${file}"
    fi
    CHANGED=1
    log "remove     .github/workflows/nightly-postgresql-upgrade-test.yaml"
}

write_outputs() {
    local eol_branch="$1" changed="$2"
    printf 'EOL_BRANCH=%s\nCHANGED=%s\n' "${eol_branch}" "${changed}"
}

main() {
    parse_args "$@"
    validate_branch

    local eol_branch="${BRANCH}" changed=false
    log "eol=${eol_branch}"

    edit_nightly_matrix "${ROOT}/.github/workflows/nightly.yaml" "${eol_branch}"
    edit_upgrade_matrix "${ROOT}/.github/workflows/nightly-upgrade-test.yaml" "${eol_branch}"
    edit_renovate "${ROOT}/.github/renovate.json" "${eol_branch}"
    remove_postgresql_workflow "${eol_branch}"

    (( CHANGED )) && changed=true
    if [[ "${changed}" == "false" ]]; then
        log "nothing to do"
    elif (( ! WRITE )); then
        log "dry-run: no files written (use --write to apply)"
    fi
    write_outputs "${eol_branch}" "${changed}"
}

main "$@"