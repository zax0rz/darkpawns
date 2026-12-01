import assert from 'node:assert/strict';
import { test } from 'node:test';
import { chromium } from '@playwright/test';
import { createServer } from 'vite';

test('a save response preserves edits made while the request is pending', async () => {
  const vite = await createServer({
    configFile: 'vite.config.ts',
    logLevel: 'error',
    server: { host: '127.0.0.1', port: 0, strictPort: true },
  });
  await vite.listen();
  const address = vite.httpServer.address();
  const browser = await chromium.launch({ headless: true });
  let finishSave;
  const saveGate = new Promise(resolve => { finishSave = resolve; });
  let saveStarted;
  const saveStartedGate = new Promise(resolve => { saveStarted = resolve; });
  let submittedContent = '';
  let storedContent = 'original';
  let storedEtag = '"v1"';
  try {
    const page = await browser.newPage();
    await page.route('**/health', route => route.fulfill({ status: 200, contentType: 'text/plain', body: 'OK' }));
    await page.route('**/admin/session', route => route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: '{"role":"builder","player_name":"Tester"}',
    }));
    await page.route('**/admin/files/tedit/listing**', route => route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        actions: [],
        entries: [{ name: 'motd', path: 'motd', directory: false, allowed: true, max_bytes: 1000 }],
      }),
    }));
    await page.route('**/admin/files/tedit/content**', async route => {
      if (route.request().method() === 'GET') {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          headers: { ETag: storedEtag },
          body: JSON.stringify({ path: 'motd', content: storedContent, etag: storedEtag }),
        });
        return;
      }
      submittedContent = route.request().postDataJSON().content;
      saveStarted();
      await saveGate;
      storedContent = submittedContent;
      storedEtag = '"v2"';
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        headers: { ETag: '"v2"' },
        body: JSON.stringify({ path: 'motd', content: submittedContent, etag: '"v2"' }),
      });
    });

    await page.goto(`http://127.0.0.1:${address.port}/admin/workshop/text?file=motd`);
    const editor = page.locator('[aria-label="motd"]');
    await editor.waitFor();
    await editor.fill('first draft');
    await page.getByRole('button', { name: 'Save' }).click();
    await saveStartedGate;
    assert.equal(submittedContent, 'first draft');
    await editor.click();
    await page.keyboard.press('Control+A');
    await page.keyboard.type('later draft');
    assert.equal(await editor.evaluate(element => element.textContent), 'later draft');
    await page.waitForTimeout(100);
    finishSave();
    await page.getByRole('button', { name: 'Save' }).waitFor();
    await page.waitForTimeout(250);
    assert.equal(await editor.evaluate(element => element.textContent), 'later draft');
  } finally {
    finishSave();
    await browser.close();
    await vite.close();
  }
});
