import assert from 'node:assert/strict';
import test from 'node:test';
import { open_snapshot } from '../dist/index.js';
import { fixture, serve, catalog as javaCatalog } from './fixture.mjs';

const bds = () => ({
  schemaVersion: 1, gameId: 'minecraft-bedrock', provider: 'bedrock-server', coverage: 'current_only',
  gameVersions: [{ id: '1.26.60.5', downloads: [
    { channel: 'release', platform: 'windows', url: 'https://www.minecraft.net/bedrockdedicatedserver/bin-win/bedrock-server-1.26.60.5.zip' },
    { channel: 'release', platform: 'linux', url: 'https://www.minecraft.net/bedrockdedicatedserver/bin-linux/bedrock-server-1.26.60.5.zip' },
  ] }], loaderVersions: null, compatibility: { status: 'unknown', pairs: null },
});
const levi = () => ({
  schemaVersion: 1, gameId: 'minecraft-bedrock', provider: 'levilamina', coverage: 'published_releases',
  gameVersions: [{ id: '1.26.40.8' }, { id: '1.26.40.5' }],
  loaderVersions: [{ id: 'v26.40.9', url: 'https://github.com/LiteLDev/LeviLamina/releases/tag/v26.40.9', stable: true, releasedAt: '2026-08-01T00:00:00Z' }],
  compatibility: { status: 'partial', pairs: [
    { gameVersion: '1.26.40.8', loaderVersion: 'v26.40.9', target: 'server', evidenceUrl: 'https://raw.githubusercontent.com/LiteLDev/LeviLamina/main/docs/main/contents/versions.md' },
    { gameVersion: '1.26.40.5', loaderVersion: 'v26.40.9', target: 'client', evidenceUrl: 'https://raw.githubusercontent.com/LiteLDev/LeviLamina/main/docs/main/contents/versions.md' },
  ] },
});
const endstone = () => ({
  schemaVersion: 1, gameId: 'minecraft-bedrock', provider: 'endstone', coverage: 'published_releases',
  gameVersions: [{ id: '1.26.60' }],
  loaderVersions: [{ id: 'v0.11.15', url: 'https://github.com/EndstoneMC/endstone/releases/tag/v0.11.15', stable: true, releasedAt: '2026-10-28T00:00:00Z' }],
  compatibility: { status: 'partial', pairs: [{ gameVersion: '1.26.60', loaderVersion: 'v0.11.15', target: 'server', evidenceUrl: 'https://api.github.com/repos/EndstoneMC/endstone/releases?per_page=100&page=1' }] },
});

async function read(t, provider, wire) {
  const snapshot = await open_snapshot(await serve(t, fixture([[`catalogs/${provider}.json`, wire, { provider }]])));
  return snapshot.get_catalog(provider);
}

test('reads current-only Bedrock dedicated-server links', async t => {
  const loaded = await read(t, 'bedrock-server', bds());
  assert.equal(loaded.gameId, 'minecraft-bedrock');
  assert.equal(loaded.coverage, 'current_only');
  assert.equal(loaded.gameVersions[0].downloads.length, 2);
  assert.deepEqual(loaded.loaderVersions, []);
  assert.equal(loaded.check_pair('1.26.60.5', 'v0.11.15'), 'unknown');
  assert.equal(loaded.check_pair_for_target('1.26.60.5', 'v0.11.15', 'server'), 'unknown');
  assert.throws(() => loaded.gameVersions[0].downloads.push({}), TypeError);
});

test('accepts an explicit preview BDS download path', async t => {
  const wire = bds();
  wire.gameVersions.push({ id: '1.26.61.1', downloads: [{ channel: 'preview', platform: 'linux', url: 'https://www.minecraft.net/bedrockdedicatedserver/bin-linux-preview/bedrock-server-1.26.61.1.zip' }] });
  const loaded = await read(t, 'bedrock-server', wire);
  assert.equal(loaded.gameVersions[1].downloads[0].channel, 'preview');
});

test('distinguishes observed Bedrock history from current links', async t => {
  const wire = bds();
  wire.coverage = 'observed_history';
  wire.gameVersions.push({ id: '1.26.52', historicalSourceSnapshotId: 'a'.repeat(64), downloads: [
    { channel: 'release', platform: 'linux', url: 'https://www.minecraft.net/bedrockdedicatedserver/bin-linux/bedrock-server-1.26.52.zip' },
  ] });
  const loaded = await read(t, 'bedrock-server', wire);
  assert.equal(loaded.coverage, 'observed_history');
  assert.equal(loaded.gameVersions[1].historicalSourceSnapshotId, 'a'.repeat(64));
  const missingProvenance = bds();
  missingProvenance.coverage = 'observed_history';
  await assert.rejects(read(t, 'bedrock-server', missingProvenance), /invalid catalog/);
});

test('requires a target for Bedrock compatibility and keeps Java pairing unchanged', async t => {
  const e = await read(t, 'endstone', endstone());
  assert.equal(e.check_pair('1.26.60', 'v0.11.15'), 'unknown');
  assert.equal(e.check_pair_for_target('1.26.60', 'v0.11.15', 'server'), 'supported');
  assert.equal(e.check_pair_for_target('1.26.60', 'v0.11.15', 'client'), 'unknown');
  const l = await read(t, 'levilamina', levi());
  assert.equal(l.check_pair('1.26.40.8', 'v26.40.9'), 'unknown');
  assert.equal(l.check_pair_for_target('1.26.40.8', 'v26.40.9', 'server'), 'supported');
  assert.equal(l.check_pair_for_target('1.26.40.8', 'v26.40.9', 'client'), 'unknown');
  assert.equal(l.check_pair_for_target('1.26.40.5', 'v26.40.9', 'client'), 'supported');
  assert.throws(() => l.check_pair_for_target('1.26.40.8', 'v26.40.9', 'mobiles'), /target/);
  const j = await read(t, 'fabric', javaCatalog('known'));
  assert.equal(j.check_pair('1.20.1', '0.16'), 'supported');
  assert.equal(j.check_pair('1.21', '0.16'), 'unsupported');
  assert.equal(j.check_pair_for_target('1.20.1', '0.16', 'server'), 'unknown');
});

