import json
import os
import pathlib
import subprocess
import sys
import tempfile
import unittest

SCRIPT = pathlib.Path(__file__).with_name('release_check.py')
MOCK_GH = """#!/usr/bin/env python3
import os, sys
target = ' '.join(sys.argv[1:])
if 'releases/tags' in target:
    answer = os.environ['RELEASE_ANSWER']
    if answer != 'published':
        sys.exit('gh: ' + answer)
elif 'PACKAGES_GITHUB_TOKEN' in target:
    print(os.environ['TOKEN_SAVED'])
else:
    sys.exit('unexpected gh call: ' + target)
"""


class ReleaseCheckTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = pathlib.Path(temporary.name)
        self.repo, self.runs = self.root / 'repo', self.root / 'runs'
        (self.root / 'bin').mkdir()
        (self.root / 'bin/gh').write_text(MOCK_GH)
        (self.root / 'bin/gh').chmod(0o700)
        subprocess.run(['git', 'init', '-q', '--bare', '-b', 'main', str(self.root / 'origin')], check=True)
        subprocess.run(['git', 'init', '-q', '-b', 'main', str(self.repo)], check=True)
        self.git('remote', 'add', 'origin', str(self.root / 'origin'))
        self.parent = self.commit('first')
        notes = self.repo / 'docs/releases/v1.0.3.md'
        notes.parent.mkdir(parents=True)
        notes.write_text('# v1.0.3\n')
        self.tagged = self.commit('second')
        self.git('tag', 'v1.0.3')
        self.git('push', '-q', 'origin', 'main', 'v1.0.3')

    def git(self, *args):
        return subprocess.run(['git', '-c', 'user.name=t', '-c', 'user.email=t@example.invalid', *args],
                              cwd=self.repo, check=True, capture_output=True, text=True).stdout.strip()

    def commit(self, message):
        self.git('add', '.')
        self.git('commit', '-q', '--allow-empty', '-m', message)
        return self.git('rev-parse', 'HEAD')

    def census(self, commit, name='release', **changes):
        run = self.runs / '2026-12-25' / name
        run.mkdir(parents=True)
        files = {
            'admission.json': json.dumps({'release': True, 'selection': 'combined', 'draw_parity': True}),
            'go-head.txt': commit + '\n', 'git-status.txt': '', 'exit-code': '0\n', 'draw-results.tsv': '',
            'combined-verdict': 'CLEAN\n', 'MANIFEST.md': '- Reference oracle: yes\n',
            'summary.txt': 'oracle-draw-parity: full pairs=9 seeds=1 draw_divergent=0\n', **changes}
        for file, contents in files.items():
            if contents is not None:
                (run / file).write_text(contents)

    def check(self, release='Not Found (HTTP 404)', saved='2099-01-01T00:00:00Z'):
        return subprocess.run(
            [sys.executable, str(SCRIPT), 'v1.0.3'], cwd=self.repo, capture_output=True, text=True,
            env={**os.environ, 'PATH': f'{self.root / "bin"}:{os.environ["PATH"]}',
                 'ORACLE_RUNS_ROOT': str(self.runs), 'RELEASE_ANSWER': release, 'TOKEN_SAVED': saved})

    def assert_blocked(self, result, reason):
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn(reason, result.stdout)
        self.assertIn('NOT READY', result.stdout)

    def test_clean_release_census_of_the_tag_is_ready(self):
        self.census(self.tagged)
        result = self.check()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn('READY: v1.0.3', result.stdout)

    def test_census_of_the_parent_commit_does_not_count(self):
        self.census(self.parent)  # how v1.0.1 shipped
        self.assert_blocked(self.check(), 'no census of ' + self.tagged[:9])

    def test_each_missing_guarantee_blocks(self):
        admission = {'release': True, 'selection': 'combined', 'draw_parity': True}
        cases = [
            ({'admission.json': json.dumps({**admission, 'release': False})}, 'not run with --combined --release'),
            ({'admission.json': json.dumps({**admission, 'selection': 'full'})}, 'not run with --combined --release'),
            ({'admission.json': json.dumps({**admission, 'draw_parity': False})}, 'no draw log'),
            ({'draw-results.tsv': None}, 'no draw log'),
            ({'git-status.txt': ' M main.go\n'}, 'the tree was not clean'),
            ({'git-status.txt': None}, 'the tree was not clean'),
            ({'MANIFEST.md': '- Reference oracle: no\n'}, 'not the reference oracle'),
            ({'combined-verdict': 'NOT_CLEAN\n', 'exit-code': '1\n'}, 'verdict NOT_CLEAN'),
            ({'exit-code': None, 'combined-verdict': None}, 'not finished'),
        ]
        for number, (changes, reason) in enumerate(cases):
            with self.subTest(reason=reason, number=number):
                self.runs = self.root / f'runs{number}'
                self.census(self.tagged, **changes)
                self.assert_blocked(self.check(), reason)

    def test_an_earlier_good_census_still_counts(self):
        self.census(self.tagged, 'a-release')
        self.census(self.tagged, 'b-unfinished', **{'exit-code': None})
        self.assertEqual(self.check().returncode, 0)

    def test_draw_differences_are_shown(self):
        self.census(self.tagged, **{'summary.txt': 'oracle-draw-parity: full pairs=9 seeds=1 draw_divergent=2\n'})
        self.assertIn('REVIEW: draws differ', self.check().stdout)

    def test_published_or_unknown_release_blocks(self):
        self.census(self.tagged)
        self.assert_blocked(self.check(release='published'), 'already published')
        self.assert_blocked(self.check(release='Bad Gateway (HTTP 502)'), 'could not ask GitHub')

    def test_tag_that_differs_from_origin_blocks(self):
        self.git('tag', '-f', 'v1.0.3', self.parent)
        self.census(self.parent)
        self.assert_blocked(self.check(), 'origin has v1.0.3 at ' + self.tagged)

    def test_tag_off_main_blocks(self):
        self.git('checkout', '-q', '-b', 'side', self.parent)
        side = self.commit('side')
        self.git('tag', '-f', 'v1.0.3')
        self.git('push', '-q', '-f', 'origin', 'v1.0.3')
        self.census(side)
        self.assert_blocked(self.check(), 'is not on main')

    def test_annotated_tag_resolves_to_its_commit(self):
        self.git('tag', '-f', '-a', '-m', 'release', 'v1.0.3', self.tagged)
        self.git('push', '-q', '-f', 'origin', 'v1.0.3')
        self.census(self.tagged)
        self.assertEqual(self.check().returncode, 0)

    def test_old_token_is_mentioned_without_blocking(self):
        self.census(self.tagged)
        result = self.check(saved='2020-01-01T00:00:00Z')
        self.assertEqual(result.returncode, 0)
        self.assertIn('replace it first', result.stdout)


if __name__ == '__main__':
    unittest.main()
