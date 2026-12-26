// Synced from scripts/lib/pack-harness.mjs by scripts/sync-package-scripts.mjs. Do not edit copies.
// Shared pack-check harness: real `pnpm pack` tarball → offline frozen consumer install → tsc →
// consumer import → checked cleanup. Each package keeps its own expected file list, consumer
// snippet and extra suites as a thin manifest; this module owns the repeated plumbing.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { cpSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, extname, join, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

/** Reproduce each package's original command runner exactly (pnpm CLI resolution, Windows quoting,
 * error text, buffer size and return shape). variant: 'sdk' | 'shell' | 'cli' | 'node'. */
export function createRunner({ root, variant }) {
  if (variant === 'node') {
    return function run(args, cwd = root) {
      const result = spawnSync(process.execPath, args, { cwd, encoding: 'utf8', windowsHide: true, maxBuffer: 8 * 1024 * 1024 });
      if (result.error) throw result.error;
      assert.equal(result.status, 0, `${args.join(' ')}\n${result.stdout}\n${result.stderr}`);
      return result.stdout;
    };
  }
  return function run(command, args, cwd = root, expectSuccess = true) {
    if (variant === 'cli') {
      if (command === 'pnpm') {
        const cli = process.env.npm_execpath;
        if (!cli || !['.js', '.cjs', '.mjs'].includes(extname(cli))) throw Error('Run using pnpm pack:check');
        command = process.execPath; args = [cli, ...args];
      }
      const result = spawnSync(command, args, { cwd, encoding: 'utf8', windowsHide: true, maxBuffer: 8 * 1024 * 1024 });
      if (result.error) throw result.error;
      assert.equal(result.status, 0, `${command} ${args.join(' ')}\n${result.stdout}\n${result.stderr}`);
      return result.stdout;
    }
    if (command === 'pnpm' && process.env.npm_execpath) {
      const cli = process.env.npm_execpath;
      if (['.js', '.cjs', '.mjs'].includes(extname(cli))) { command = process.execPath; args = [cli, ...args]; }
      else command = cli;
    }
    const windows = process.platform === 'win32' && (variant === 'shell' ? (command === 'pnpm' || /\.(cmd|bat)$/iu.test(command)) : command === 'pnpm');
    // cmd.exe is only needed for the pnpm shim; arguments are controlled paths/options.
    const quote = value => {
      if (/[\r\n"%&|<>^]/u.test(value)) throw new Error(variant === 'shell' ? 'Unsupported shell argument' : 'Unsupported character in SDK test command');
      return `"${value}"`;
    };
    const commandLine = variant === 'shell' ? `${quote(command)} ${args.map(quote).join(' ')}` : `pnpm ${args.map(quote).join(' ')}`;
    const result = spawnSync(windows ? 'cmd.exe' : command, windows ? ['/d', '/s', '/c', commandLine] : args, { cwd, encoding: 'utf8', maxBuffer: 8 * 1024 * 1024, windowsHide: true, windowsVerbatimArguments: windows });
    if (result.error) throw result.error;
    if (variant === 'sdk') {
      if (expectSuccess && result.status !== 0) throw new Error(`SDK check failed (${command} ${args[0]}):\n${result.stdout}\n${result.stderr}`);
      return result;
    }
    assert.equal(result.status, 0, `${command} ${args.join(' ')}\n${result.stdout}\n${result.stderr}`);
    return result.stdout;
  };
}

/** The three gRPC SDKs: build → pack → file-list assertion → offline frozen consumer → tsc →
 * installed RPC suites → missing-protocol rejection. */
export function sdkPackCheck({ root, prefix, tarball: tarballName, expected, consumerName, consumer, suites, fixtures = false, proto }) {
  const manifest = JSON.parse(readFileSync(join(root, 'package.json'), 'utf8'));
  const argumentsList = process.argv.slice(2);
  if (argumentsList.length && !(argumentsList.length === 2 && argumentsList[0] === '--store-dir')) throw new Error('Usage: pack:check [--store-dir PATH]');
  const installArguments = ['install', '--no-frozen-lockfile', '--offline', '--ignore-scripts', ...(argumentsList.length ? argumentsList : [])];
  const temporary = mkdtempSync(join(tmpdir(), prefix));
  const run = createRunner({ root, variant: 'sdk' });
  try {
    run(process.execPath, [join(root, 'scripts/build.mjs')]);
    const tarball = join(temporary, tarballName);
    const output = JSON.parse(run('pnpm', ['--config.ignore-scripts=true', 'pack', '--json', '--out', tarball]).stdout);
    const packed = Array.isArray(output) ? output[0] : output;
    const files = packed.files.map(file => file.path).sort();
    assert.deepEqual(files, expected.sort(), 'Tarball must contain only public runtime, types, protocol and metadata');
    writeFileSync(join(temporary, 'package.json'), JSON.stringify({
      name: consumerName, private: true, type: 'module',
      packageManager: manifest.packageManager, devEngines: manifest.devEngines, engines: manifest.engines,
      dependencies: { [manifest.name]: 'file:./' + tarballName },
      devDependencies: manifest.devDependencies,
    }, null, 2));
    writeFileSync(join(temporary, 'pnpm-workspace.yaml'), 'packages: []\nengineStrict: true\nallowBuilds:\n  protobufjs: true\n');
    writeFileSync(join(temporary, 'pnpm-lock.yaml'), readFileSync(join(root, 'pnpm-lock.yaml')));
    run('pnpm', installArguments, temporary);
    run('pnpm', ['install', '--frozen-lockfile', '--offline', '--ignore-scripts', ...(argumentsList.length ? argumentsList : [])], temporary);
    writeFileSync(join(temporary, 'consumer.ts'), consumer);
    writeFileSync(join(temporary, 'tsconfig.json'), JSON.stringify({ compilerOptions: { target: 'ES2022', module: 'NodeNext', moduleResolution: 'NodeNext', strict: true, skipLibCheck: false, outDir: 'compiled' }, include: ['consumer.ts'] }));
    run('pnpm', ['exec', 'tsc', '-p', 'tsconfig.json'], temporary);
    console.log(run(process.execPath, ['compiled/consumer.js'], temporary).stdout.trim());
    // Run the same authenticated RPC and safety suites against the installed tarball.
    for (const name of suites) {
      const suite = readFileSync(join(root, 'tests', name), 'utf8').replace("import.meta.resolve('../dist/index.js')", `import.meta.resolve('${manifest.name}')`);
      writeFileSync(join(temporary, name), suite);
    }
    if (fixtures) cpSync(join(root, 'tests', 'fixtures'), join(temporary, 'fixtures'), { recursive: true });
    console.log(run(process.execPath, ['--test', ...suites], temporary).stdout.trim());
    // A missing packaged protocol must fail in the consumer process, not fall back to repository sources.
    const entry = run(process.execPath, ['--input-type=module', '-e', `console.log(import.meta.resolve('${manifest.name}'))`], temporary).stdout.trim();
    const packageRoot = dirname(dirname(fileURLToPath(entry)));
    assert.ok(resolve(packageRoot).startsWith(resolve(temporary) + sep), 'Consumer package must be installed inside its own temporary root');
    const protocol = join(packageRoot, 'proto', proto);
    const hiddenProtocol = `${protocol}.missing`;
    renameSync(protocol, hiddenProtocol);
    try {
      const broken = run(process.execPath, ['compiled/consumer.js'], temporary, false);
      assert.notEqual(broken.status, 0, 'Consumer must fail when protocol is omitted');
      assert.match(broken.stderr, /ENOENT|no such file/i);
    } finally { renameSync(hiddenProtocol, protocol); }
    console.log(`pack contents: ${files.join(', ')}`);
    console.log('missing-protocol consumer rejection: pass');
  } finally {
    // Only remove this invocation's checked, uniquely named OS temporary directory.
    const parent = resolve(tmpdir());
    if (dirname(resolve(temporary)) !== parent || !temporary.startsWith(join(parent, prefix))) throw new Error('Invalid SDK check temporary path');
    rmSync(temporary, { recursive: true, force: true });
  }
}

const installSets = {
  'offline': [['install', '--offline', '--ignore-scripts']],
  'offline-frozen': [['install', '--offline', '--ignore-scripts'], ['install', '--offline', '--ignore-scripts', '--frozen-lockfile']],
  'prefer-offline-frozen': [['install', '--prefer-offline', '--ignore-scripts', '--no-frozen-lockfile'], ['install', '--offline', '--ignore-scripts', '--frozen-lockfile']],
};

/** Generic pnpm tarball consumer check. The package supplies file assertions, the consumer manifest
 * and a `verify` hook holding its declarations/runtime/browser suites. */
export async function packConsumer({
  root, prefix, tarball: tarballName, variant,
  build = null, sorted = true, assertFiles, consumerManifest,
  workspace = 'packages: []\n', copyLock = false, install = 'offline-frozen',
  prepare = null, verify, guardMessage = null,
}) {
  const manifest = JSON.parse(readFileSync(join(root, 'package.json'), 'utf8'));
  const temporary = mkdtempSync(join(tmpdir(), prefix));
  const run = createRunner({ root, variant });
  const cli = process.env.npm_execpath;
  try {
    if (build) { if (variant === 'node') run(build.args); else run(build.command, build.args); }
    const tarball = join(temporary, tarballName);
    const packArgs = ['--config.ignore-scripts=true', 'pack', '--json', '--out', tarball];
    const output = JSON.parse(variant === 'node' ? run([cli, ...packArgs]) : run('pnpm', packArgs));
    const packed = Array.isArray(output) ? output[0] : output;
    let files = packed.files.map(file => file.path);
    if (sorted) files = files.sort();
    assertFiles(files, manifest);
    writeFileSync(join(temporary, 'package.json'), JSON.stringify(consumerManifest));
    writeFileSync(join(temporary, 'pnpm-workspace.yaml'), workspace);
    if (copyLock) writeFileSync(join(temporary, 'pnpm-lock.yaml'), readFileSync(join(root, 'pnpm-lock.yaml')));
    if (prepare) await prepare({ temporary, manifest, run, cli });
    if (install === 'store') {
      // pnpm chooses a store per drive on Windows; reuse the package's populated store.
      const storeBase = dirname(run([cli, 'store', 'path', '--silent']).trim());
      run([cli, 'install', '--store-dir', storeBase, '--offline', '--ignore-scripts'], temporary);
      run([cli, 'install', '--store-dir', storeBase, '--offline', '--ignore-scripts', '--frozen-lockfile'], temporary);
    } else {
      for (const args of installSets[install]) {
        if (variant === 'node') run([cli, ...args], temporary);
        else run('pnpm', args, temporary);
      }
    }
    await verify({ temporary, files, manifest, run, cli });
  } finally {
    if (guardMessage && (dirname(resolve(temporary)) !== resolve(tmpdir()) || !temporary.startsWith(join(tmpdir(), prefix)))) throw new Error(guardMessage);
    rmSync(temporary, { recursive: true, force: true });
  }
}