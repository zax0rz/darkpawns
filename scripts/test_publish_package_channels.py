"""Exercise package publisher request bodies with a local fake gh."""

import base64
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("publish-package-channels.sh").resolve()
MOCK_GH = """#!/usr/bin/env python3
import json
import os
import subprocess
import sys

args = sys.argv[1:]
world = json.loads(os.environ["GH_WORLD"])


def option(name):
    return args[args.index(name) + 1] if name in args else None


if args[:3] == ["api", "-X", "PUT"]:
    assert args[4:] == ["--input", "-"]
    with open(os.environ["REQUEST_LOG"], "a") as f:
        print(json.dumps([args[3], json.load(sys.stdin)]), file=f)
elif args == ["api", "repos/darkpawns/homebrew-packages/contents/Formula/darkpawns.rb", "--jq", ".sha"]:
    print("brew-old-sha")
elif args == ["api", "repos/darkpawns/scoop-packages/contents/darkpawns.json", "--jq", ".sha"]:
    sys.exit(1)
elif args == ["api", "repos/darkpawns/winget-pkgs", "--jq", ".default_branch"]:
    print("master")
elif args == ["api", "repos/darkpawns/winget-pkgs/git/ref/heads/v1.2.3"]:
    pass
elif args == ["api", "repos/darkpawns/winget-pkgs/contents/manifests/test.yaml?ref=v1.2.3", "--jq", ".sha"]:
    print("winget-old-sha")
elif args == ["api", "--silent", "repos/microsoft/winget-pkgs/contents/manifests/d/DarkPawns/DarkPawns?ref=master"]:
    if world["package_lookup"] != "found":
        sys.exit("gh: " + world["package_lookup"])
elif args[:2] == ["pr", "list"]:
    assert option("--repo") == "microsoft/winget-pkgs" and option("--state") == "open"
    if world["pr_list_error"]:
        sys.exit("gh: " + world["pr_list_error"])
    prs = world["open_prs"]
    # Like gh: --head compares the branch name only, whoever owns the branch.
    if option("--head"):
        prs = [pr for pr in prs if pr["headRefName"] == option("--head")]
    else:
        assert option("--search") == '"DarkPawns.DarkPawns" in:title'
    fields = option("--json").split(",")
    rows = json.dumps([{field: pr[field] for field in fields} for pr in prs])
    subprocess.run(["jq", "-r", option("--jq")], input=rows, text=True, check=True)
elif args[:2] == ["pr", "create"]:
    with open(os.environ["CREATE_LOG"], "a") as f:
        print(json.dumps(args[2:]), file=f)
    print("https://example.invalid/new-pr")
else:
    raise SystemExit(f"unexpected gh call: {args}")
"""


ARTIFACTS = {
    "homebrew/Formula/darkpawns.rb": "brew artifact",
    "scoop/darkpawns.json": "scoop artifact",
    "winget/manifests/test.yaml": "winget artifact",
}
CHANNELS = [
    "repos/darkpawns/homebrew-packages/contents/Formula/darkpawns.rb",
    "repos/darkpawns/scoop-packages/contents/darkpawns.json",
    "repos/darkpawns/winget-pkgs/contents/manifests/test.yaml",
]
NOT_FOUND = "Not Found (HTTP 404)"


def open_pr(branch, owner="darkpawns"):
    return {
        "url": f"https://example.invalid/{owner}/{branch}",
        "headRefName": branch,
        "headRepositoryOwner": {"login": owner},
    }


