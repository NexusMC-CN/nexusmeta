import assert from 'node:assert/strict';
import test from 'node:test';
import { open_snapshot } from '../dist/index.js';
import { fixture, serve, catalog } from './fixture.mjs';

// Mirrors nil Go slices from upstream.base(), Minecraft and NeoForge builders.
// Catalog wire types retain null; get_catalog normalizes only these three lists.
for (const [provider, gameVersions, loaderVersions, status] of [
  ['minecraft', [{ id: '1.20.1', type: 'release' }], null, 'unknown'],
  ['fabric', [{ id: '1.20.1' }], [{ id: '0.16' }], 'unknown'],
  ['quilt', [{ id: '1.20.1' }], [{ id: '0.27' }], 'partial'],
  ['forge', [{ id: '1.20.1' }], [{ id: '1.20.1-47.4.0' }], 'known'],
  ['neoforge', null, [{ id: '21.1.0', maven: 'net.neoforged:neoforge:21.1.0' }], 'unknown'],
]) test(`normalizes legal null catalog lists for ${provider}`, async t => {
  const wire = { schemaVersion: 1, gameId: 'minecraft-java', provider, gameVersions, loaderVersions, compatibility: { status, pairs: null } };
  const a = fixture([[`catalogs/${provider}.json`, wire, { provider }]]);
  const snapshot = await open_snapshot(await serve(t, a));
  const loaded = await snapshot.get_catalog(provider);
  assert.deepEqual(loaded.gameVersions, gameVersions ?? []);
  assert.deepEqual(loaded.loaderVersions, loaderVersions ?? []);
  assert.deepEqual(loaded.compatibility.pairs, []);
  assert.equal(loaded.check_pair('1.20.1', '0.16'), status === 'known' ? 'unsupported' : 'unknown');
  assert.deepEqual(await snapshot.read_file(`catalogs/${provider}.json`), new Uint8Array(a.bodies.get(`catalogs/${provider}.json`)));
  assert.throws(() => loaded.compatibility.pairs.push({}));
});

for (const [field, malformed] of [['gameVersions', undefined], ['loaderVersions', {}], ['pairs', '']]) test(`null-list support still rejects invalid ${field}`, async t => {
  const wire = catalog('unknown');
  if (field === 'pairs') wire.compatibility.pairs = malformed;
  else wire[field] = malformed;
  const snapshot = await open_snapshot(await serve(t, fixture([['catalogs/fabric.json', wire]])));
  await assert.rejects(snapshot.get_catalog('fabric'), /invalid catalog/);
});

