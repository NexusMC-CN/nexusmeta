import type { Index, Manifest, NormalizedCatalog, ResourceReport, InstallationPlan } from './protocol.js';
export const id_pattern = /^[a-f0-9]{64}$/;
const MiB = 1024 * 1024;
const utf8 = new TextEncoder();
const control_chars = /[\u0000-\u001f\u007f-\u009f]/u;
export function object(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}
export function parse_json(bytes: Uint8Array): unknown {
  try { return JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(bytes)) as unknown; }
  catch { throw new Error('invalid JSON document'); }
}
export function validate_index(value: unknown): Index {
  if (!object(value) || value.schemaVersion !== 1 || typeof value.snapshotId !== 'string' || !id_pattern.test(value.snapshotId) || value.manifestUrl !== `/v1/snapshots/${value.snapshotId}/manifest.json` || typeof value.publishedAt !== 'string') {
    throw new Error('invalid index');
  }
  return value as unknown as Index;
}
export function validate_manifest(value: unknown): Manifest {
  if (!object(value) || value.schemaVersion !== 1 || typeof value.createdAt !== 'string' || !Array.isArray(value.files) || value.files.length === 0 || value.files.length > 1024) throw new Error('invalid manifest or file count limit');
  if (value.providers !== undefined) {
    if (!Array.isArray(value.providers) || value.providers.length > 8) throw new Error('invalid manifest provider states');
    const seenProviders = new Set<string>();
    for (const item of value.providers) {
      if (!object(item) || typeof item.provider !== 'string' || !['minecraft', 'fabric', 'quilt', 'forge', 'neoforge', 'bedrock-server', 'endstone', 'levilamina'].includes(item.provider) || seenProviders.has(item.provider) || !['refreshed', 'retained', 'untouched', 'missing'].includes(String(item.state)) || (item.originSnapshotId !== undefined && (typeof item.originSnapshotId !== 'string' || !id_pattern.test(item.originSnapshotId))) || (item.sourceFetchedAt !== undefined && !valid_timestamp(item.sourceFetchedAt)) || (item.historical !== undefined && typeof item.historical !== 'boolean')) throw new Error('invalid manifest provider states');
      seenProviders.add(item.provider);
      if (item.state === 'missing') {
        if (item.originSnapshotId !== undefined || item.sourceFetchedAt !== undefined || item.historical === true) throw new Error('invalid manifest missing provider');
      } else if (item.sourceFetchedAt === undefined || ((item.state === 'retained' || item.state === 'untouched') && item.originSnapshotId === undefined)) throw new Error('invalid manifest provider provenance');
    }
  }
  if (value.catalogRefresh !== undefined) {
    const run = value.catalogRefresh;
    if (!object(run) || !['publish', 'sync', 'sync-partial'].includes(String(run.mode)) || !valid_timestamp(run.startedAt) || !valid_timestamp(run.completedAt) || !valid_timestamp(value.createdAt) || Date.parse(run.completedAt) < Date.parse(run.startedAt) || Date.parse(run.completedAt) > Date.parse(value.createdAt) || !Array.isArray(run.selectedProviders) || run.selectedProviders.length === 0 || run.selectedProviders.length > 8 || (run.failedProviders !== undefined && !Array.isArray(run.failedProviders))) throw new Error('invalid catalog refresh run');
    const selected = new Set<string>();
    for (const provider of run.selectedProviders) {
      if (typeof provider !== 'string' || !['minecraft', 'fabric', 'quilt', 'forge', 'neoforge', 'bedrock-server', 'endstone', 'levilamina'].includes(provider) || selected.has(provider) || (selected.size > 0 && [...selected].at(-1)! > provider)) throw new Error('invalid catalog refresh run');
      selected.add(provider);
    }
    const failed = new Set<string>();
    for (const provider of run.failedProviders ?? []) {
      if (typeof provider !== 'string' || !selected.has(provider) || failed.has(provider) || (failed.size > 0 && [...failed].at(-1)! > provider) || run.mode !== 'sync-partial') throw new Error('invalid catalog refresh run');
      failed.add(provider);
    }
  }
  const seen = new Set<string>();
  let total = 0;
  for (const file of value.files) {
    if (!object(file) || typeof file.path !== 'string' || typeof file.sha256 !== 'string' || !id_pattern.test(file.sha256) || typeof file.size !== 'number' || !Number.isSafeInteger(file.size) || file.size < 0 || typeof file.contentType !== 'string' || typeof file.provider !== 'string') throw new Error('invalid manifest file');
    const path = file.path;
    if (!/^(catalogs|sources|resources|installations)\/[A-Za-z0-9._/-]+$/.test(path) || path.split('/').some(p => p === '' || p === '.' || p === '..') || seen.has(path)) throw new Error('invalid or duplicate manifest path');
    const kind = path.split('/')[0];
    const report = kind === 'resources' || kind === 'installations';
    if (report && (path !== `${kind}/${file.sha256}.json` || file.contentType !== 'application/json' || file.source != null)) throw new Error('invalid report manifest path');
    const limit = kind === 'sources' ? 16 * MiB : report ? 4 * MiB : 64 * MiB;
    if (file.size > limit) throw new Error('manifest file size limit exceeded');
    total += file.size;
    if (total > 64 * MiB) throw new Error('manifest total budget exceeded');
    seen.add(path);
  }
  return value as unknown as Manifest;
}
export function freeze<T>(value: T): T {
  if (value !== null && typeof value === 'object' && !Object.isFrozen(value)) {
    for (const child of Object.values(value)) freeze(child);
    Object.freeze(value);
  }
  return value;
}

