import assert from 'node:assert/strict';
import { test } from 'node:test';
import { chromium } from '@playwright/test';
import { createServer } from 'vite';

async function waitFor(predicate, description) {
  const deadline = Date.now() + 5000;
  while (!predicate()) {
    if (Date.now() >= deadline) throw new Error(`timed out waiting for ${description}`);
    await new Promise(resolve => setTimeout(resolve, 10));
  }
}

test('late session failure does not undo a successful login', async () => {
  const vite = await createServer({
    configFile: 'vite.config.ts',
    logLevel: 'error',
    server: { host: '127.0.0.1', port: 0, strictPort: true },
  });
  await vite.listen();
  const address = vite.httpServer.address();
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage();
    const pendingSessions = [];
    await page.route('**/health', route => route.fulfill({ status: 200, contentType: 'application/json', body: '{"status":"ok"}' }));
    await page.route('**/admin/dashboard**', route => route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        now: new Date().toISOString(),
        online: 0,
        points: [],
        recording: false,
        release: { commit: '', identity: '', observed_at: new Date().toISOString(), version: 'test' },
        started_at: new Date().toISOString(),
        uptime_seconds: 0,
      }),
    }));
    await page.route('**/admin/session', async route => {
      await new Promise(resolve => {
        pendingSessions.push(async () => {
          try {
            await route.fulfill({ status: 401, contentType: 'application/json', body: '{"error":"unauthorized"}' });
          } catch {
            // StrictMode's first request can be cancelled by its effect cleanup.
          } finally {
            resolve();
          }
        });
      });
    });
    await page.route('**/admin/login', route => route.fulfill({
      status: 200,
      contentType: 'application/json',
      headers: { 'Set-Cookie': 'session=test; Path=/; HttpOnly; SameSite=Strict' },
      body: '{"role":"admin","player_name":"Tester"}',
    }));

    await page.goto(`http://127.0.0.1:${address.port}/login`);
    await waitFor(() => pendingSessions.length >= 2, 'StrictMode session checks');
    await page.getByLabel('Character name').fill('Tester');
    await page.getByLabel('Password').fill('correct horse battery staple');
    await page.getByRole('button', { name: 'Sign in' }).click();
    await page.waitForURL('**/admin/');
    await Promise.all(pendingSessions.map(resolve => resolve()));
    await page.waitForTimeout(250);
    assert.equal(new URL(page.url()).pathname, '/admin/');
  } finally {
    await browser.close();
    await vite.close();
  }
});
