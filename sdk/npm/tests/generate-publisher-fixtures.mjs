// Development-only: capture actual Go publisher bytes; consumers need no Go.
import { execFileSync } from 'node:child_process';
import { mkdtemp, mkdir, readFile, writeFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, join, relative, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const app = fileURLToPath(new URL('../../../', import.meta.url));
const destination = fileURLToPath(new URL('./fixtures/publisher/', import.meta.url));
const temporary = await mkdtemp(join(tmpdir(), 'nexusmeta-wire-fixture-'));
try {
  const input = join(temporary, 'fabric.mod.json');
  const output = join(temporary, 'public');
  await writeFile(input, '{"schemaVersion":1,"id":"client_fixture","version":"1.0.0","name":"Client Fixture"}');
  execFileSync('go', ['test', '-count=1', '-run', '^TestExportClientContractFixture$', './internal/repository'], {
    cwd: app, stdio: 'inherit', windowsHide: true,
    env: { ...process.env, NEXUSMETA_CLIENT_FIXTURE_INPUT: input, NEXUSMETA_CLIENT_FIXTURE_OUT: output },
  });
  const index_bytes = await readFile(join(output, 'v1/index.json'));
  const index = JSON.parse(index_bytes);
  const manifest_path = index.manifestUrl.slice(1);
  const manifest_bytes = await readFile(join(output, manifest_path));
  const manifest = JSON.parse(manifest_bytes);
  const prefix = dirname(manifest_path);
  for (const [path, bytes] of [
    ['index.json', index_bytes], ['manifest.json', manifest_bytes],
    ...await Promise.all(manifest.files.map(async (file, ordinal) => [`file-${ordinal}.json`, await readFile(join(output, prefix, file.path))])),
  ]) {
    const target = resolve(destination, path);
    if (relative(destination, target).startsWith('..')) throw Error('Unexpected fixture path');
    await mkdir(dirname(target), { recursive: true });
    await writeFile(target, bytes);
  }
} finally {
  if (dirname(resolve(temporary)) !== resolve(tmpdir()) || !temporary.startsWith(join(tmpdir(), 'nexusmeta-wire-fixture-'))) throw Error('Unexpected temporary path');
  await rm(temporary, { recursive: true, force: true });
}
