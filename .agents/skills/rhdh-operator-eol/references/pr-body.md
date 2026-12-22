# EOL pull-request body content

Fill `.github/PULL_REQUEST_TEMPLATE.md` (read from the target branch,
`origin/main`) with this material. The template owns the structure; this file
owns the content. Replace `{eol_branch}` and `{tickets}`.

- **Description**: End of life `{eol_branch}`:
  - Remove `{eol_branch}` from the nightly matrix and the upgrade paths.
  - Append a Renovate `enabled: false` rule for `{eol_branch}`.
  - Remove the `nightly-postgresql-upgrade-test.yaml` workflow, which
    existed to test the `{eol_branch}` upgrade path; drop this item when
    that workflow was not removed.
  - The branch itself is not deleted.
- **Which issue(s) does this PR fix or relate to**: `{tickets}` — the Jira
  key from the conversation, for example `RHIDP-9776`, or `None.` when no
  key exists.
- **PR acceptance criteria**: tick the boxes this pull request satisfies.
- **How to test changes / Special notes to the reviewer**: verify that
  `nightly.yaml` and `nightly-upgrade-test.yaml` no longer list
  `{eol_branch}`, that `renovate.json` carries the `enabled: false` rule
  for `{eol_branch}`, and that `nightly-postgresql-upgrade-test.yaml` is
  gone when it was removed.
- **Container Images**: none; this pull request changes CI configuration only.
