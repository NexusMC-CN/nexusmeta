import './assets/wasm_exec.js';
import { runInspection } from './worker-runtime.js';
const scope = globalThis as unknown as { onmessage: ((event: MessageEvent) => void) | null; postMessage(value: unknown): void };
scope.onmessage = event => {
  scope.onmessage = null;
  void runInspection(event.data, async () => {
    const response = await fetch(new URL('./assets/resource.wasm', import.meta.url));
    if (!response.ok) throw new Error('Wasm asset unavailable');
    return new Uint8Array(await response.arrayBuffer());
  }, response => scope.postMessage(response));
};
