import { read_bytes, sha256, source_origin } from './http.js';
import { freeze, parse_json, validate_index, validate_manifest, validate_catalog, validate_report, id_pattern } from './validation.js';
import type { Manifest, DeepReadonly, CatalogHandle, PairSupport, BedrockTarget, ResourceReport, InstallationPlan } from './protocol.js';
export type * from './protocol.js';

export interface OpenSnapshotOptions { base_url: string; fetch_impl?: typeof fetch; signal?: AbortSignal }
export interface Snapshot {
  readonly snapshot_id: string;
  readonly manifest: DeepReadonly<Manifest>;
  read_file(path: string): Promise<Uint8Array<ArrayBuffer>>;
  get_catalog(provider: string): Promise<CatalogHandle>;
  list_resource_reports(): string[];
  get_resource_report(id: string): Promise<ResourceReport>;
  list_installation_plans(): string[];
  get_installation_plan(id: string): Promise<InstallationPlan>;
}

export async function open_snapshot({ base_url, fetch_impl = globalThis.fetch, signal }: OpenSnapshotOptions): Promise<Snapshot> {
  signal?.throwIfAborted();
  const origin = source_origin(base_url);
  const index = validate_index(parse_json(await read_bytes(fetch_impl, `${origin}/v1/index.json`, 64 * 1024, signal)));
  const prefix = `${origin}/v1/snapshots/${index.snapshotId}/`;
  const bytes = await read_bytes(fetch_impl, `${prefix}manifest.json`, 4 * 1024 * 1024, signal);
  if (await sha256(bytes) !== index.snapshotId) throw new Error('manifest sha256 digest mismatch');
  const manifest = freeze(validate_manifest(parse_json(bytes)));
  const files = new Map(manifest.files.map(file => [file.path, file]));
  async function read_file(path: string): Promise<Uint8Array<ArrayBuffer>> {
    signal?.throwIfAborted();
    const file = files.get(path);
    if (!file) throw new Error('file is not listed in this snapshot');
    const data = await read_bytes(fetch_impl, prefix + file.path, file.size, signal);
    if (data.length !== file.size) throw new Error('file size mismatch');
    if (await sha256(data) !== file.sha256) throw new Error('file sha256 digest mismatch');
    signal?.throwIfAborted();
    return data;
  }
  async function get_catalog(provider: string): Promise<CatalogHandle> {
    if (!/^[a-z0-9][a-z0-9_-]*$/.test(provider)) throw new Error('invalid catalog provider');
    const catalog = validate_catalog(parse_json(await read_file(`catalogs/${provider}.json`)), provider);
    const pairs = new Set(catalog.compatibility.pairs.map(pair => JSON.stringify([pair.gameVersion, pair.loaderVersion, pair.target ?? ''])));
    function check_pair(game_version: string, loader_version: string): PairSupport {
      if (catalog.gameId === 'minecraft-bedrock') return 'unknown';
      if (pairs.has(JSON.stringify([game_version, loader_version, '']))) return 'supported';
      return catalog.compatibility.status === 'known' ? 'unsupported' : 'unknown';
    }
    function check_pair_for_target(game_version: string, loader_version: string, target: BedrockTarget): PairSupport {
      if (target !== 'server' && target !== 'client') throw new Error('invalid compatibility target');
      if (catalog.gameId !== 'minecraft-bedrock') return 'unknown';
      if (pairs.has(JSON.stringify([game_version, loader_version, target]))) return 'supported';
      return catalog.compatibility.status === 'known' ? 'unsupported' : 'unknown';
    }
    return freeze({ ...catalog, check_pair, check_pair_for_target });
  }
  function list(kind: string): string[] {
    return manifest.files.filter(file => file.path.startsWith(`${kind}/`)).map(file => file.sha256);
  }
  async function report_bytes(kind: string, id: string): Promise<Uint8Array<ArrayBuffer>> {
    if (!id_pattern.test(id)) throw new Error('invalid report id');
    return read_file(`${kind}/${id}.json`);
  }
  signal?.throwIfAborted();
  return Object.freeze({
    snapshot_id: index.snapshotId, manifest, read_file, get_catalog,
    list_resource_reports: () => list('resources'),
    list_installation_plans: () => list('installations'),
    get_resource_report: async (id: string) => validate_report(parse_json(await report_bytes('resources', id)), 'resources'),
    get_installation_plan: async (id: string) => validate_report(parse_json(await report_bytes('installations', id)), 'installations'),
  });
}
