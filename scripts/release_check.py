#!/usr/bin/env python3
"""Check on this machine that a tag is ready to publish. Changes nothing.

    make release-check TAG=v1.0.3

The publish workflow can't see the census: its evidence stays on the machine
that ran it. v1.0.1 shipped on a census of the commit before its tag, so run
this before starting the workflow. It exits 0 only if every check passes.
"""
import argparse
import datetime
import json
import os
import pathlib
import re
import subprocess
import sys

REPO = 'zax0rz/darkpawns'
CLEAN = ('CLEAN', 'CLEAN_AFTER_RECHECK')
TOKEN_DAYS = 90


def text(path):
    try:
        return path.read_text().strip()
    except OSError:
        return None


def census_faults(run):
    """Say why this run is not a release gate; an empty list means it is one."""
    try:
        admission = json.loads((run / 'admission.json').read_text())
    except (OSError, ValueError):
        return ['no readable admission.json']
    faults = []
    if not (admission.get('release') and admission.get('selection') == 'combined'):
        faults.append('not run with --combined --release')
    if not admission.get('draw_parity') or not (run / 'draw-results.tsv').is_file():
        faults.append('no draw log (--draw-parity)')
    if text(run / 'git-status.txt') != '':
        faults.append('the tree was not clean')
    if 'Reference oracle: yes' not in (text(run / 'MANIFEST.md') or ''):
        faults.append('not the reference oracle')
    if text(run / 'exit-code') is None:
        faults.append('not finished')
    else:
        verdict = text(run / 'combined-verdict')
        if verdict not in CLEAN or text(run / 'exit-code') != '0':
            faults.append(f'verdict {verdict}')
    return faults


def check_census(root, commit):
    runs = [path.parent for path in sorted(root.glob('*/*/go-head.txt')) if text(path) == commit]
    if not runs:
        return False, f'no census of {commit[:9]} under {root}'
    rejected = []
    for run in reversed(runs):
        faults = census_faults(run)
        if not faults:
            draws = [line for line in (text(run / 'summary.txt') or '').splitlines() if 'draw-parity' in line]
            tally = '; '.join(re.findall(r'(?:full|claims) pairs=\d+|draw_divergent=\d+', ' '.join(draws)))
            # A draw difference doesn't change the verdict, so say it out loud (R3).
            review = '; REVIEW: draws differ' if re.search(r'draw_divergent=[1-9]', tally) else ''
            return True, f'{text(run / "combined-verdict")} in {run} ({tally or "no draw tally"}{review})'
        rejected.append(f'{run.name}: {", ".join(faults)}')
    return False, f'no release census of {commit[:9]}. ' + '; '.join(rejected)


def command(*args):
    result = subprocess.run(args, capture_output=True, text=True)
    return result.returncode, result.stdout.strip(), result.stderr.strip()


def check_tag(tag):
    """Return (passed, message, commit)."""
    code, commit, _ = command('git', 'rev-parse', '--verify', '--quiet', f'refs/tags/{tag}^{{commit}}')
    if code:
        return False, f'{tag} does not exist here', ''
    code, listing, error = command('git', 'ls-remote', '--tags', 'origin', tag, f'{tag}^{{}}')
    if code:
        return False, f'could not read tags from origin: {error}', commit
    remote = {name: sha for sha, name in (line.split() for line in listing.splitlines())}
    pushed = remote.get(f'refs/tags/{tag}^{{}}', remote.get(f'refs/tags/{tag}'))
    if pushed != commit:
        return False, f'origin has {tag} at {pushed or "no commit"}, but here it is {commit}', commit
    if command('git', 'fetch', '--quiet', 'origin', 'main')[0]:
        return False, 'could not fetch main from origin', commit
    if command('git', 'merge-base', '--is-ancestor', commit, 'FETCH_HEAD')[0]:
        return False, f'{commit[:9]} is not on main', commit
    return True, f'{tag} is {commit[:9]}, pushed and on main', commit


def check_notes(tag):
    code, notes, _ = command('git', 'show', f'FETCH_HEAD:docs/releases/{tag}.md')
    if code or not notes:
        return False, f'docs/releases/{tag}.md is missing from main'
    return True, f'docs/releases/{tag}.md is on main'


def check_unpublished(tag):
    code, _, error = command('gh', 'api', '--silent', f'repos/{REPO}/releases/tags/{tag}')
    if code == 0:
        return False, f'{tag} is already published'
    if '(HTTP 404)' in error:
        return True, f'{tag} is not published yet'
    return False, f'could not ask GitHub about {tag}: {error}'


def token_note(now):
    """The token's own expiry is unreadable from here, so go by when it was saved."""
    code, saved, _ = command('gh', 'api', f'repos/{REPO}/environments/portable-release/secrets/PACKAGES_GITHUB_TOKEN',
                             '--jq', '.updated_at')
    if code:
        return 'could not see when PACKAGES_GITHUB_TOKEN was saved'
    age = (now - datetime.datetime.fromisoformat(saved.replace('Z', '+00:00'))).days
    if age >= TOKEN_DAYS - 21:
        return (f'PACKAGES_GITHUB_TOKEN was saved {age} days ago and lasts {TOKEN_DAYS}: '
                'replace it first (docs/publishing-releases.md)')
    return ''


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('tag')
    tag = parser.parse_args().tag
    if not re.fullmatch(r'v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)', tag):
        parser.error('the tag must look like v1.0.3')
    root = pathlib.Path(os.environ.get('ORACLE_RUNS_ROOT') or
                        pathlib.Path.home() / 'Archives/darkpawns/oracle-runs')
    passed, message, commit = check_tag(tag)
    results = [('tag', passed, message)]
    results.append(('census', *(check_census(root, commit) if commit else (False, 'needs the tag'))))
    results.append(('notes', *check_notes(tag)))
    results.append(('unpublished', *check_unpublished(tag)))
    for name, ok, message in results:
        print(f'{"ok  " if ok else "FAIL"} {name}: {message}')
    note = token_note(datetime.datetime.now(datetime.timezone.utc))
    if note:
        print(f'note token: {note}')
    if not all(ok for _, ok, _ in results):
        print(f'NOT READY: do not publish {tag}.')
        return 1
    print(f'READY: {tag} can be published once Zach approves.')
    return 0


if __name__ == '__main__':
    sys.exit(main())
