// Synced from scripts/lib/cdp-browser.mjs by scripts/sync-package-scripts.mjs. Do not edit copies.
// Minimal raw-CDP browser fixture shared by package browser-check scripts. Each package keeps its
// own asset routes, in-page assertions and result polling; this module owns launch, the DevTools
// handshake, the pending/send WebSocket plumbing and checked cleanup.
import { spawn } from 'node:child_process';
import { existsSync } from 'node:fs';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { basename, dirname, join, resolve } from 'node:path';

const delay = milliseconds => new Promise(done => setTimeout(done, milliseconds));

export const chromiumCandidates = [
  'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
  'C:/Program Files/Microsoft/Edge/Application/msedge.exe',
  'C:/Program Files/Google/Chrome/Application/chrome.exe',
  '/usr/bin/chromium', '/usr/bin/chromium-browser', '/usr/bin/google-chrome',
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
];

export function findChromium(envVar, candidates = chromiumCandidates) {
  const executable = process.env[envVar] ?? candidates.find(existsSync);
  if (!executable) throw new Error(`Set ${envVar} to a Chromium executable`);
  return executable;
}

/** Launch a headless Chromium, connect CDP, run `use({ send, url, port })`, then clean up. */
export async function withCdpBrowser(options, use) {
  const {
    executable, profilePrefix, server,
    startupAttempts = 50, rawSocketError = true, killFallback = false,
    closeAllConnections = false, rmRetries = 5, rmDelay = 200,
  } = options;
  const profile = await mkdtemp(join(tmpdir(), profilePrefix));
  let child, ws;
  const pending = new Map();
  let sequence = 0;
  try {
    await new Promise((done, fail) => { server.once('error', fail); server.listen(0, '127.0.0.1', done); });
    const url = `http://127.0.0.1:${server.address().port}/`;
    child = spawn(executable, ['--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check', '--disable-extensions', '--disable-background-networking', '--no-sandbox', `--user-data-dir=${profile}`, '--remote-debugging-port=0', 'about:blank'], { windowsHide: true, stdio: 'ignore' });
    let launchError;
    child.once('error', error => { launchError = error; });
    let port;
    for (let attempt = 0; attempt < startupAttempts; attempt++) {
      if (launchError) throw launchError;
      if (child.exitCode !== null) throw new Error('Browser exited during startup');
      try { port = Number((await readFile(join(profile, 'DevToolsActivePort'), 'utf8')).split('\n')[0]); } catch {}
      if (port) break;
      await delay(200);
    }
    if (!port) throw new Error('Browser debugging endpoint did not start');
    const tabs = await (await fetch(`http://127.0.0.1:${port}/json/list`, { signal: AbortSignal.timeout(3000) })).json();
    const endpoint = tabs.find(tab => tab.type === 'page')?.webSocketDebuggerUrl;
    if (!endpoint) throw new Error('Browser page target missing');
    ws = new WebSocket(endpoint);
    await new Promise((done, fail) => {
      const timer = setTimeout(() => fail(new Error('Browser socket connection timed out')), 5000);
      ws.addEventListener('open', () => { clearTimeout(timer); done(); }, { once: true });
      ws.addEventListener('error', error => { clearTimeout(timer); fail(rawSocketError ? error : new Error('Browser socket failed')); }, { once: true });
    });
    ws.addEventListener('message', event => {
      const message = JSON.parse(event.data);
      const task = pending.get(message.id);
      if (!task) return;
      pending.delete(message.id); clearTimeout(task.timer);
      message.error ? task.fail(new Error(JSON.stringify(message.error))) : task.done(message.result);
    });
    function send(method, params = {}) {
      const id = ++sequence;
      return new Promise((done, fail) => {
        const timer = setTimeout(() => { pending.delete(id); fail(new Error(`Browser ${method} timed out`)); }, 5000);
        pending.set(id, { done, fail, timer });
        ws.send(JSON.stringify({ id, method, params }));
      });
    }
    return await use({ send, url, port });
  } finally {
    ws?.close();
    for (const task of pending.values()) { clearTimeout(task.timer); task.fail(new Error('Browser closed')); }
    if (child && child.exitCode === null) {
      child.kill();
      if (killFallback) {
        await Promise.race([new Promise(done => child.once('close', done)), delay(2000)]);
        if (child.exitCode === null) {
          if (process.platform === 'win32') {
            const killer = spawn('taskkill', ['/pid', String(child.pid), '/t', '/f'], { windowsHide: true, stdio: 'ignore' });
            await new Promise(done => { killer.once('error', done); killer.once('close', done); });
          } else { child.kill('SIGKILL'); }
        }
      } else {
        await new Promise(done => { child.once('close', done); setTimeout(done, 2000).unref(); });
      }
    }
    if (closeAllConnections) server.closeAllConnections();
    await new Promise(done => server.close(done));
    if (dirname(resolve(profile)) !== resolve(tmpdir()) || !basename(profile).startsWith(profilePrefix)) throw new Error('Unexpected browser profile path');
    await rm(profile, { recursive: true, force: true, maxRetries: rmRetries, retryDelay: rmDelay });
  }
}