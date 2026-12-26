#!/usr/bin/env python3
"""Refuse to start publishing with a package token that can't finish the job.

Run by the publish job before anything is built or signed. GitHub returns a
classic token's scopes and expiry in response headers, so this needs no write.
The token comes from PACKAGES_GITHUB_TOKEN and is never printed.
"""
import datetime
import os
import sys
import time
import urllib.error
import urllib.request

NEEDED = ('public_repo', 'write:packages')
IMPLIED = {'public_repo': 'repo'}  # the wider scope that includes it
WARN_DAYS = 21
RENEW = 'See "Package-manager channels" in docs/publishing-releases.md to replace it.'


def ask(url, token, attempts=4, wait=5):
    """Return (status, headers). Only an outage is retried, never a refusal."""
    request = urllib.request.Request(url, headers={
        'Authorization': f'Bearer {token}', 'User-Agent': 'darkpawns-release'})
    for attempt in range(1, attempts + 1):
        try:
            with urllib.request.urlopen(request, timeout=20) as reply:
                return reply.status, reply.headers
        except urllib.error.HTTPError as error:
            if error.code < 500 or attempt == attempts:
                return error.code, error.headers
        except OSError:
            if attempt == attempts:
                return 0, {}
        time.sleep(wait * attempt)


def judge(status, headers, now):
    """Return (problem, warning, detail); a problem stops the release."""
    if status == 401:
        return f'PACKAGES_GITHUB_TOKEN has expired or was revoked. {RENEW}', '', ''
    if status != 200:
        return f'GitHub could not check PACKAGES_GITHUB_TOKEN (HTTP {status}).', '', ''
    scopes = {scope.strip() for scope in headers.get('X-OAuth-Scopes', '').split(',')}
    missing = [scope for scope in NEEDED if scope not in scopes and IMPLIED.get(scope) not in scopes]
    if missing:
        return f'PACKAGES_GITHUB_TOKEN lacks the scope {" and ".join(missing)}. {RENEW}', '', ''
    expires = headers.get('github-authentication-token-expiration', '')
    if not expires:
        return '', '', 'PACKAGES_GITHUB_TOKEN works and has no expiry date.'
    # GitHub sends "2027-01-27 01:00:00 UTC" or "... -0500".
    try:
        end = datetime.datetime.strptime(expires.replace('UTC', '+0000'), '%Y-%m-%d %H:%M:%S %z')
    except ValueError:  # the token works; an unreadable date must not stop a release
        return '', f'PACKAGES_GITHUB_TOKEN works, but its expiry date was not understood: {expires}', ''
    days = (end - now).days
    detail = f'PACKAGES_GITHUB_TOKEN works and expires {expires[:10]} ({days} days).'
    return '', f'{detail} {RENEW}' if days < WARN_DAYS else '', detail


def main():
    token = os.environ.get('PACKAGES_GITHUB_TOKEN', '')
    if not token:
        print('::error::PACKAGES_GITHUB_TOKEN is not set.')
        return 1
    status, headers = ask(os.environ.get('GITHUB_API_URL', 'https://api.github.com') + '/user', token)
    problem, warning, detail = judge(status, headers, datetime.datetime.now(datetime.timezone.utc))
    if problem:
        print(f'::error::{problem}')
        return 1
    print(f'::warning::{warning}' if warning else detail)
    return 0


if __name__ == '__main__':
    sys.exit(main())
