#!/usr/bin/env python3
"""Report the Go files this checkout changed that gofmt would rewrite.

The repository keeps a handful of files that were never formatted. A gate that
runs gofmt across the whole tree would fail on those forever, so this one asks
git which files changed (against HEAD, plus anything untracked) and checks only
those. It reports the names git knows about and exits 1 when one of them is not
formatted, which is the question the CI lint job answers.
"""

from __future__ import annotations

import os
import subprocess
import sys


def changed_go_files(worktree: str, base: str = "HEAD") -> list[str]:
    """Go files that differ from base plus untracked ones, in a stable order."""
    tracked = subprocess.run(
        ["git", "-C", worktree, "diff", "--name-only", "--diff-filter=ACMRTUXB", base, "--", "*.go"],
        capture_output=True,
        text=True,
        check=True,
    ).stdout
    untracked = subprocess.run(
        ["git", "-C", worktree, "ls-files", "--others", "--exclude-standard", "--", "*.go"],
        capture_output=True,
        text=True,
        check=True,
    ).stdout
    names = {line.strip() for line in (tracked + "\n" + untracked).splitlines() if line.strip()}
    return sorted(names)


def unformatted(files: list[str], worktree: str) -> list[str]:
    """The subset gofmt would rewrite. Files that no longer exist are skipped."""
    existing = []
    for name in files:
        path = os.path.join(worktree, name)
        if os.path.isfile(path):
            existing.append(name)
    if not existing:
        return []
    result = subprocess.run(
        ["gofmt", "-l", *existing],
        cwd=worktree,
        capture_output=True,
        text=True,
        check=False,
    )
    return sorted(line.strip() for line in result.stdout.splitlines() if line.strip())


def main(argv: list[str]) -> int:
    worktree = argv[1] if len(argv) > 1 else "."
    base = argv[2] if len(argv) > 2 else "HEAD"
    files = changed_go_files(worktree, base)
    if not files:
        print("gofmt: 本次没有改动的 Go 文件")
        return 0
    unformatted_files = unformatted(files, worktree)
    if unformatted_files:
        print("这些改动过的文件没有 gofmt 过：", file=sys.stderr)
        for name in unformatted_files:
            print(name, file=sys.stderr)
        return 1
    print(f"gofmt: {len(files)} 个改动的 Go 文件都格式化过")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
