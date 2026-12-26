#!/usr/bin/env python3
"""Rerun a workflow whose only problem was that GitHub had no runner to give.

GitHub cancels a job that no runner picks up within about 15 minutes. That is
not a test failure, and rerunning with growing gaps works (v1.0.2 needed five
attempts). Any real failure is left alone. A rerun can't publish by itself: the
publish job still waits for its approval.

Called by .github/workflows/retry-unacquired-runner.yml with RUN_ID,
RUN_ATTEMPT and GH_TOKEN set.
"""
import json
import os
import subprocess
import sys
import time

MAX_ATTEMPTS = 6
GAP_MINUTES = 10
MARK = 'was not acquired by Runner'
# These only report on the other jobs, so they fail whenever a runner is missing.
REPORTERS = ('portable-ok',)
RELEASE = '.github/workflows/release.yml'


def api(path):
    result = subprocess.run(['gh', 'api', path], capture_output=True, text=True)
    if result.returncode:
        raise RuntimeError(f'gh api {path}: {result.stderr.strip()}')
    return json.loads(result.stdout)


def unacquired(repo, job):
    """A cancelled job that never started may also be one a person cancelled."""
    if job['conclusion'] != 'cancelled' or job['steps'] or job.get('runner_name'):
        return False
    notes = api(f'repos/{repo}/check-runs/{job["id"]}/annotations')
    return any(MARK in (note.get('message') or '') for note in notes)


def decide(repo, run, jobs):
    """Return (rerun, reason)."""
    if run['run_attempt'] >= MAX_ATTEMPTS:
        return False, f'attempt {run["run_attempt"]} was the last automatic one; rerun the failed jobs by hand'
    missing = []
    for job in jobs:
        if job['conclusion'] in ('success', 'skipped', 'neutral'):
            continue
        if job['name'].split(' / ')[-1] in REPORTERS:
            continue
        if not unacquired(repo, job):
            return False, f'{job["name"]} ended with {job["conclusion"]}, which a rerun must not hide'
        missing.append(job['name'])
    if not missing:
        return False, 'no job was missing a runner'
    return True, 'no runner was available for ' + ', '.join(missing)


def superseded(run):
    """A release always matters; anything else only while its branch still points at it."""
    if run['path'].split('@')[0] == RELEASE:
        return False
    head = run.get('head_repository')
    if not head:
        return True
    try:
        branch = api(f'repos/{head["full_name"]}/branches/{run["head_branch"]}')
    except RuntimeError as error:
        if '(HTTP 404)' in str(error):
            return True  # merged or deleted
        raise
    return branch['commit']['sha'] != run['head_sha']


def main(sleep=time.sleep):
    """Follow the run to its end: GitHub may not start this workflow again for a
    rerun that this workflow's own token requested."""
    repo, run_id, attempt = os.environ['GITHUB_REPOSITORY'], os.environ['RUN_ID'], int(os.environ['RUN_ATTEMPT'])
    while True:
        run = api(f'repos/{repo}/actions/runs/{run_id}')
        if run['run_attempt'] != attempt:
            print(f'Not rerunning: attempt {attempt} was already rerun.')
            return 0
        if run['conclusion'] == 'success':
            print(f'Attempt {attempt} passed.')
            return 0
        jobs = api(f'repos/{repo}/actions/runs/{run_id}/attempts/{attempt}/jobs?per_page=100')['jobs']
        rerun, reason = decide(repo, run, jobs)
        if rerun and superseded(run):
            rerun, reason = False, 'a newer commit replaced this one'
        if not rerun:
            print(f'Not rerunning: {reason}.')
            return 0
        minutes = attempt * GAP_MINUTES
        print(f'Attempt {attempt}: {reason}. Rerunning in {minutes} minutes.', flush=True)
        sleep(minutes * 60)
        run = api(f'repos/{repo}/actions/runs/{run_id}')
        if run['run_attempt'] != attempt or superseded(run):
            print('Not rerunning: someone reran or replaced it while this waited.')
            return 0
        subprocess.run(['gh', 'run', 'rerun', run_id, '--repo', repo, '--failed'], check=True)
        attempt += 1
        # The old attempt can still be reported for a moment after the request.
        while (run := api(f'repos/{repo}/actions/runs/{run_id}'))['run_attempt'] < attempt or run['status'] != 'completed':
            sleep(60)


if __name__ == '__main__':
    sys.exit(main())
