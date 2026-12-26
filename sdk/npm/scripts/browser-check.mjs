import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { fixture, catalog } from '../tests/fixture.mjs';
import { findChromium, withCdpBrowser } from './shared/cdp-browser.mjs';

const root = fileURLToPath(new URL('..', import.meta.url));

/** Run the distributed ESM in an actual browser, including a DOM-free worker. */
export async function checkBrowser(directory = root) {
  const executable = findChromium('NEXUSMETA_TEST_BROWSER');
  const sample = fixture([['catalogs/fabric.json', catalog('partial')]]);
  const checks = `
    const { open_snapshot } = await import('/dist/index.js');
    const snapshot = await open_snapshot({base_url:location.origin});
    if (snapshot.snapshot_id !== '${sample.id}') throw Error('snapshot digest');
    const catalog = await snapshot.get_catalog('fabric');
    if (catalog.check_pair('1.20.1','0.16') !== 'supported') throw Error('pair');
    if (catalog.check_pair('1.21','0.16') !== 'unknown') throw Error('cross pair');
    if (typeof process !== 'undefined' || typeof Buffer !== 'undefined') throw Error('unexpected Node globals');
  `;
  const server = createServer(async (request, response) => {
    try {
      const pathname = new URL(request.url, 'http://127.0.0.1').pathname;
      if (pathname === '/') {
        response.setHeader('Content-Type', 'text/html; charset=utf-8');
        response.end(`<html><body>pending<script type="module">
          try {
            ${checks}
            const worker = new Worker('/worker.js', {type:'module'});
            const result = await new Promise((done, fail) => { worker.onmessage = e => done(e.data); worker.onerror = fail; });
            worker.terminate();
            if (result !== 'ok') throw Error(result);
            document.body.textContent = 'nexusmeta-client-browser-pass';
          } catch (error) { document.body.textContent = 'nexusmeta-client-browser-fail:' + String(error); }
        </script></body></html>`);
      } else if (pathname === '/worker.js') {
        response.setHeader('Content-Type', 'text/javascript; charset=utf-8');
        response.end(`try { ${checks} if(typeof document !== 'undefined') throw Error('worker DOM'); postMessage('ok'); } catch(error) { postMessage(String(error)); }`);
      } else if (pathname === '/v1/index.json') {
        response.setHeader('Content-Type', 'application/json'); response.end(sample.index);
      } else if (pathname === '/v1/snapshots/' + sample.id + '/manifest.json') {
        response.setHeader('Content-Type', 'application/json'); response.end(sample.manifest);
      } else if (pathname === '/v1/snapshots/' + sample.id + '/catalogs/fabric.json') {
        response.setHeader('Content-Type', 'application/json'); response.end(sample.bodies.get('catalogs/fabric.json'));
      } else if (/^\/dist\/(index|protocol|http|validation)\.js$/u.test(pathname)) {
        response.setHeader('Content-Type', 'text/javascript; charset=utf-8');
        response.end(await readFile(join(directory, pathname.slice(1))));
      } else { response.statusCode = 404; response.end(); }
    } catch { response.statusCode = 500; response.end('Asset load failed'); }
  });
  await withCdpBrowser({ executable, profilePrefix: 'nexusmeta-client-browser-', server }, async ({ send, url }) => {
    await send('Page.navigate', { url });
    let result = '';
    for (let attempt = 0; attempt < 100; attempt++) {
      const state = await send('Runtime.evaluate', { expression: 'document.body?.textContent ?? ""', returnByValue: true });
      result = state.result.value;
      if (result === 'nexusmeta-client-browser-pass' || result.startsWith('nexusmeta-client-browser-fail:')) break;
      await new Promise(done => setTimeout(done, 100));
    }
    assert.equal(result, 'nexusmeta-client-browser-pass', result);
    await send('Browser.close');
    console.log('Real browser and module worker ESM consumption: pass');
  });
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) await checkBrowser();