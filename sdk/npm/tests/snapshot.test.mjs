import assert from 'node:assert/strict';
import test from 'node:test';
import { open_snapshot } from '../dist/index.js';
import { fixture, serve, json, catalog } from './fixture.mjs';
import { gzipSync } from 'node:zlib';

test('accepts gzip wire length larger than the verified decoded file size', async t => {
  const bytes = Buffer.from('x');
  const a = fixture([['sources/fabric/0.json', bytes]]);
  const server = await serve(t, a);
  const compressed = gzipSync(bytes);
  assert.ok(compressed.length > bytes.length);
  server.overrides.set(`/v1/snapshots/${a.id}/sources/fabric/0.json`, {
    body: compressed, headers: { 'content-encoding': 'gzip', 'content-length': compressed.length },
  });
  const snapshot = await open_snapshot(server);
  assert.deepEqual(await snapshot.read_file('sources/fabric/0.json'), new Uint8Array(bytes));
});

test('enforces the decoded stream limit when gzip wire length is small', async t => {
  const a = fixture([['sources/fabric/0.json', Buffer.alloc(1024, 120)]]);
  const server = await serve(t, a);
  const compressed = gzipSync(Buffer.alloc(8192, 120));
  assert.ok(compressed.length < 1024);
  server.overrides.set(`/v1/snapshots/${a.id}/sources/fabric/0.json`, {
    body: compressed, headers: { 'content-encoding': 'gzip', 'content-length': compressed.length },
  });
  const snapshot = await open_snapshot(server);
  await assert.rejects(snapshot.read_file('sources/fabric/0.json'), /response size limit exceeded/);
});

// These catch following the mutable index again, accepting unlisted paths,
// or trusting a parsed/re-encoded document instead of its original bytes.
test('pins the manifest and byte reads after the current index changes', async t => {
  const a = fixture([['catalogs/fabric.json', catalog('known')]]);
  const b = fixture([['catalogs/fabric.json', catalog('unknown')]]);
  const server = await serve(t, a);
  const snapshot = await open_snapshot(server);
  server.switch_to(b);
  assert.equal(snapshot.snapshot_id, a.id);
  assert.deepEqual(await snapshot.read_file('catalogs/fabric.json'), new Uint8Array(a.bodies.get('catalogs/fabric.json')));
  assert.equal((await open_snapshot(server)).snapshot_id, b.id);
  await assert.rejects(snapshot.read_file(`../${b.id}/catalogs/fabric.json`));
  await assert.rejects(snapshot.read_file('catalogs/missing.json'));
  assert.equal(server.requests.filter(p => p === '/v1/index.json').length, 2);
  assert.throws(() => snapshot.manifest.files.push(a.files[0]));
});

test('manifest preserves mixed provider provenance and rejects invalid states', async t => {
  const source = 'a'.repeat(64);
  const good = [{ provider: 'minecraft', state: 'retained', originSnapshotId: source, sourceFetchedAt: '2026-10-30T00:00:00Z', historical: true }, { provider: 'quilt', state: 'missing' }];
  const valid = await open_snapshot(await serve(t, fixture(undefined, m => ({ ...m, providers: good }))));
  assert.deepEqual(valid.manifest.providers, good);
  for (const providers of [
    [{ provider: 'minecraft', state: 'retained', sourceFetchedAt: '2026-10-30T00:00:00Z' }],
    [{ provider: 'minecraft', state: 'untouched', originSnapshotId: source, sourceFetchedAt: 'yesterday' }],
    [{ provider: 'minecraft', state: 'retained', originSnapshotId: 'BAD', sourceFetchedAt: '2026-10-30T00:00:00Z' }],
    [{ provider: 'quilt', state: 'missing', sourceFetchedAt: '2026-10-30T00:00:00Z' }],
    [{ provider: 'minecraft', state: 'unknown', originSnapshotId: source, sourceFetchedAt: '2026-10-30T00:00:00Z' }],
  ]) {
    await assert.rejects(open_snapshot(await serve(t, fixture(undefined, m => ({ ...m, providers })))), /invalid manifest/);
  }
});

for (const [name, mutate] of [
  ['empty file table', m => ({ ...m, files: [] })],
  ['schema', m => ({ ...m, schemaVersion: 2 })],
  ['duplicate', m => ({ ...m, files: [...m.files, m.files[0]] })],
  ...['../escape', '/catalogs/a.json', 'catalogs/../a.json', 'catalogs//a.json', 'catalogs/%2e/a.json', 'catalogs/a\\b.json', 'catalogs/a.json?q=x', 'elsewhere/a.json', 'resources/a.json'].map(path => [path, m => ({ ...m, files: [{ ...m.files[0], path }] })]),
  ['negative length', m => ({ ...m, files: [{ ...m.files[0], size: -1 }] })],
  ['fractional length', m => ({ ...m, files: [{ ...m.files[0], size: 1.2 }] })],
  ['bad digest', m => ({ ...m, files: [{ ...m.files[0], sha256: 'A'.repeat(64) }] })],
  ['source limit', m => ({ ...m, files: [{ ...m.files[0], path: 'sources/fabric/0.json', size: 16 * 1024 * 1024 + 1 }] })],
  ['report limit', m => ({ ...m, files: [{ ...m.files[0], path: `resources/${m.files[0].sha256}.json`, size: 4 * 1024 * 1024 + 1 }] })],
  ['count limit', m => ({ ...m, files: Array.from({ length: 1025 }, (_, n) => ({ ...m.files[0], path: `catalogs/${n}.json` })) })],
  ['aggregate limit', m => ({ ...m, files: Array.from({ length: 5 }, (_, n) => ({ ...m.files[0], path: `sources/fabric/${n}.json`, size: 16 * 1024 * 1024 })) })],
]) test(`rejects invalid manifest: ${name}`, async t => {
  const server = await serve(t, fixture([['catalogs/fabric.json', catalog('known')]], mutate));
  await assert.rejects(open_snapshot(server), /invalid|limit|budget/);
});

