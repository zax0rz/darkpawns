#!/usr/bin/env python3
"""Fail gosec when the scanner reports findings or Go package-load errors."""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path
from typing import Any


def validation_errors(report: Any, scanner_exit: int) -> list[str]:
    if not isinstance(report, dict):
        return ["gosec report root must be a JSON object"]

    failures: list[str] = []
    if "Golang errors" not in report:
        failures.append("gosec report 'Golang errors' is required")
    load_errors = report.get("Golang errors", {})
    if not isinstance(load_errors, dict):
        failures.append("gosec report 'Golang errors' must be an object")
    elif load_errors:
        failures.append(f"gosec could not load or type-check {len(load_errors)} package file(s)")
        for filename, errors in list(load_errors.items())[:10]:
            detail = "package load/type-check error"
            if isinstance(errors, list) and errors and isinstance(errors[0], dict):
                detail = str(errors[0].get("error", detail))
            detail = " ".join(detail.split())
            if len(detail) > 180:
                detail = detail[:177] + "..."
            failures.append(f"{filename}: {detail}")
        if len(load_errors) > 10:
            failures.append(f"and {len(load_errors) - 10} more package file(s) with load/type-check errors")

    if "Issues" not in report:
        failures.append("gosec report 'Issues' is required")
    issues = report.get("Issues", [])
    if not isinstance(issues, list):
        failures.append("gosec report 'Issues' must be an array")
    elif issues:
        failures.append(f"gosec reported {len(issues)} finding(s)")
        for issue in issues:
            if isinstance(issue, dict):
                failures.append(
                    f"{issue.get('file', '<unknown>')}:{issue.get('line', '?')} "
                    f"{issue.get('rule_id', '<unknown>')}: {issue.get('details', '')}"
                )

    if scanner_exit != 0:
        failures.append(f"gosec exited with status {scanner_exit}")
    return failures


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--report", required=True, type=Path)
    parser.add_argument("--exit-code", required=True, type=int)
    args = parser.parse_args()

    try:
        report = json.loads(args.report.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as err:
        print(f"cannot read valid gosec JSON report: {err}", file=sys.stderr)
        return 1

    failures = validation_errors(report, args.exit_code)
    if failures:
        for failure in failures:
            print(f"gosec gate: {failure}", file=sys.stderr)
        return 1
    print("gosec gate: clean report; no package-load or type-check errors")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
