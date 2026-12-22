# EOL an rhdh-operator release branch

Given a `release-*` branch, edit
`redhat-developer/rhdh-operator` on `main` and open a pull request as the
signed-in user.

## 1. Resolve the checkout and preflight

This skill lives in the operator repository. Use the git root of the current
working tree. Do not invoke `/rhdh-context`. Do not tell the user to run
`/setup-rhdh-skills` to find the checkout.

```bash
command -v git >/dev/null || { echo "git is required" >&2; exit 1; }
command -v python3 >/dev/null || { echo "python3 is required" >&2; exit 1; }
command -v gh >/dev/null || { echo "gh is required" >&2; exit 1; }
gh auth status >/dev/null 2>&1 || { echo "gh must be authenticated as the pushing user" >&2; exit 1; }
REPO="$(git rev-parse --show-toplevel)"
test -x "${REPO}/hack/eol-release.sh"
test -f "${REPO}/.agents/skills/rhdh-operator-eol/scripts/eol_operator.py"
CANONICAL_REMOTE="${CANONICAL_REMOTE:-}"
if [[ -z "${CANONICAL_REMOTE}" ]]; then
  for remote in $(git -C "${REPO}" remote); do
    case "$(git -C "${REPO}" remote get-url "${remote}")" in
      *redhat-developer/rhdh-operator*) CANONICAL_REMOTE="${remote}"; break ;;
    esac
  done
fi
[[ -n "${CANONICAL_REMOTE}" ]] || { echo "no remote points at redhat-developer/rhdh-operator; set CANONICAL_REMOTE to override" >&2; exit 1; }
git -C "${REPO}" remote get-url "${CANONICAL_REMOTE}" >/dev/null 2>&1 || { echo "CANONICAL_REMOTE is not a remote: ${CANONICAL_REMOTE}" >&2; exit 1; }
case "$(git -C "${REPO}" remote get-url origin)" in
  *x-access-token*) echo "origin carries an App token" >&2; exit 1 ;;
esac
```

Stop when `git` or `python3` is missing, `hack/eol-release.sh` is absent,
no remote points at `redhat-developer/rhdh-operator`, or `origin` contains
`x-access-token`. `origin` may be the canonical repository or a fork of it;
push must use the user's SSH remote or a user credential that can edit
workflow files. Do not rewrite `origin` to an App token URL or
`RHDH_BOT_TOKEN`. Set `CANONICAL_REMOTE` before the preflight to override
the discovery, for example when a mirror's URL does not match; the value
must name an existing remote.

Python 3.9+, `git`, and `gh` are required. `gh` must be authenticated as the
user who will push the branch, because only that identity can edit workflow
files.

Accept any spelling and normalize it:

| User said | Wrapper flag |
|---|---|
| `release-1.10`, `1.10`, or `1.10.5` | `--branch release-1.10` |

Asking to EOL `x.y.z` is the same as asking to EOL `x.y`: every z-stream
tag belongs to the same `release-x.y` branch, so the z suffix is ignored.

The skill makes no assumption about release cadence or how many streams are
supported in parallel: it ends the life of exactly the branch it is given,
whenever the maintainer asks.

Fill `{tickets}` with a Jira key only when the conversation already has one,
such as `RHIDP-9776`. Do not invent one.

## 2. Prepare a local review branch and dry-run

`${eol_branch}` below is the normalized branch name from the table above.
The skill works in the current checkout: start from a clean tree, then
create the review branch from the canonical remote's `main`, so the pull
request always targets current history.

```bash
SKILL_DIR="${REPO}/.agents/skills/rhdh-operator-eol"
test -z "$(git -C "${REPO}" status --porcelain --untracked-files=all)"
git -C "${REPO}" fetch "${CANONICAL_REMOTE}" main
git -C "${REPO}" switch -c "chore/eol-${eol_branch}" "${CANONICAL_REMOTE}/main"
```

Dry-run. The script verifies read-only, against the canonical remote, that
the branch exists and that the stream has shipped at least one `x.y.*`
release tag:

```bash
python3 "${SKILL_DIR}/scripts/eol_operator.py" \
  --root "${REPO}" --remote "${CANONICAL_REMOTE}" --branch "${eol_branch}"
```

