import assert from 'node:assert/strict';
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { explicitModuleDownloads } from './modules.mjs';

test('skip checked local replacement and retain remote modules', () => {
  const root = mkdtempSync(join(tmpdir(), 'nexusmeta-modules-'));
  try {
    const local = join(root, 'sdk', 'inspect-go');
    mkdirSync(local, { recursive: true });
    writeFileSync(join(local, 'go.mod'), 'module example.local/inspect\n');
    const module = {
      Require: [
        { Path: 'example.local/inspect', Version: 'v0.0.0' },
        { Path: 'example.org/remote', Version: 'v1.2.3' },
      ],
      Replace: [{ Old: { Path: 'example.local/inspect' }, New: { Path: './sdk/inspect-go' } }],
    };
    assert.deepEqual(explicitModuleDownloads(module, root), ['example.org/remote@v1.2.3']);
    rmSync(join(local, 'go.mod'));
    assert.throws(() => explicitModuleDownloads(module, root));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('version-scoped replacement only skips the matching requirement', () => {
  const root = mkdtempSync(join(tmpdir(), 'nexusmeta-modules-'));
  try {
    const local = join(root, 'inspect');
    mkdirSync(local);
    writeFileSync(join(local, 'go.mod'), 'module example.local/inspect\n');
    const module = {
      Require: [{ Path: 'example.local/inspect', Version: 'v2.0.0' }],
      Replace: [{ Old: { Path: 'example.local/inspect', Version: 'v1.0.0' }, New: { Path: './inspect' } }],
    };
    assert.deepEqual(explicitModuleDownloads(module, root), ['example.local/inspect@v2.0.0']);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