function valid_id(value: unknown): value is string {
  return typeof value === 'string' && value.length > 0 && utf8.encode(value).byteLength <= 256 && value.trim() === value && value !== '.' && value !== '..' && !/[\\/]/u.test(value) && !control_chars.test(value);
}

function valid_https_url(value: string, max_bytes = 4096): boolean {
  if (utf8.encode(value).byteLength > max_bytes || /[\r\n\u0000]/u.test(value)) return false;
  try {
    const url = new URL(value);
    return url.protocol === 'https:' && url.hostname !== '' && url.username === '' && url.password === '' && url.hash === '';
  } catch {
    return false;
  }
}

function valid_timestamp(value: unknown): value is string {
  if (typeof value !== 'string') return false;
  const parts = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:[.,](\d+))?(Z|[+-](\d{2}):(\d{2}))$/u.exec(value);
  if (!parts) return false;
  const year = Number(parts[1]), month = Number(parts[2]), day = Number(parts[3]);
  const hour = Number(parts[4]), minute = Number(parts[5]), second = Number(parts[6]);
  const days = [31, year % 4 === 0 && (year % 100 !== 0 || year % 400 === 0) ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31];
  if (month < 1 || month > 12 || day < 1 || day > (days[month - 1] ?? 0) || hour > 23 || minute > 59 || second > 59) return false;
  return parts[8] === 'Z' || (Number(parts[9]) <= 23 && Number(parts[10]) <= 59);
}

function valid_bedrock_download_url(version: string, download: Record<string, unknown>): boolean {
  if (!/^[0-9]+(?:\.[0-9]+){2,3}$/u.test(version) || typeof download.url !== 'string') return false;
  const directory = download.platform === 'windows' ? 'bin-win' : download.platform === 'linux' ? 'bin-linux' : '';
  if (!directory) return false;
  const channelSuffix = download.channel === 'preview' ? '-preview' : download.channel === 'release' ? '' : null;
  return channelSuffix !== null && download.url === `https://www.minecraft.net/bedrockdedicatedserver/${directory}${channelSuffix}/bedrock-server-${version}.zip`;
}

