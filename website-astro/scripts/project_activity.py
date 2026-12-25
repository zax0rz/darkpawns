#!/usr/bin/env python3
"""Generate the public project ledger from Git."""

from __future__ import annotations

import json
import re
import subprocess
from collections import Counter
from datetime import UTC, date, datetime, timedelta
from pathlib import Path


SITE = Path(__file__).resolve().parents[1]
ROOT = SITE.parent
OUTPUT = SITE / "src" / "generated" / "project-activity.json"
REPOSITORY = "zax0rz/darkpawns"


def git(*args: str) -> str:
    return subprocess.check_output(
        ["git", *args], cwd=ROOT, text=True, stderr=subprocess.DEVNULL
    ).strip()


def monday(day: date) -> date:
    return day - timedelta(days=day.weekday())


def weekly_activity(today: date) -> list[dict[str, object]]:
    first_week = monday(today) - timedelta(weeks=11)
    dates = git(
        "log",
        "--first-parent",
        f"--since={first_week.isoformat()}",
        "--format=%cs",
        "HEAD",
    ).splitlines()
    counts = Counter(monday(date.fromisoformat(value)) for value in dates if value)
    return [
        {
            "week": (first_week + timedelta(weeks=offset)).isoformat(),
            "commits": counts[first_week + timedelta(weeks=offset)],
        }
        for offset in range(12)
    ]


def local_commits() -> list[dict[str, str]]:
    rows = git(
        "log",
        "--first-parent",
        "-5",
        "--format=%H%x09%cs%x09%s",
        "HEAD",
    ).splitlines()
    return [
        {
            "sha": sha,
            "date": committed,
            "title": title,
            "url": f"https://github.com/{REPOSITORY}/commit/{sha}",
        }
        for sha, committed, title in (row.split("\t", 2) for row in rows)
    ]


def merged_prs() -> list[dict[str, object]]:
    """The five newest pull requests, read from their merge commits.

    Git is always there and always matches the revision being built. The list
    used to come from the GitHub API and fall back to a saved copy without a
    token, which left August's pull requests on the page until December.
    """
    rows = git(
        "log",
        "--first-parent",
        "-5",
        "--grep=^Merge pull request #[0-9]",
        "--format=%cI%x1f%s%x1f%b%x1e",
        "HEAD",
    ).split("\x1e")
    pull_requests: list[dict[str, object]] = []
    for row in rows:
        if not row.strip():
            continue
        merged_at, subject, body = row.strip().split("\x1f", 2)
        match = re.match(r"Merge pull request #(\d+)", subject)
        if not match:
            continue
        number = int(match.group(1))
        # GitHub writes the pull request's title as the merge commit's body.
        lines = body.strip().splitlines()
        pull_requests.append(
            {
                "number": number,
                "title": lines[0] if lines else f"Pull request {number}",
                "url": f"https://github.com/{REPOSITORY}/pull/{number}",
                "mergedAt": merged_at,
            }
        )
    return pull_requests


def main() -> None:
    today = datetime.now(UTC).date()
    revision_time = git("show", "-s", "--format=%cI", "HEAD")
    payload = {
        "generatedAt": revision_time,
        "repository": f"https://github.com/{REPOSITORY}",
        "activitySource": "local Git history, first-parent commits on the build revision",
        "weeks": weekly_activity(today),
        "recentCommits": local_commits(),
        "pullRequests": merged_prs(),
        "pullRequestSource": "merge commits on the build revision",
    }
    OUTPUT.parent.mkdir(parents=True, exist_ok=True)
    OUTPUT.write_text(json.dumps(payload, indent=2) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
