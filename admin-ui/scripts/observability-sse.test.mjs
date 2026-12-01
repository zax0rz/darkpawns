import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createServer } from 'vite';

test('observeMudlog processes CRLF-delimited mudlog frames', async () => {
  const vite = await createServer({
    configFile: 'vite.config.ts',
    logLevel: 'error',
    server: { host: '127.0.0.1', port: 0, strictPort: true },
  });
  const originalFetch = globalThis.fetch;
  await vite.listen();
  try {
    const { observeMudlog } = await vite.ssrLoadModule('/src/api/observability.ts');
    globalThis.fetch = async () => new Response(new ReadableStream({
      start(controller) {
        const encoder = new TextEncoder();
        controller.enqueue(encoder.encode('event: mudlog\r'));
        controller.enqueue(encoder.encode('\ndata: {}\r\n\r\n'));
        controller.close();
      },
    }), { status: 200, headers: { 'Content-Type': 'text/event-stream' } });

    let connected = 0;
    let changed = 0;
    await assert.rejects(
      observeMudlog(new AbortController().signal, () => connected++, () => changed++),
      /Mudlog stream disconnected/,
    );
    assert.equal(connected, 1);
    assert.equal(changed, 1);
  } finally {
    globalThis.fetch = originalFetch;
    await vite.close();
  }
});
