# Nightly failure reports (Slack)

A single scheduled workflow in **rhdh-operator** posts a daily digest of failing
*scheduled* GitHub Actions workflows for the Install-managed public repos to
**#rhdh-team-install**.

## What is reported
- One aggregated Slack message **per configured repo**, daily at ~11:30 UTC.
- Only `schedule`-event runs count (PR checks and manual reruns do not).
- Each section lists failed matrix legs (with links), per-leg history (last 7
  runs), failing-since streak, and a Jira link when configured.
- All-green repos get a short green heartbeat so a dead reporter is noticeable.
- Workflows whose latest scheduled run is older than 14 days are skipped
  (avoids reporting deleted / abandoned schedules).

## Where it lives
All of the reporter lives in this repository:
- `.github/workflows/nightly-report.yaml`
- `.github/scripts/nightly-report.ts`
- `.github/nightly-report.json`
- this doc

Other Install repos do **not** host a copy.

## Auth assumption
Target repos must remain **public**. The default `GITHUB_TOKEN` reads their
Actions APIs without a PAT. If a repo becomes private, add a GitHub App or
fine-scoped PAT before cross-repo reporting will work again.

## Adding / changing a repository
Edit `.github/nightly-report.json` under `repos`:

    "redhat-developer/new-repo": {
      "ignoreWorkflows": ["nightly-report.yaml", "sync-lightspeed-configs.yaml"],
      "workflows": {
        "nightly.yaml": { "jira": "RHDHBUGS-1234" }
      }
    }

No secret is needed on the new repo. The webhook secret stays on rhdh-operator only.

## Adding a new nightly workflow
Nothing to do for discovery. Any workflow with a `schedule` trigger is found
automatically once it has run once. To attach a Jira issue, add the workflow
file name under that repo's `workflows` map in `.github/nightly-report.json`.

## Ignoring a workflow
Add its file name to that repo's `ignoreWorkflows` (housekeeping / scans should
stay ignored; nightly *test* workflows should not).

## Testing
- Actions → Nightly Slack Report → Run workflow → `dry_run=true`, optional `repo`.
- Locally (all repos):

      GH_TOKEN=$(gh auth token) DRY_RUN=true \
        node .github/scripts/nightly-report.ts

- Locally (one repo):

      REPO=redhat-developer/rhdh-chart GH_TOKEN=$(gh auth token) DRY_RUN=true \
        node .github/scripts/nightly-report.ts

- On Node 22 locally, add `--experimental-strip-types` before the script path.
  CI uses Node 24, which strips types without the flag.
- The workflow must be on the default branch for the schedule to fire.

## Secret
Repository secret `RHDH_NIGHTLY_WEBHOOK` on **rhdh-operator** only (incoming
webhook for #rhdh-team-install).
