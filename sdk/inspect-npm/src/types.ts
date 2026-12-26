export type JsonValue = null | boolean | number | string | JsonValue[] | { [key: string]: JsonValue };
export interface ResourceReport {
  schema_version: 1;
  document_type: 'resource_report';
  input_sha256: string;
  input_size: number;
  status: 'complete' | 'partial' | 'invalid' | 'unrecognized';
  components: Array<{
    game_id: string; kind: string; loader: string; scope: string;
    id?: string; version?: string; display_name?: string; environment?: string;
    descriptor_path: string; descriptor_sha256: string;
    constraints: Record<string, JsonValue>; metadata?: Record<string, JsonValue>; dependencies: JsonValue; structure?: string[];
  }>;
  descriptors: Array<{ path: string; sha256: string; format: string; raw?: JsonValue }>;
  diagnostics: Array<{ code: string; severity: string; descriptor_path?: string; message: string }>;
}
export interface InspectOptions { file_name: string; signal?: AbortSignal; timeout_ms?: number }
export type InspectErrorCode = 'INVALID_INPUT' | 'INPUT_TOO_LARGE' | 'CANCELLED' | 'TIMEOUT' | 'RUNTIME_ERROR';
export class InspectError extends Error {
  constructor(public readonly code: InspectErrorCode) { super(code); this.name = 'InspectError'; }
}
export const max_input_bytes = 64 * 1024 * 1024;
export interface WorkerRequest { bytes: Uint8Array; file_name: string }
export type WorkerResponse = { report: ResourceReport; error?: never } | { error: InspectErrorCode; report?: never };
