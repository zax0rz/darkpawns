import assert from 'node:assert/strict';
import { test } from 'node:test';
import { chromium } from '@playwright/test';
import { createServer } from 'vite';

const rawRequests = [
  { endpoint: '/admin/prometheus', module: '/admin/src/api/http.ts', name: 'prometheus' },
  { endpoint: '/admin/mudlog/stream', module: '/admin/src/api/observability.ts', name: 'observeMudlog' },
  { endpoint: '/admin/settings/export', module: '/admin/src/api/http.ts', name: 'settingsExport' },
];

test('raw admin fetches redirect to login on 401', async () => {
  const vite = await createServer({
    configFile: 'vite.config.ts',
    logLevel: 'error',
    server: { host: '127.0.0.1', port: 0, strictPort: true },
  });
  await vite.listen();
  const address = vite.httpServer.address();
  const browser = await chromium.launch({ headless: true });
  try {
    for (const request of rawRequests) {
      const page = await browser.newPage();
      await page.route('**/health', route => route.fulfill({ status: 200, contentType: 'text/plain', body: 'OK' }));
      await page.route('**/admin/session', route => route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: '{"role":"builder","player_name":"Tester"}',
      }));
      await page.route('**/admin/olc/schema/**', route => route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: '{"fields":[]}',
      }));
      await page.route(`**${request.endpoint}`, route => route.fulfill({
        status: 401,
        contentType: 'application/json',
        body: '{"error":"unauthorized"}',
      }));
      await page.goto(`http://127.0.0.1:${address.port}/admin/workshop/help`);
      assert.equal(new URL(page.url()).pathname, '/admin/workshop/help');
      const rawResponse = page.waitForResponse(response => response.url().includes(request.endpoint) && response.status() === 401);
      await page.evaluate(({ modulePath, exportName }) => {
        void import(modulePath).then(module => {
          const args = exportName === 'observeMudlog' ? [new AbortController().signal, () => {}, () => {}] : [];
          return module[exportName](...args);
        }).catch(() => {});
      }, { modulePath: request.module, exportName: request.name });
      await rawResponse;
      await page.waitForURL('**/login', { timeout: 5000 });
      assert.equal(new URL(page.url()).pathname, '/login');
      await page.close();
    }
  } finally {
    await browser.close();
    await vite.close();
  }
});
