#!/usr/bin/env python3
"""End of life one rhdh-operator release branch.

Edits .github/workflows/nightly.yaml and
.github/workflows/nightly-upgrade-test.yaml, appends a Renovate
"enabled: false" rule to .github/renovate.json, and removes
.github/workflows/nightly-postgresql-upgrade-test.yaml when its upgrade
path involves the EOL branch (that workflow tests exactly one path).

The caller names the branch; no assumption is made about release cadence
or how many streams are supported in parallel. The branch must exist on
the queried remote (--remote, origin by default), and the stream must
have shipped at least one x.y.* release tag.

Never stages, commits, fetches, pushes, or opens a pull request.
Dry-run by default; pass --write to apply the edits. JSON goes to stdout;
the log goes to stderr.
"""

from __future__ import annotations

import argparse
import difflib
import json
import re
import subprocess
import sys
from pathlib import Path

RELEASE_BRANCH = re.compile(r"^release-[0-9]+\.[0-9]+$")
BARE_BRANCH_VERSION = re.compile(r"^[0-9]+\.[0-9]+$")
FULL_VERSION = re.compile(r"^[0-9]+\.[0-9]+\.[0-9]+$")

NIGHTLY_FILE = ".github/workflows/nightly.yaml"
UPGRADE_FILE = ".github/workflows/nightly-upgrade-test.yaml"
RENOVATE_FILE = ".github/renovate.json"
POSTGRESQL_FILE = ".github/workflows/nightly-postgresql-upgrade-test.yaml"


def log(message: str) -> None:
    print(message, file=sys.stderr)


def die(message: str, code: int = 2) -> None:
    log(f"error: {message}")
    raise SystemExit(code)


def normalize_branch(value: str) -> str:
    if RELEASE_BRANCH.fullmatch(value):
        return value
    if BARE_BRANCH_VERSION.fullmatch(value):
        return f"release-{value}"
    if FULL_VERSION.fullmatch(value):
        # EOL x.y.z is the same as EOL x.y: every z-stream tag belongs to
        # the same release-x.y branch.
        return f"release-{value.rsplit('.', 1)[0]}"
    die(f"not a release branch (expected release-x.y, x.y, or x.y.z): {value}")


def validate_branch(root: Path, branch: str, remote: str) -> None:
    minor = branch.removeprefix("release-")
    result = subprocess.run(
        ["git", "-C", str(root), "ls-remote", remote, f"refs/heads/{branch}"],
        check=False,
        capture_output=True,
        text=True,
    )
    if result.returncode != 0:
        die(f"could not query {remote} branches: {result.stderr.strip()}")
    if not result.stdout.strip():
        die(f"branch {branch} does not exist on {remote}")
    result = subprocess.run(
        ["git", "-C", str(root), "ls-remote", remote, f"refs/tags/{minor}.*"],
        check=False,
        capture_output=True,
        text=True,
    )
    if result.returncode != 0:
        die(f"could not query {remote} tags: {result.stderr.strip()}")
    if not result.stdout.strip():
        die(f"no {minor}.* release tag on {remote}; {branch} has not shipped a release")


def apply_edit(root: Path, relpath: str, new_text: str, write: bool) -> bool:
    path = root / relpath
    old_text = path.read_text()
    if old_text == new_text:
        log(f"unchanged  {relpath}")
        return False
    log(f"update     {relpath}")
    if write:
        path.write_text(new_text)
    else:
        sys.stderr.writelines(
            difflib.unified_diff(
                old_text.splitlines(keepends=True),
                new_text.splitlines(keepends=True),
                fromfile=relpath,
                tofile=f"{relpath} (new)",
            )
        )
    return True


def edit_nightly_matrix(root: Path, branch: str, write: bool) -> bool:
    entry = re.compile(r"^[ \t]*-[ \t]*" + re.escape(branch) + r"[ \t]*$")
    lines = (root / NIGHTLY_FILE).read_text().splitlines(keepends=True)
    if not any(entry.match(line) for line in lines):
        log(f"no nightly matrix entry for {branch} (already removed)")
        return False
    new_text = "".join(line for line in lines if not entry.match(line))
    return apply_edit(root, NIGHTLY_FILE, new_text, write)