The wrapper prints one JSON object on stdout and the `hack/eol-release.sh`
log on stderr. Consume the whole JSON object. It names `eol_branch`,
`changed`, and `files`. Dry-run performs no fetch, branch, write, commit,
push, or pull-request operation. Apply the stop rules to this run:

- Stop when the wrapper exits non-zero and prints no JSON: report the
  error from the log (missing branch, no release tag, or another failure).
- Stop when `eol_branch` is empty or does not name the requested branch:
  the script output did not parse.
- Stop when `changed` is false: the matrices already omit that branch.
- Stop and ask the user when the log contains "would have an empty
  matrix": `hack/eol-release.sh` left `nightly-upgrade-test.yaml`
  untouched because removing the branch would empty it. Finishing the EOL
  needs a manual decision about that file; do not run `--write` yet.

## 3. Apply the edits

```bash
python3 "${SKILL_DIR}/scripts/eol_operator.py" \
  --root "${REPO}" --remote "${CANONICAL_REMOTE}" --branch "${eol_branch}" --write
git -C "${REPO}" diff --check
git -C "${REPO}" diff -- \
  .github/workflows/nightly.yaml \
  .github/workflows/nightly-upgrade-test.yaml \
  .github/renovate.json
```

`--write` edits only those files. It never stages, commits, fetches, pushes,
or calls `gh`. Show the JSON and the diff before any publication plan.

`hack/eol-release.sh` never edits `nightly-postgresql-upgrade-test.yaml`.
Check that file for the EOL branch after the `--write` run and edit it by
hand when it appears; PR #4044 left that removal to a manual change.

The user's request to EOL this branch authorizes the local review branch,
those named file edits after the dry run, and the manual
`nightly-postgresql-upgrade-test.yaml` edit.

## 4. Build the fixed pull-request payload

Read `.github/PULL_REQUEST_TEMPLATE.md` from the target branch (`origin/main`)
and fill every section with the material in `${SKILL_DIR}/references/pr-body.md`,
replacing `{eol_branch}` and `{tickets}` there. Keep the template's
sections in their order and wording, keep any boilerplate it ships, and tick
the acceptance-criteria boxes this pull request satisfies. Do not invoke a
prose editor. Write the filled body to a unique temporary file.

Title:

```text
chore(ci): end of life {eol_branch}
```

Resolve attribution from what is known and stop there. Write the tool that
actually ran, for example `paseo (pi + DeepSeek V4.1 Flash (EnMaaS), thinking:
off)`, dropping every part you cannot confirm. Put an `Assisted-By:` trailer
with that payload on the commit, and append the same line after the template
sections in the body.

## 5. Commit, push, and open the pull request

Commit and open the pull request without a separate approval gate. The pull
request edits workflow YAML and always needs a human review before merge, and
this skill never adds `lgtm` or `approved`; that review is the safety
boundary.

Commit the paths in the JSON `files` list, plus the manual
`nightly-postgresql-upgrade-test.yaml` edit when it was needed: `git add --
<paths>`, then `git commit` with the title as the subject and the
`Assisted-By:` trailer. Verify with `git show --stat --oneline HEAD`.

```bash
git -C "${REPO}" push -u origin "chore/eol-${eol_branch}"
gh pr create --repo redhat-developer/rhdh-operator \
  --base main --head "chore/eol-${eol_branch}" \
  --title "chore(ci): end of life ${eol_branch}" \
  --body-file <temp>
```

In a fork checkout the push lands on `origin` (the fork); pass
`--head "<owner>:chore/eol-${eol_branch}"` to `gh pr create`, with the
owner taken from the `origin` URL.

Report the pull-request URL `gh pr create` prints. Do not pass `--label`:
this pull request edits workflow YAML and needs a human review. When the
push or `gh pr create` fails, report the local commit and leave the pull
request uncreated.

## 6. Report

Report the EOL branch, changed paths, local commit SHA, pull-request URL,
and the outcome of every publication operation. Also report whether
`nightly-postgresql-upgrade-test.yaml` referenced the EOL branch and what
became of the manual edit. When the push or the pull request failed, state
that nothing was pushed and no pull request was opened. The EOL branch in
the operator repository is not deleted by this skill.
