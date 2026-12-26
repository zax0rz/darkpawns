import datetime
import http.server
import os
import pathlib
import subprocess
import sys
import threading
import unittest

from check_package_token import judge

SCRIPT = pathlib.Path(__file__).with_name('check_package_token.py')
NOW = datetime.datetime(2027, 1, 1, tzinfo=datetime.timezone.utc)
GOOD = {'X-OAuth-Scopes': 'public_repo, write:packages',
        'github-authentication-token-expiration': '2027-03-27 01:00:00 UTC'}


class JudgeTest(unittest.TestCase):
    def test_working_token_passes_quietly(self):
        problem, warning, detail = judge(200, GOOD, NOW)
        self.assertEqual((problem, warning), ('', ''))
        self.assertIn('expires 2027-03-27 (85 days)', detail)

    def test_token_near_its_end_warns_but_passes(self):
        for stamp in ('2027-01-10 01:00:00 UTC', '2027-01-09 20:00:00 -0500'):
            problem, warning, _ = judge(200, {**GOOD, 'github-authentication-token-expiration': stamp}, NOW)
            self.assertEqual(problem, '')
            self.assertIn('(9 days)', warning)

    def test_unreadable_expiry_warns_but_passes(self):
        problem, warning, _ = judge(200, {**GOOD, 'github-authentication-token-expiration': 'soon'}, NOW)
        self.assertEqual(problem, '')
        self.assertIn('soon', warning)

    def test_expired_token_stops(self):
        self.assertIn('expired', judge(401, {}, NOW)[0])

    def test_missing_scope_stops_and_is_named(self):
        self.assertIn('scope write:packages', judge(200, {**GOOD, 'X-OAuth-Scopes': 'public_repo'}, NOW)[0])
        # A fine-grained token sends no scopes header at all.
        self.assertIn('public_repo and write:packages', judge(200, {}, NOW)[0])

    def test_repo_scope_includes_public_repo(self):
        self.assertEqual(judge(200, {**GOOD, 'X-OAuth-Scopes': 'repo, write:packages'}, NOW)[0], '')

    def test_an_outage_is_not_called_an_expired_token(self):
        problem = judge(502, {}, NOW)[0]
        self.assertIn('HTTP 502', problem)
        self.assertNotIn('expired', problem)


class CommandTest(unittest.TestCase):
    def run_against(self, status):
        seen = []

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                seen.append((self.path, self.headers['Authorization']))
                self.send_response(status)
                for name, value in GOOD.items():
                    self.send_header(name, value.replace('2027', '2099'))
                self.end_headers()

            def log_message(self, *_):
                pass

        server = http.server.HTTPServer(('127.0.0.1', 0), Handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            result = subprocess.run(
                [sys.executable, str(SCRIPT)], capture_output=True, text=True,
                env={**os.environ, 'PACKAGES_GITHUB_TOKEN': 'not-a-real-token',
                     'GITHUB_API_URL': f'http://127.0.0.1:{server.server_port}'})
        finally:
            server.shutdown()
            server.server_close()
        self.assertEqual(seen, [('/user', 'Bearer not-a-real-token')])
        self.assertNotIn('not-a-real-token', result.stdout + result.stderr)
        return result

    def test_exit_status_follows_the_answer(self):
        self.assertEqual(self.run_against(200).returncode, 0)
        self.assertEqual(self.run_against(401).returncode, 1)

    def test_unset_token_stops(self):
        env = {k: v for k, v in os.environ.items() if k != 'PACKAGES_GITHUB_TOKEN'}
        self.assertEqual(subprocess.run([sys.executable, str(SCRIPT)], env=env, capture_output=True).returncode, 1)


if __name__ == '__main__':
    unittest.main()