def edit_upgrade_matrix(root: Path, branch: str, write: bool) -> bool:
    from_line = re.compile(r"^[ \t]*-[ \t]*from_branch:[ \t]*")
    to_line = re.compile(r"^[ \t]*to_branch:[ \t]*")
    remaining = re.compile(r"^[ \t]*-[ \t]*from_branch:")
    reference = re.compile(
        r"^[ \t]*(-[ \t]*)?(from|to)_branch:[ \t]*" + re.escape(branch) + r"[ \t]*$"
    )
    lines = (root / UPGRADE_FILE).read_text().splitlines(keepends=True)
    if not any(reference.match(line) for line in lines):
        log(f"no upgrade path for {branch} in nightly-upgrade-test.yaml (already removed)")
        return False
    out: list[str] = []
    removed = 0
    i = 0
    while i < len(lines):
        if i + 1 < len(lines) and from_line.match(lines[i]) and to_line.match(lines[i + 1]):
            f = from_line.split(lines[i], 1)[1].strip()
            t = to_line.split(lines[i + 1], 1)[1].strip()
            if f == branch or t == branch:
                i += 2
                removed += 1
                continue
        out.append(lines[i])
        i += 1
    if removed == 0:
        die(f"failed to rewrite {UPGRADE_FILE}")
    if not any(remaining.match(line) for line in out):
        log("warning: nightly-upgrade-test.yaml would have an empty matrix; left unchanged, fix it by hand")
        return False
    return apply_edit(root, UPGRADE_FILE, "".join(out), write)


def find_package_rules_end(lines: list[str]) -> int | None:
    depth = 0
    started = False
    for i, line in enumerate(lines):
        instr = False
        for j, char in enumerate(line):
            if char == '"':
                instr = not instr
                continue
            if instr:
                continue
            if not started and char == "[" and '"packageRules"' in line[:j]:
                started = True
            if started:
                if char == "[":
                    depth += 1
                elif char == "]":
                    depth -= 1
                    if depth == 0:
                        return i
    return None


def edit_renovate(root: Path, branch: str, write: bool) -> bool:
    text = (root / RENOVATE_FILE).read_text()
    if f'["{branch}"]' in "".join(text.split()):
        log(f"renovate already disables {branch}")
        return False
    lines = text.splitlines(keepends=True)
    endline = find_package_rules_end(lines)
    if endline is None or endline < 1:
        die(f"could not insert packageRules entry in {RENOVATE_FILE}")
    if not re.match(r"^[ \t]*\}[ \t\r\n]*$", lines[endline - 1]):
        die(f"could not insert packageRules entry in {RENOVATE_FILE}")
    rule = [
        "    {\n",
        f'      "description": "{branch} is end-of-life: no dependency updates",\n',
        f'      "matchBaseBranches": ["{branch}"],\n',
        '      "enabled": false\n',
        "    }\n",
    ]
    new_lines = (
        lines[: endline - 1]
        + [lines[endline - 1].rstrip("\n") + ",\n"]
        + rule
        + lines[endline:]
    )
    new_text = "".join(new_lines)
    try:
        json.loads(new_text)
    except json.JSONDecodeError:
        die(f"{RENOVATE_FILE} would be invalid JSON")
    return apply_edit(root, RENOVATE_FILE, new_text, write)


def remove_postgresql_workflow(root: Path, branch: str, write: bool) -> str | None:
    path = root / POSTGRESQL_FILE
    if not path.is_file():
        return None
    reference = re.compile(
        r"^[ \t]*(-[ \t]*)?(from|to)_branch:[ \t]*" + re.escape(branch) + r"[ \t]*$"
    )
    if not any(reference.match(line) for line in path.read_text().splitlines(keepends=True)):
        return None
    if write:
        path.unlink()
    log(f"remove     {POSTGRESQL_FILE}")
    return POSTGRESQL_FILE


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description=(
            "End of life one rhdh-operator release branch. Prints one JSON "
            "object. Does not commit or push."
        )
    )
    parser.add_argument("--root", required=True, help="rhdh-operator repository root")
    parser.add_argument(
        "--branch",
        required=True,
        help="EOL branch, e.g. release-1.9, 1.9, or 1.9.5",
    )
    parser.add_argument(
        "--remote",
        default="origin",
        help="remote to validate against (default: origin)",
    )
    parser.add_argument(
        "--write",
        action="store_true",
        help="apply the edits (default: dry-run, prints a diff)",
    )
    return parser


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    root = Path(args.root).expanduser().resolve()
    if not (root / ".github").is_dir():
        die(f"not a repository root: {root}")

    branch = normalize_branch(args.branch)
    validate_branch(root, branch, args.remote)
    log(f"eol={branch}")

    files: list[str] = []
    if edit_nightly_matrix(root, branch, args.write):
        files.append(NIGHTLY_FILE)
    if edit_upgrade_matrix(root, branch, args.write):
        files.append(UPGRADE_FILE)
    if edit_renovate(root, branch, args.write):
        files.append(RENOVATE_FILE)
    removed = remove_postgresql_workflow(root, branch, args.write)
    if removed:
        files.append(removed)

    changed = bool(files)
    if not changed:
        log("nothing to do")
    elif not args.write:
        log("dry-run: no files written (use --write to apply)")

    payload = {
        "eol_branch": branch,
        "changed": changed,
        "remote": args.remote,
        "write": args.write,
        "root": str(root),
        "files": files,
    }
    json.dump(payload, sys.stdout, indent=2, sort_keys=True)
    sys.stdout.write("\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
