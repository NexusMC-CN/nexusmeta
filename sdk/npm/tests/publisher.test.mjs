import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, writeFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';
import test from 'node:test';
import { open_snapshot } from '../dist/index.js';
import { serve } from './fixture.mjs';
import { publisher_fixture, nullable_wire_usage } from './publisher-fixture.mjs';

test('preserves nullable launch arguments from actual PublishDocuments/export bytes', async t => {
  const published = publisher_fixture();
  const snapshot = await open_snapshot(await serve(t, published));
  const id = snapshot.list_installation_plans()[0];
  const plan = await snapshot.get_installation_plan(id);
  assert.equal(plan.launch.game_arguments, null);
  assert.equal(plan.launch.jvm_arguments, null);
  assert.deepEqual((plan.launch.game_arguments ?? []).map(value => value), []);
  assert.deepEqual(plan, published.plan);
  assert.deepEqual(await snapshot.read_file(`installations/${id}.json`), new Uint8Array(published.bodies.get(`installations/${id}.json`)));
});

test('declarations accept publisher null fields and reject unsafe array consumers', () => {
  const temporary = mkdtempSync(join(tmpdir(), 'nexusmeta-wire-types-'));
  try {
    const source = join(temporary, 'consumer.mts');
    const api = fileURLToPath(new URL('../dist/index.js', import.meta.url)).replaceAll('\\', '/');
    writeFileSync(source, nullable_wire_usage(api));
    const require = createRequire(import.meta.url);
    try {
      execFileSync(process.execPath, [require.resolve('typescript/bin/tsc'), '--noEmit', '--strict', '--target', 'ES2022', '--module', 'NodeNext', '--moduleResolution', 'NodeNext', '--lib', 'ES2022,DOM', source], { encoding: 'utf8', windowsHide: true });
    } catch (error) { assert.fail(error.stdout || error.message); }
  } finally {
    if (dirname(resolve(temporary)) !== resolve(tmpdir()) || !temporary.startsWith(join(tmpdir(), 'nexusmeta-wire-types-'))) throw Error('Unexpected temporary path');
    rmSync(temporary, { recursive: true, force: true });
  }
});