function catalog_version_ids(versions: unknown[], kind: 'game' | 'loader', bedrock: boolean, bedrockServer: boolean): Set<string> {
  const found = new Set<string>();
  for (const version of versions) {
    if (!object(version) || !valid_id(version.id) || found.has(version.id)) throw new Error('invalid catalog version');
    if (version.historicalSourceSnapshotId !== undefined && (typeof version.historicalSourceSnapshotId !== 'string' || !id_pattern.test(version.historicalSourceSnapshotId))) throw new Error('invalid catalog version');
    if (version.stable !== undefined && typeof version.stable !== 'boolean') throw new Error('invalid catalog version');
    if (version.url !== undefined && (typeof version.url !== 'string' || (version.url !== '' && !valid_https_url(version.url)))) throw new Error('invalid catalog version');
    if (kind === 'game') {
      if (version.type !== undefined && (typeof version.type !== 'string' || !['', 'release', 'snapshot', 'old_alpha', 'old_beta'].includes(version.type))) throw new Error('invalid catalog version');
      if (bedrock && version.type !== undefined && version.type !== '') throw new Error('invalid catalog version');
      if (version.sha1 !== undefined && (typeof version.sha1 !== 'string' || (version.sha1 !== '' && !/^[a-f0-9]{40}$/u.test(version.sha1)))) throw new Error('invalid catalog version');
      if (version.complianceLevel !== undefined && (!Number.isInteger(version.complianceLevel) || Number(version.complianceLevel) < 0 || Number(version.complianceLevel) > 0xffffffff)) throw new Error('invalid catalog version');
      for (const stamp of [version.time, version.releaseTime]) {
        if (stamp !== undefined && stamp !== '' && !valid_timestamp(stamp)) throw new Error('invalid catalog version');
      }
      if (bedrockServer) {
        if (!Array.isArray(version.downloads) || version.downloads.length === 0 || version.downloads.length > 4) throw new Error('invalid catalog version downloads');
        const seenDownloads = new Set<string>();
        for (const download of version.downloads) {
          if (!object(download) || !['release', 'preview'].includes(String(download.channel)) || !['windows', 'linux'].includes(String(download.platform)) || typeof download.url !== 'string' || !valid_https_url(download.url) || !valid_bedrock_download_url(version.id, download)) throw new Error('invalid catalog version downloads');
          const key = JSON.stringify([download.channel, download.platform]);
          if (seenDownloads.has(key)) throw new Error('invalid catalog version downloads');
          seenDownloads.add(key);
        }
      } else if (version.downloads !== undefined && (!Array.isArray(version.downloads) || version.downloads.length !== 0)) {
        throw new Error('invalid catalog version downloads');
      }
    } else {
      if (version.maven !== undefined && (typeof version.maven !== 'string' || utf8.encode(version.maven).byteLength > 1024 || control_chars.test(version.maven))) throw new Error('invalid catalog version');
      if (version.releasedAt !== undefined && (typeof version.releasedAt !== 'string' || (version.releasedAt !== '' && (!bedrock || !valid_timestamp(version.releasedAt))))) throw new Error('invalid catalog version');
    }
    found.add(version.id);
  }
  return found;
}