test('checks raw manifest hash before accepting JSON', async t => {
  const a = fixture(); const server = await serve(t, a);
  server.overrides.set(`/v1/snapshots/${a.id}/manifest.json`, { body: Buffer.concat([a.manifest, Buffer.from(' ')]) });
  await assert.rejects(open_snapshot(server), /digest|hash|sha256/i);
});
for (const [name, body] of [['length', Buffer.from('x')], ['digest', Buffer.from('y'.repeat(8))]]) {
  test(`checks file ${name}`, async t => {
    const a = fixture([['sources/fabric/0.json', Buffer.from('12345678')]]); const server = await serve(t, a);
    server.overrides.set(`/v1/snapshots/${a.id}/sources/fabric/0.json`, { body });
    await assert.rejects((await open_snapshot(server)).read_file('sources/fabric/0.json'));
  });
}
for (const [name, override] of [['http', { status: 503 }], ['redirect', { status: 302, headers: { location: '/v1/index.json' } }], ['index budget', { body: Buffer.alloc(65537, 32) }]]) {
  test(`rejects ${name}`, async t => { const server = await serve(t, fixture()); server.overrides.set('/v1/index.json', override); await assert.rejects(open_snapshot(server)); });
}
test('rejects changed snapshot manifest path and unsupported index schema', async t => {
  const a = fixture(); const server = await serve(t, a);
  for (const index of [{ schemaVersion: 1, snapshotId: a.id, manifestUrl: '/v1/snapshots/elsewhere/manifest.json' }, { schemaVersion: 2, snapshotId: a.id, manifestUrl: `/v1/snapshots/${a.id}/manifest.json` }]) {
    server.overrides.set('/v1/index.json', { body: json(index) }); await assert.rejects(open_snapshot(server));
  }
});
test('propagates cancellation before any I/O and during reads', async t => {
  const server = await serve(t, fixture()); const controller = new AbortController(); controller.abort();
  await assert.rejects(open_snapshot({ ...server, signal: controller.signal }), { name: 'AbortError' });
  const later = new AbortController(); const snapshot = await open_snapshot({ ...server, signal: later.signal }); later.abort();
  await assert.rejects(snapshot.read_file('anything'), { name: 'AbortError' });
});

test('accepts origins with optional slash and rejects hidden subpaths or URL suffixes', async t => {
  const server = await serve(t, fixture());
  assert.equal((await open_snapshot({ base_url: server.base_url + '/' })).manifest.schemaVersion, 1);
  for (const suffix of ['/a/..', '/%2e', '/?', '/#', '/sub', '/\\']) {
    await assert.rejects(open_snapshot({ base_url: server.base_url + suffix }), /invalid base_url/);
  }
});

test('cancels a stalled response stream when the caller aborts', async t => {
  const a = fixture([['sources/fabric/0.json', Buffer.from('bytes')]]);
  const server = await serve(t, a);
  const controller = new AbortController();
  let started, cancelled = false;
  const ready = new Promise(resolve => { started = resolve; });
  const fetch_impl = (url, init) => url.endsWith('/sources/fabric/0.json')
    ? Promise.resolve(new Response(new ReadableStream({ pull() { started(); }, cancel() { cancelled = true; } }, { highWaterMark: 0 })))
    : fetch(url, init);
  const snapshot = await open_snapshot({ ...server, fetch_impl, signal: controller.signal });
  const read = snapshot.read_file('sources/fabric/0.json');
  await ready; controller.abort();
  await assert.rejects(read, { name: 'AbortError' });
  assert.equal(cancelled, true);
});

test('stops oversized streamed bodies without relying on Content-Length', async t => {
  const a = fixture([['sources/fabric/0.json', Buffer.from('bytes')]]);
  const server = await serve(t, a);
  let cancelled = false, reads = 0;
  const fetch_impl = (url, init) => url.endsWith('/sources/fabric/0.json')
    ? Promise.resolve(new Response(new ReadableStream({ pull(c) { reads++; c.enqueue(new Uint8Array(6)); }, cancel() { cancelled = true; } }, { highWaterMark: 0 })))
    : fetch(url, init);
  const snapshot = await open_snapshot({ ...server, fetch_impl });
  await assert.rejects(snapshot.read_file('sources/fabric/0.json'), /limit/);
  assert.equal(cancelled, true);
  assert.equal(reads, 1);
});
