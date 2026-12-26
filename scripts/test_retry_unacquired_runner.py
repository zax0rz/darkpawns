import os
import unittest
from unittest import mock

import retry_unacquired_runner as retry

REPO = 'zax0rz/darkpawns'
NO_RUNNER = 'The job was not acquired by Runner of type hosted even after multiple attempts'


def job(name, conclusion='success', steps=3, runner='GitHub Actions 1', number=1):
    return {'id': number, 'name': name, 'conclusion': conclusion, 'steps': [{}] * steps, 'runner_name': runner}


def mac(number=7, prefix=''):
    return job(prefix + 'native (macos-latest)', 'cancelled', 0, '', number)


class FakeGitHub:
    """One run whose attempts end as scripted; each entry is (conclusion, jobs)."""

    def __init__(self, attempts, path='.github/workflows/portable.yml', notes=NO_RUNNER, tip='sha'):
        self.attempts, self.path, self.notes, self.tip = attempts, path, notes, tip
        self.attempt, self.reruns, self.waits = 1, 0, []

    def api(self, path):
        if path.endswith('/annotations'):
            return [{'message': self.notes}]
        if '/branches/' in path:
            if self.tip is None:
                raise RuntimeError('gh api: Not Found (HTTP 404)')
            return {'commit': {'sha': self.tip}}
        if '/jobs?' in path:
            assert f'/attempts/{self.attempt}/' in path, path
            return {'jobs': self.attempts[self.attempt - 1][1]}
        return {'run_attempt': self.attempt, 'status': 'completed', 'path': self.path, 'head_sha': 'sha',
                'conclusion': self.attempts[self.attempt - 1][0], 'head_branch': 'topic',
                'head_repository': {'full_name': REPO}}

    def run(self, command, check):
        assert command == ['gh', 'run', 'rerun', '5', '--repo', REPO, '--failed'], command
        self.reruns += 1
        self.attempt += 1

    def play(self, attempt='1'):
        env = {'GITHUB_REPOSITORY': REPO, 'RUN_ID': '5', 'RUN_ATTEMPT': attempt}
        with mock.patch.dict(os.environ, env), mock.patch.object(retry, 'api', self.api), \
                mock.patch.object(retry.subprocess, 'run', self.run), mock.patch('builtins.print'):
            retry.main(sleep=self.waits.append)
        return self.reruns


OUTAGE = ('failure', [job('plan'), job('native (windows-latest)'), mac(), job('portable-ok', 'failure')])
PASSED = ('success', [job('native (macos-latest)')])


class RetryTest(unittest.TestCase):
    def test_missing_runner_is_retried_until_it_passes(self):
        github = FakeGitHub([OUTAGE, OUTAGE, PASSED])
        self.assertEqual(github.play(), 2)
        self.assertEqual(github.waits, [600, 1200])

    def test_it_gives_up_after_the_last_attempt(self):
        self.assertEqual(FakeGitHub([OUTAGE] * 9).play(), retry.MAX_ATTEMPTS - 1)

    def test_a_release_is_retried_even_when_main_has_moved(self):
        jobs = [job('native / native (ubuntu-latest)'), mac(prefix='native / '),
                job('native / portable-ok', 'failure'), job('publish', 'skipped', 0, None)]
        self.assertEqual(FakeGitHub([('failure', jobs), PASSED], path=retry.RELEASE, tip='newer').play(), 1)

    def test_a_real_failure_is_never_retried(self):
        for name in ('native (windows-latest)', 'publish'):
            with self.subTest(name=name):
                jobs = [*OUTAGE[1], job(name, 'failure')]
                self.assertEqual(FakeGitHub([('failure', jobs)]).play(), 0)

    def test_a_real_failure_on_the_retry_stops_it(self):
        failed = ('failure', [job('native (macos-latest)', 'failure'), job('portable-ok', 'failure')])
        self.assertEqual(FakeGitHub([OUTAGE, failed]).play(), 1)

    def test_a_job_a_person_cancelled_is_left_alone(self):
        self.assertEqual(FakeGitHub([OUTAGE], notes='The run was canceled by @someone.').play(), 0)
        started = job('native (macos-latest)', 'cancelled')
        self.assertEqual(FakeGitHub([('cancelled', [started])]).play(), 0)

    def test_a_replaced_or_deleted_branch_is_left_alone(self):
        self.assertEqual(FakeGitHub([OUTAGE], tip='newer').play(), 0)
        self.assertEqual(FakeGitHub([OUTAGE], tip=None).play(), 0)

    def test_an_attempt_someone_already_reran_is_left_alone(self):
        github = FakeGitHub([OUTAGE, OUTAGE])
        github.attempt = 2
        self.assertEqual(github.play('1'), 0)

    def test_someone_rerunning_during_the_wait_wins(self):
        github = FakeGitHub([OUTAGE, OUTAGE])
        github.waits = mock.Mock()
        github.waits.append = lambda _: setattr(github, 'attempt', 2)
        self.assertEqual(github.play(), 0)


if __name__ == '__main__':
    unittest.main()