test('accepts Bedrock provider states in a mixed snapshot', async t => {
  const providers = ['minecraft', 'fabric', 'quilt', 'forge', 'neoforge', 'bedrock-server', 'endstone', 'levilamina'].map(provider => ({ provider, state: 'missing' }));
  const snapshot = await open_snapshot(await serve(t, fixture(undefined, m => ({ ...m, providers }))));
  assert.deepEqual(snapshot.manifest.providers, providers);
});

test('exposes catalog refresh run and accepts legacy manifest', async t => {
  const old = await open_snapshot(await serve(t, fixture()));
  assert.equal(old.manifest.catalogRefresh, undefined);
  const run = {
    mode: 'sync-partial', startedAt: '2026-10-30T23:59:00Z', completedAt: '2026-10-31T00:00:00Z',
    selectedProviders: ['minecraft', 'quilt'], failedProviders: ['quilt'],
  };
  const snapshot = await open_snapshot(await serve(t, fixture(undefined, m => ({ ...m, catalogRefresh: run }))));
  assert.deepEqual(snapshot.manifest.catalogRefresh, run);
  assert.throws(() => snapshot.manifest.catalogRefresh.selectedProviders.push('fabric'), TypeError);
});

for (const [name, mutate] of [
  ['unknown mode', run => { run.mode = 'partial'; }],
  ['reversed times', run => { run.completedAt = '2026-10-30T23:58:00Z'; }],
  ['failure outside selection', run => { run.failedProviders = ['fabric']; }],
]) test(`rejects malformed catalog refresh run: ${name}`, async t => {
  const run = {
    mode: 'sync-partial', startedAt: '2026-10-30T23:59:00Z', completedAt: '2026-10-31T00:00:00Z',
    selectedProviders: ['minecraft'], failedProviders: ['minecraft'],
  };
  mutate(run);
  await assert.rejects(open_snapshot(await serve(t, fixture(undefined, m => ({ ...m, catalogRefresh: run })))), /invalid catalog refresh/);
});

for (const [label, mutate] of [
  ['Java game id', wire => { wire.gameId = 'minecraft-java'; }],
  ['missing coverage', wire => { delete wire.coverage; }],
  ['missing downloads', wire => { delete wire.gameVersions[0].downloads; }],
  ['duplicate channel-platform', wire => { wire.gameVersions[0].downloads.push({ ...wire.gameVersions[0].downloads[0] }); }],
  ['unsafe download URL', wire => { wire.gameVersions[0].downloads[0].url = 'http://example.com/server.zip'; }],
  ['unexpected loader', wire => { wire.loaderVersions = [{ id: 'v1' }]; }],
  ['known compatibility despite no loader matrix', wire => { wire.compatibility.status = 'known'; }],
  ['Java release type', wire => { wire.gameVersions[0].type = 'release'; }],
  ['history in current-only coverage', wire => { wire.gameVersions[0].historicalSourceSnapshotId = 'a'.repeat(64); }],
  ['download from another HTTPS host', wire => { wire.gameVersions[0].downloads[0].url = 'https://example.com/bedrock-server-1.26.60.5.zip'; }],
  ['mismatched download version', wire => { wire.gameVersions[0].downloads[0].url = 'https://www.minecraft.net/bedrockdedicatedserver/bin-win/bedrock-server-1.26.59.1.zip'; }],
  ['mismatched download platform', wire => { wire.gameVersions[0].downloads[0].url = 'https://www.minecraft.net/bedrockdedicatedserver/bin-linux/bedrock-server-1.26.60.5.zip'; }],
  ['unexpected download query', wire => { wire.gameVersions[0].downloads[0].url += '?redirect=1'; }],
]) test(`rejects Bedrock server catalog with ${label}`, async t => {
  await assert.rejects(read(t, 'bedrock-server', mutateAndReturn(bds(), mutate)), /invalid catalog/);
});

for (const [label, mutate] of [
  ['client pair on Endstone', wire => { wire.compatibility.pairs[0].target = 'client'; }],
  ['missing pair target', wire => { delete wire.compatibility.pairs[0].target; }],
  ['duplicate same-target pair', wire => { wire.compatibility.pairs.push({ ...wire.compatibility.pairs[0] }); }],
  ['invalid release timestamp', wire => { wire.loaderVersions[0].releasedAt = 'yesterday'; }],
  ['known compatibility despite incomplete support evidence', wire => { wire.compatibility.status = 'known'; }],
  ['Java release type', wire => { wire.gameVersions[0].type = 'release'; }],
]) test(`rejects Endstone catalog with ${label}`, async t => {
  await assert.rejects(read(t, 'endstone', mutateAndReturn(endstone(), mutate)), /invalid (?:duplicate )?catalog/);
});

test('rejects known compatibility for LeviLamina partial support evidence', async t => {
  const wire = levi();
  wire.compatibility.status = 'known';
  await assert.rejects(read(t, 'levilamina', wire), /invalid catalog/);
});

function mutateAndReturn(wire, mutate) { mutate(wire); return wire; }
