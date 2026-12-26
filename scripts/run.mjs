import { spawn } from 'node:child_process';
import { mkdirSync, readFileSync, realpathSync, rmSync, statSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';
import { stopOwnedChild } from './lib/processes.mjs';
import { explicitModuleDownloads } from './lib/modules.mjs';

const cwd = fileURLToPath(new URL('..', import.meta.url));
const binary = join(cwd, 'dist', process.platform === 'win32' ? 'nexusmeta.exe' : 'nexusmeta');
const mode = process.argv[2];
const extra = process.argv.slice(3);
const commands = {
  start: [binary, ['serve', ...extra]],
  dev: ['go', ['run', './cmd/nexusmeta', 'serve', ...extra]],
  sync: [binary, ['sync', ...extra]],
  inspect: [binary, ['inspect', ...extra]],
  resolve: [binary, ['resolve', ...extra]],
  export: [binary, ['export', ...extra]],
  test: ['go', ['test', '-count=1', './...']],
  race: ['go', ['test', '-race', '-count=1', './...']],
  vet: ['go', ['vet', './...']],
};
if (!commands[mode] && mode !== 'build' && mode !== 'deps') throw new Error('Expected build/deps/start/dev/sync/inspect/resolve/export/test/race/vet.');

let child, cancelled;
const handlers = new Map(['SIGINT', 'SIGTERM'].map(signal => [signal, () => {
  cancelled = signal;
  if (child) stopOwnedChild(child, signal);
}]));
for (const [signal, handler] of handlers) process.on(signal, handler);

function checkCancellation() {
  if (cancelled) throw new Error(`Stopped by ${cancelled}.`);
}

function run(command, args, capture = false) {
  checkCancellation();
  return new Promise((resolve, reject) => {
    const owned = spawn(command, args, { cwd, stdio: capture ? ['inherit', 'pipe', 'inherit'] : 'inherit', env: process.env, windowsHide: true, detached: process.platform !== 'win32' });
    child = owned;
    let output = '';
    if (capture) owned.stdout.on('data', value => { output += value; });
    owned.once('error', error => {
      reject(new Error(command === 'go' ? `Cannot run Go from PATH: ${error.message}` : `Run pnpm build before pnpm start: ${error.message}`));
    });
    owned.once('close', (code, signal) => {
      if (child === owned) child = undefined;
      if (cancelled) { reject(new Error(`Stopped by ${cancelled}.`)); return; }
      if (code !== 0) {
        const error = new Error(`${command} ${args.join(' ')} failed (${signal ?? code}).`);
        error.exitCode = code ?? 1;
        reject(error);
      } else resolve(output.trim());
    });
  });
}

async function prepareModules() {
  const modulePath = join(cwd, 'go.mod');
  const manifest = readFileSync(modulePath, 'utf8');
  console.log('[nexusmeta] Checking Go toolchain and module.');
  const version = await run('go', ['version'], true);
  const selectedModule = await run('go', ['env', 'GOMOD'], true);
  if (realpathSync(selectedModule) !== realpathSync(modulePath)) throw new Error('Go did not select this application go.mod.');
  // -json is a read-only operation: let Go parse its own manifest rather than
  // maintaining a second go.mod parser. Explicit versions also make Go save
  // module archive checksums when go.sum is absent; an argument-free download
  // can save only /go.mod checksums, which is insufficient for readonly build.
  const module = JSON.parse(await run('go', ['mod', 'edit', '-json'], true));
  const required = module.Go?.match(/^(\d+)\.(\d+)(?:\.(\d+))?$/);
  if (!required) throw new Error('go.mod must declare its required Go version.');
  const actual = version.match(/\bgo(\d+)\.(\d+)(?:\.(\d+))?\b/);
  if (!actual) throw new Error(`Unrecognized Go version: ${version}`);
  for (let index = 1; index <= 3; index++) {
    const delta = Number(actual[index] ?? 0) - Number(required[index] ?? 0);
    if (delta < 0) throw new Error(`Go >=${module.Go} is required; found ${version}.`);
    if (delta > 0) break;
  }
  const dependencies = explicitModuleDownloads(module, cwd);
  console.log('[nexusmeta] go mod download (reusing cached modules; updating go.sum if needed).');
  if (dependencies.length > 0) await run('go', ['mod', 'download', ...dependencies]);
  checkCancellation();
  if (readFileSync(modulePath, 'utf8') !== manifest) throw new Error('go mod download changed go.mod; review the manifest before building.');
  console.log('[nexusmeta] go mod verify');
  await run('go', ['mod', 'verify']);
}

try {
  if (mode === 'build') rmSync(binary, { force: true });
  if (mode === 'build' || mode === 'deps') {
    await prepareModules();
    checkCancellation();
    if (mode === 'build') {
      mkdirSync(join(cwd, 'dist'), { recursive: true });
      console.log('[nexusmeta] go build -mod=readonly -trimpath');
      await run('go', ['build', '-mod=readonly', '-trimpath', '-o', binary, './cmd/nexusmeta']);
      const output = statSync(binary, { throwIfNoEntry: false });
      if (!output?.isFile() || output.size === 0) throw new Error('Go exited successfully without producing the target binary.');
    }
  } else await run(...commands[mode]);
} catch (error) {
  if (mode === 'build') rmSync(binary, { force: true });
  console.error(`[nexusmeta] ${error.message}`);
  process.exitCode = cancelled ? (cancelled === 'SIGINT' ? 130 : 143) : (error.exitCode ?? 1);
} finally {
  for (const [signal, handler] of handlers) process.off(signal, handler);
}