// A Cartesian-product implementation would incorrectly accept 1.21/0.16.
for (const status of ['known', 'partial', 'unknown']) test(`explicit compatibility pairs with ${status} evidence`, async t => {
  const server = await serve(t, fixture([['catalogs/fabric.json', catalog(status), { provider: 'fabric' }]]));
  const loaded = await (await open_snapshot(server)).get_catalog('fabric');
  assert.equal(loaded.provider, 'fabric');
  assert.equal(loaded.check_pair('1.20.1', '0.16'), status === 'unknown' ? 'unknown' : 'supported');
  assert.equal(loaded.check_pair('1.21', '0.16'), status === 'known' ? 'unsupported' : 'unknown');
  assert.equal(loaded.check_pair('1.20.1', '0.17'), status === 'known' ? 'unsupported' : 'unknown');
});
test('accepts historical version source and rejects malformed provenance', async t => {
  const good = 'a'.repeat(64);
  for (const field of ['gameVersions', 'loaderVersions']) {
    const valid = catalog('partial');
    valid[field][0].historicalSourceSnapshotId = good;
    const accepted = await (await open_snapshot(await serve(t, fixture([['catalogs/fabric.json', valid, { provider: 'fabric' }]])))).get_catalog('fabric');
    assert.equal(accepted[field][0].historicalSourceSnapshotId, good);
    for (const bad of ['bad', 'A'.repeat(64), 'f'.repeat(63)]) {
      const invalid = catalog('partial');
      invalid[field][0].historicalSourceSnapshotId = bad;
      const snapshot = await open_snapshot(await serve(t, fixture([['catalogs/fabric.json', invalid, { provider: 'fabric' }]])));
      await assert.rejects(snapshot.get_catalog('fabric'), /invalid catalog/);
    }
  }
});
test('reads reports by content digest and preserves unresolved declarations', async t => {
  const report = { schema_version: 1, document_type: 'resource_report', input_sha256: 'a'.repeat(64), input_size: 4, status: 'partial', components: [], descriptors: [], diagnostics: [], extension: { upstream: ['raw'] } };
  const plan = { schema_version: 1, document_type: 'installation_plan', status: 'needs_resolution', profiles: [{ kind: 'loader', data: { unknown: ['untouched'] } }] };
  const a = fixture([['resources/{id}.json', report], ['installations/{id}.json', plan]]);
  const snapshot = await open_snapshot(await serve(t, a));
  assert.deepEqual(snapshot.list_resource_reports(), [a.files[0].sha256]);
  assert.deepEqual(snapshot.list_installation_plans(), [a.files[1].sha256]);
  assert.deepEqual(await snapshot.get_resource_report(a.files[0].sha256), report);
  assert.deepEqual(await snapshot.get_installation_plan(a.files[1].sha256), plan);
  await assert.rejects(snapshot.get_resource_report('f'.repeat(64)), /not listed/);
  await assert.rejects(snapshot.get_installation_plan('../escape'), /invalid/);
});
for (const [kind, document_type] of [['resources', 'resource_report'], ['installations', 'installation_plan']]) {
  for (const body of [{ schema_version: 2, document_type }, { schema_version: 1, document_type: 'other' }]) test(`rejects wrong ${kind} discriminator ${JSON.stringify(body)}`, async t => {
    const a = fixture([[`${kind}/{id}.json`, body]]); const snapshot = await open_snapshot(await serve(t, a));
    await assert.rejects(kind === 'resources' ? snapshot.get_resource_report(a.files[0].sha256) : snapshot.get_installation_plan(a.files[0].sha256), /invalid/);
  });
}
for (const body of [{ ...catalog('known'), schemaVersion: 2 }, { ...catalog('known'), provider: 'forge' }, { ...catalog('known'), compatibility: { status: 'invented', pairs: [] } }, { ...catalog('known'), compatibility: { status: 'known', pairs: [{ gameVersion: 'missing', loaderVersion: '0.16', evidenceUrl: 'https://example.com' }] } }]) {
  test(`rejects inconsistent catalog ${JSON.stringify(body)}`, async t => {
    const snapshot = await open_snapshot(await serve(t, fixture([['catalogs/fabric.json', body]])));
    await assert.rejects(snapshot.get_catalog('fabric'), /invalid/);
    await assert.rejects(snapshot.get_catalog('../fabric'), /invalid/);
  });
}

for (const [label, mutate] of [
  ['non-HTTPS compatibility evidence', wire => { wire.compatibility.pairs[0].evidenceUrl = 'javascript:alert(1)'; }],
  ['non-boolean stable flag', wire => { wire.gameVersions[0].stable = []; }],
  ['invalid game version type', wire => { wire.gameVersions[0].type = 'preview'; }],
  ['unsafe game version id', wire => { wire.gameVersions[0].id = '../1.20.1'; wire.compatibility.pairs[0].gameVersion = '../1.20.1'; }],
]) test(`rejects Go-invalid catalog ${label}`, async t => {
  const wire = catalog('known');
  mutate(wire);
  const snapshot = await open_snapshot(await serve(t, fixture([['catalogs/fabric.json', wire, { provider: 'fabric' }]])));
  await assert.rejects(snapshot.get_catalog('fabric'), /invalid catalog/);
});
