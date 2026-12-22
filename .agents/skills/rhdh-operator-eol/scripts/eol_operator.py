#!/usr/bin/env python3
"""Run rhdh-operator hack/eol-release.sh for one EOL branch.

Never commits, pushes, or opens a pull request. JSON goes to stdout; the
operator script's log goes to stderr.
"""

from __future__ import annotations

import argparse
import json
import re
import subprocess
import sys
from pathlib import Path

RELEASE_BRANCH = re.compile(r"^release-[0-9]+\.[0-9]+$")
BARE_BRANCH_VERSION = re.compile(r"^[0-9]+\.[0-9]+$")
FULL_VERSION = re.compile(r"^[0-9]+\.[0-9]+\.[0-9]+$")
UPDATE_LINE = re.compile(r"^update\s+(\S+)\s*$")
REMOVE_LINE = re.compile(r"^remove\s+(\S+)\s*$")
KEY_LINE = re.compile(r"^(EOL_BRANCH|CHANGED)=(.*)$")

# UPDATE_LINE, REMOVE_LINE, and KEY_LINE parse hack/eol-release.sh's log
# (commit_file, remove_postgresql_workflow, write_outputs). The shell
# script owns that format; when it changes, update this wrapper to match.


def die(message: str, code: int = 2) -> None:
    print(f"error: {message}", file=sys.stderr)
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


def parse_operator_log(log: str) -> tuple[str, bool, list[str]]:
    eol_branch = ""
    changed = False
    files: list[str] = []
    for line in log.splitlines():
        update = UPDATE_LINE.match(line)
        if update:
            files.append(update.group(1))
            continue
        remove = REMOVE_LINE.match(line)
        if remove:
            files.append(remove.group(1))
            continue
        key = KEY_LINE.match(line)
        if not key:
            continue
        name, value = key.group(1), key.group(2)
        if name == "EOL_BRANCH":
            eol_branch = value
        elif name == "CHANGED":
            changed = value == "true"
    return eol_branch, changed, files


def run_operator(root: Path, branch: str, remote: str, write: bool) -> str:
    script = root / "hack" / "eol-release.sh"
    if not script.is_file():
        die(f"missing {script}")
    command = [
        str(script),
        "--branch",
        branch,
        "--remote",
        remote,
        "--root",
        str(root),
    ]
    if write:
        command.append("--write")
    result = subprocess.run(command, check=False, capture_output=True, text=True)
    if result.stderr:
        sys.stderr.write(result.stderr)
        if not result.stderr.endswith("\n"):
            sys.stderr.write("\n")
    if result.stdout:
        sys.stderr.write(result.stdout)
        if not result.stdout.endswith("\n"):
            sys.stderr.write("\n")
    if result.returncode != 0:
        raise SystemExit(result.returncode)
    return result.stdout


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description=(
            "Run rhdh-operator hack/eol-release.sh for one EOL branch. "
            "Prints one JSON object. Does not commit or push."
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
        help="apply the operator script edits (default: dry-run)",
    )
    return parser


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    root = Path(args.root).expanduser().resolve()
    if not (root / ".github").is_dir():
        die(f"not a repository root: {root}")

    branch = normalize_branch(args.branch)

    log = run_operator(root, branch, remote=args.remote, write=args.write)
    eol_branch, changed, files = parse_operator_log(log)
    payload = {
        "eol_branch": eol_branch,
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
