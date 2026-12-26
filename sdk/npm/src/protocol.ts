/** Published wire fields retain their original casing. */
export type JsonValue = null | boolean | number | string | JsonValue[] | { [key: string]: JsonValue };
export interface Index { schemaVersion: 1; snapshotId: string; manifestUrl: string; publishedAt: string }
export interface Source { url: string; contentType: string; sha256: string; etag?: string; lastModified?: string; fetchedAt: string }
export interface File { path: string; sha256: string; size: number; contentType: string; provider: string; source?: Source }
export interface ProviderStatus { provider: string; state: 'refreshed' | 'retained' | 'untouched' | 'missing'; originSnapshotId?: string; sourceFetchedAt?: string; historical?: boolean }
export interface RefreshRun { mode: 'publish' | 'sync' | 'sync-partial'; startedAt: string; completedAt: string; selectedProviders: string[]; failedProviders?: string[] }
export interface Manifest { schemaVersion: 1; createdAt: string; files: File[]; providers?: ProviderStatus[]; catalogRefresh?: RefreshRun }
export type DeepReadonly<T> = T extends object ? { readonly [K in keyof T]: DeepReadonly<T[K]> } : T;
export type BedrockTarget = 'server' | 'client';
export type BedrockCoverage = 'current_only' | 'observed_history' | 'published_releases';
export interface GameDownload { channel: 'release' | 'preview'; platform: 'windows' | 'linux'; url: string }
export interface GameVersion { id: string; type?: string; stable?: boolean; url?: string; sha1?: string; time?: string; releaseTime?: string; complianceLevel?: number; historicalSourceSnapshotId?: string; downloads?: GameDownload[] }
export interface LoaderVersion { id: string; maven?: string; url?: string; stable?: boolean; historicalSourceSnapshotId?: string; releasedAt?: string }
export interface Pair { gameVersion: string; loaderVersion: string; evidenceUrl: string; target?: BedrockTarget }
export type PairSupport = 'supported' | 'unsupported' | 'unknown';
export interface Catalog {
  schemaVersion: 1; gameId: 'minecraft-java' | 'minecraft-bedrock'; provider: string; coverage?: BedrockCoverage;
  latest?: { release: string; snapshot: string };
  gameVersions: GameVersion[] | null; loaderVersions: LoaderVersion[] | null;
  compatibility: { status: 'known' | 'partial' | 'unknown'; pairs: Pair[] | null };
}
/** Convenience view: nil Go slices become empty arrays without changing raw bytes. */
export interface NormalizedCatalog extends Omit<Catalog, 'gameVersions' | 'loaderVersions' | 'compatibility'> {
  gameVersions: GameVersion[]; loaderVersions: LoaderVersion[];
  compatibility: { status: 'known' | 'partial' | 'unknown'; pairs: Pair[] };
}
export type CatalogHandle = DeepReadonly<NormalizedCatalog> & {
  check_pair(game_version: string, loader_version: string): PairSupport;
  check_pair_for_target(game_version: string, loader_version: string, target: BedrockTarget): PairSupport;
};
export interface ResourceComponent {
  game_id: string; kind: string; loader: string; id?: string; version?: string; display_name?: string;
  environment?: string; scope: string; descriptor_path: string; descriptor_sha256: string;
  constraints: Record<string, JsonValue> | null; metadata?: Record<string, JsonValue>; dependencies: JsonValue; structure?: string[];
}
export interface ResourceDescriptor { path: string; sha256: string; format: string; raw?: JsonValue }
export interface ResourceDiagnostic { code: string; severity: string; descriptor_path?: string; message: string }
/** Unknown upstream declarations remain JSON; they are not executable instructions. */
export interface ResourceReport {
  schema_version: 1; document_type: 'resource_report'; input_sha256: string; input_size: number;
  status: string; components: ResourceComponent[] | null; descriptors: ResourceDescriptor[] | null; diagnostics: ResourceDiagnostic[] | null;
  [key: string]: unknown;
}
export interface Download { id: string; url?: string; path?: string; sha1?: string; sha256?: string; sha512?: string; size?: number }
export interface Library {
  name: string; repository_url?: string; artifact?: Download; classifiers?: Record<string, Download>;
  rules?: JsonValue; natives?: JsonValue; extract?: JsonValue; raw: JsonValue;
}
export interface Installer {
  format: string; spec?: number; minecraft: string; version: string; input_sha256: string; input_size: number;
  execution_required: boolean; processors: JsonValue[] | null; data?: JsonValue; libraries: Library[] | null;
  raw_profile: JsonValue; embedded_files?: string[];
}
export interface InstallationPlan {
  schema_version: 1; document_type: 'installation_plan'; game_id: string; game_version: string;
  loader: string; loader_version?: string; side: string; target: { os?: string; arch?: string };
  status: string; java: { major_version?: number; component?: string };
  launch: { mode: string; main_class?: string; inherits_from?: string; game_arguments: JsonValue[] | null; jvm_arguments: JsonValue[] | null; legacy_arguments?: string; jar?: string };
  downloads: Download[] | null; libraries: Library[] | null; asset_index?: JsonValue; logging?: JsonValue;
  profiles: { kind: string; data: JsonValue }[] | null; installer?: Installer;
  sources: { url: string; sha256: string; sha1?: string; sha1_verified?: boolean }[] | null;
  diagnostics: { code: string; field?: string }[] | null;
  [key: string]: unknown;
}
