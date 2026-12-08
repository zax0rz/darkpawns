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
import sys

args = sys.argv[1:]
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
elif args[:2] == ["pr", "list"]:
    print("https://example.invalid/existing-pr")
else:
    raise SystemExit(f"unexpected gh call: {args}")
"""


class PublishPackageChannelsTest(unittest.TestCase):
    def test_only_brew_and_scoop_use_release_identity(self):
        artifacts = {
            "homebrew/Formula/darkpawns.rb": "brew artifact",
            "scoop/darkpawns.json": "scoop artifact",
            "winget/manifests/test.yaml": "winget artifact",
        }
        identity = {"name": "darkpawns-release", "email": "release@darkpawns.org"}
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            mock = root / "gh"
            mock.write_text(MOCK_GH)
            mock.chmod(0o700)
            for name, contents in artifacts.items():
                artifact = root / "dist" / name
                artifact.parent.mkdir(parents=True)
                artifact.write_text(contents)
            log = root / "requests.jsonl"
            result = subprocess.run(
                ["bash", str(SCRIPT)],
                cwd=root,
                env={
                    "PATH": f"{tmp}:{os.environ['PATH']}",
                    "RELEASE_TAG": "v1.2.3",
                    "REQUEST_LOG": str(log),
                },
                check=True,
                text=True,
                capture_output=True,
            )
            self.assertIn("winget pull request already open", result.stdout)
            requests = [json.loads(line) for line in log.read_text().splitlines()]

        def payload(artifact, **extra):
            return {
                "message": "darkpawns 1.2.3",
                "content": base64.b64encode(artifacts[artifact].encode()).decode(),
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
