import {
  InspectError,
  max_input_bytes,
  type InspectOptions,
  type ResourceReport,
  type WorkerResponse,
} from './types.js';

export { InspectError, max_input_bytes } from './types.js';
export type { InspectOptions, InspectErrorCode, ResourceReport, JsonValue } from './types.js';

type WorkerHandle = {
  postMessage(value: unknown, transfer: ArrayBuffer[]): void;
  terminate(): unknown;
};

/** Inspect local bytes in a disposable worker. The caller's buffer is never transferred. */
export async function inspect_resource_bytes(
  bytes: Uint8Array,
  options: InspectOptions,
): Promise<ResourceReport> {
  if (
    !(bytes instanceof Uint8Array) || !options ||
    typeof options.file_name !== 'string' ||
    options.file_name.length === 0 || options.file_name.length > 1024 ||
    (options.timeout_ms !== undefined && (
      !Number.isInteger(options.timeout_ms) || options.timeout_ms < 1 || options.timeout_ms > 120_000
    )) ||
    (options.signal !== undefined && !(options.signal instanceof AbortSignal))
  ) {
    throw new InspectError('INVALID_INPUT');
  }
  if (bytes.byteLength > max_input_bytes) throw new InspectError('INPUT_TOO_LARGE');
  if (options.signal?.aborted) throw new InspectError('CANCELLED');

  const { file_name, signal } = options;
  const timeout = options.timeout_ms ?? 30_000;
  return new Promise((resolve, reject) => {
    let worker: WorkerHandle | undefined;
    let settled = false;
    const finish = (error?: InspectError, report?: ResourceReport) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      signal?.removeEventListener('abort', abort);
      // Node terminate resolves only once the thread has actually stopped.
      Promise.resolve(worker?.terminate()).then(() => {
        if (error) reject(error);
        else resolve(report!);
      }, () => reject(error ?? new InspectError('RUNTIME_ERROR')));
    };
    const abort = () => finish(new InspectError('CANCELLED'));
    const timer = setTimeout(() => finish(new InspectError('TIMEOUT')), timeout);
    signal?.addEventListener('abort', abort, { once: true });
    if (signal?.aborted) {
      abort();
      return;
    }
    const receive = (response: WorkerResponse) => {
      if (response?.error) finish(new InspectError(response.error));
      else if (response?.report?.document_type === 'resource_report') finish(undefined, response.report);
      else finish(new InspectError('RUNTIME_ERROR'));
    };
    void (async () => {
      try {
        // Lazy import keeps importing the public package free from I/O and DOM access.
        if (typeof process !== 'undefined' && process.versions?.node) {
          const { Worker } = await import('node:worker_threads');
          if (settled) return;
          const workerURL = new URL('./worker-node.js', import.meta.url);
          const hasInputType = process.execArgv.some(
            argument => argument === '--input-type' || argument.startsWith('--input-type='),
          );
          // A data: module accepts stdin/eval hosts' input-type flag. Leave execArgv
          // unset so Node applies its own inheritance rules: an explicit copy also
          // rejects valid host V8/process flags such as max-old-space-size or title.
          const entryURL = hasInputType
            ? new URL('data:text/javascript,' + encodeURIComponent(`import ${JSON.stringify(workerURL.href)};`))
            : workerURL;
          const nodeWorker = new Worker(entryURL);
          worker = nodeWorker;
          nodeWorker.on('message', receive);
          nodeWorker.on('error', () => finish(new InspectError('RUNTIME_ERROR')));
          nodeWorker.on('exit', () => {
            if (!settled) finish(new InspectError('RUNTIME_ERROR'));
          });
        } else {
          const browserWorker = new Worker(new URL('./worker-browser.js', import.meta.url), { type: 'module' });
          worker = browserWorker;
          browserWorker.onmessage = event => receive(event.data);
          browserWorker.onerror = () => finish(new InspectError('RUNTIME_ERROR'));
          browserWorker.onmessageerror = () => finish(new InspectError('RUNTIME_ERROR'));
        }
        // Recheck after asynchronous setup, immediately before allocating the copy.
        const inputSize = bytes.byteLength;
        if (inputSize > max_input_bytes) {
          finish(new InspectError('INPUT_TOO_LARGE'));
          return;
        }
        const owned = new Uint8Array(inputSize);
        owned.set(bytes);
        worker.postMessage({ bytes: owned, file_name }, [owned.buffer]);
      } catch {
        finish(new InspectError('RUNTIME_ERROR'));
      }
    })();
  });
}