export function validate_catalog(value: unknown, provider: string): NormalizedCatalog {
  if (!object(value) || value.schemaVersion !== 1 || value.provider !== provider || !object(value.compatibility) || !['known', 'partial', 'unknown'].includes(String(value.compatibility.status))) throw new Error('invalid catalog');
  const java = ['minecraft', 'fabric', 'quilt', 'forge', 'neoforge'].includes(provider);
  const bedrockServer = provider === 'bedrock-server';
  const bedrockLoader = provider === 'endstone' || provider === 'levilamina';
  const bedrock = bedrockServer || bedrockLoader;
  if (java ? value.gameId !== 'minecraft-java' || value.coverage !== undefined && value.coverage !== '' :
    bedrockServer ? value.gameId !== 'minecraft-bedrock' || value.coverage !== 'current_only' && value.coverage !== 'observed_history' :
    bedrockLoader ? value.gameId !== 'minecraft-bedrock' || value.coverage !== 'published_releases' : true) throw new Error('invalid catalog edition or coverage');
  function list(value: unknown): unknown[] {
    if (value === null) return [];
    if (!Array.isArray(value)) throw new Error('invalid catalog list');
    return value;
  }
  const gameVersions = list(value.gameVersions), loaderVersions = list(value.loaderVersions), pairs = list(value.compatibility.pairs);
  if (gameVersions.length > 100000 || loaderVersions.length > 100000 || pairs.length > 200000 || gameVersions.length + loaderVersions.length === 0) throw new Error('invalid catalog limits');
  if (bedrockServer && (gameVersions.length === 0 || loaderVersions.length !== 0) || bedrockLoader && loaderVersions.length === 0) throw new Error('invalid catalog limits');
  if (bedrockServer && value.compatibility.status !== 'unknown' || bedrockLoader && value.compatibility.status !== 'partial') throw new Error('invalid catalog compatibility status');
  const games = catalog_version_ids(gameVersions, 'game', bedrock, bedrockServer), loaders = catalog_version_ids(loaderVersions, 'loader', bedrock, bedrockServer);
  if (bedrockServer && value.coverage === 'current_only' && gameVersions.some(version => object(version) && version.historicalSourceSnapshotId)) throw new Error('invalid catalog history coverage');
  if (bedrockServer && value.coverage === 'observed_history' && !gameVersions.some(version => object(version) && typeof version.historicalSourceSnapshotId === 'string' && version.historicalSourceSnapshotId !== '')) throw new Error('invalid catalog history coverage');
  const latest = value.latest;
  if (latest !== undefined && latest !== null) {
    if (provider !== 'minecraft' || !object(latest) || !valid_id(latest.release) || !valid_id(latest.snapshot)) throw new Error('invalid catalog latest');
    const release = gameVersions.find(version => object(version) && version.id === latest.release);
    const snapshot = gameVersions.find(version => object(version) && version.id === latest.snapshot);
    if (!object(release) || !object(snapshot) || release.type !== 'release' || snapshot.type !== 'snapshot' || release.historicalSourceSnapshotId || snapshot.historicalSourceSnapshotId) throw new Error('invalid catalog latest');
  }
  const seen = new Set<string>();
  if (value.compatibility.status === 'unknown' && pairs.length) throw new Error('invalid unknown catalog evidence');
  for (const pair of pairs) {
    if (!object(pair) || typeof pair.gameVersion !== 'string' || typeof pair.loaderVersion !== 'string' || !games.has(pair.gameVersion) || !loaders.has(pair.loaderVersion) || typeof pair.evidenceUrl !== 'string' || !valid_https_url(pair.evidenceUrl) || (bedrock ? !['server', 'client'].includes(String(pair.target)) || provider === 'endstone' && pair.target !== 'server' : pair.target !== undefined && pair.target !== '')) throw new Error('invalid catalog pair');
    const key = JSON.stringify([pair.gameVersion, pair.loaderVersion, pair.target ?? '']);
    if (seen.has(key)) throw new Error('invalid duplicate catalog pair');
    seen.add(key);
  }
  return { ...value, gameVersions, loaderVersions, compatibility: { ...value.compatibility, pairs } } as unknown as NormalizedCatalog;
}
export function validate_report(value: unknown, kind: 'resources'): ResourceReport;
export function validate_report(value: unknown, kind: 'installations'): InstallationPlan;
export function validate_report(value: unknown, kind: 'resources' | 'installations'): ResourceReport | InstallationPlan {
  if (!object(value) || value.schema_version !== 1 || value.document_type !== (kind === 'resources' ? 'resource_report' : 'installation_plan')) throw new Error('invalid report schema or document_type');
  return value as unknown as ResourceReport | InstallationPlan;
}
