import { max_input_bytes, type WorkerRequest, type WorkerResponse } from './types.js';

declare global {
  var Go: new () => { importObject: WebAssembly.Imports; run(instance: WebAssembly.Instance): Promise<void> };
  var nexusmetaInspect: (bytes: Uint8Array, name: string) => string;
}

export async function runInspection(request: WorkerRequest, loadWasm: () => Promise<Uint8Array<ArrayBuffer>>, send: (response: WorkerResponse) => void): Promise<void> {
  try {
    if (!(request?.bytes instanceof Uint8Array) || typeof request.file_name !== 'string') { send({ error: 'INVALID_INPUT' }); return; }
    if (request.bytes.byteLength > max_input_bytes) { send({ error: 'INPUT_TOO_LARGE' }); return; }
    const wasm = await loadWasm();
    const go = new Go();
    const { instance } = await WebAssembly.instantiate(wasm, go.importObject);
    void go.run(instance).catch(() => send({ error: 'RUNTIME_ERROR' }));
    if (typeof globalThis.nexusmetaInspect !== 'function') throw new Error('Bridge unavailable');
    send(JSON.parse(globalThis.nexusmetaInspect(request.bytes, request.file_name)) as WorkerResponse);
  } catch { send({ error: 'RUNTIME_ERROR' }); }
}