class PublishPackageChannelsTest(unittest.TestCase):
    def publish(self, open_prs=(), package_lookup=NOT_FOUND, pr_list_error=""):
        """Publish v1.2.3 against a fake GitHub in the given state."""
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            mock = root / "gh"
            mock.write_text(MOCK_GH)
            mock.chmod(0o700)
            for name, contents in ARTIFACTS.items():
                artifact = root / "dist" / name
                artifact.parent.mkdir(parents=True)
                artifact.write_text(contents)
            logs = {name: root / name for name in ("requests", "creates", "summary")}
            for log in logs.values():
                log.touch()
            result = subprocess.run(
                ["bash", str(SCRIPT)],
                cwd=root,
                env={
                    "PATH": f"{tmp}:{os.environ['PATH']}",
                    "RELEASE_TAG": "v1.2.3",
                    "REQUEST_LOG": str(logs["requests"]),
                    "CREATE_LOG": str(logs["creates"]),
                    "GITHUB_STEP_SUMMARY": str(logs["summary"]),
                    "GH_WORLD": json.dumps({
                        "open_prs": list(open_prs),
                        "package_lookup": package_lookup,
                        "pr_list_error": pr_list_error,
                    }),
                },
                text=True,
                capture_output=True,
            )
            result.requests = [json.loads(line) for line in logs["requests"].read_text().splitlines()]
            result.creates = [json.loads(line) for line in logs["creates"].read_text().splitlines()]
            result.summary = logs["summary"].read_text()
        # Whatever happens to the pull request, every channel is pushed first.
        self.assertEqual([path for path, _ in result.requests], CHANNELS, result.stderr)
        return result

    def assert_created(self, result, title):
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(result.creates), 1, result.stdout)
        args = result.creates[0]
        self.assertEqual(args[:8], [
            "--repo", "microsoft/winget-pkgs",
            "--base", "master",
            "--head", "darkpawns:v1.2.3",
            "--title", title,
        ])
        self.assertNotIn("::warning", result.stdout)
        return args[args.index("--body") + 1]

    def test_no_open_pull_request_submits_a_new_package(self):
        body = self.assert_created(
            self.publish(), "New Package: DarkPawns.DarkPawns version 1.2.3")
        self.assertIn("first submission", body)

    def test_accepted_package_is_submitted_as_an_update(self):
        body = self.assert_created(
            self.publish(package_lookup="found"),
            "Update: DarkPawns.DarkPawns version 1.2.3")
        self.assertNotIn("first submission", body)

    def test_open_pull_request_for_this_tag_is_reused(self):
        result = self.publish([open_pr("v1.2.2"), open_pr("v1.2.3")])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.creates, [])
        self.assertIn(
            "winget pull request already open: https://example.invalid/darkpawns/v1.2.3",
            result.stdout)
        self.assertNotIn("::warning", result.stdout)

    def test_open_pull_request_for_an_older_version_blocks_another(self):
        for package_lookup in (NOT_FOUND, "found"):
            with self.subTest(package_lookup=package_lookup):
                result = self.publish(
                    [open_pr("v1.2.1"), open_pr("v1.2.2")], package_lookup)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(result.creates, [])
                warnings = [line for line in result.stdout.splitlines()
                            if line.startswith("::warning ")]
                self.assertEqual(len(warnings), 1, result.stdout)
                for output in (warnings[0], result.summary):
                    self.assertIn("v1.2.1 https://example.invalid/darkpawns/v1.2.1", output)
                    self.assertIn("v1.2.2 https://example.invalid/darkpawns/v1.2.2", output)

    def test_pull_requests_from_other_forks_do_not_count(self):
        self.assert_created(
            self.publish([open_pr("v1.2.3", "someone"), open_pr("v1.2.2", "someone")]),
            "New Package: DarkPawns.DarkPawns version 1.2.3")

    def test_github_errors_fail_instead_of_guessing(self):
        for state in (
            {"pr_list_error": "Bad Gateway (HTTP 502)"},
            {"package_lookup": "Bad Gateway (HTTP 502)"},
        ):
            with self.subTest(**state):
                result = self.publish(**state)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(result.creates, [])
                self.assertIn("HTTP 502", result.stderr)

    def test_only_brew_and_scoop_use_release_identity(self):
        identity = {"name": "darkpawns-release", "email": "release@darkpawns.org"}
        requests = self.publish([open_pr("v1.2.3")]).requests

        def payload(artifact, **extra):
            return {
                "message": "darkpawns 1.2.3",
                "content": base64.b64encode(ARTIFACTS[artifact].encode()).decode(),
                **extra,
            }

        self.assertEqual(requests, [
            [
                "repos/darkpawns/homebrew-packages/contents/Formula/darkpawns.rb",
                payload(
                    "homebrew/Formula/darkpawns.rb",
                    sha="brew-old-sha",
                    author=identity,
                    committer=identity,
                ),
            ],
            [
                "repos/darkpawns/scoop-packages/contents/darkpawns.json",
                payload("scoop/darkpawns.json", author=identity, committer=identity),
            ],
            [
                "repos/darkpawns/winget-pkgs/contents/manifests/test.yaml",
                payload("winget/manifests/test.yaml", branch="v1.2.3", sha="winget-old-sha"),
            ],
        ])


if __name__ == "__main__":
    unittest.main()
