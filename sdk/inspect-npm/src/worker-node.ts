import { parentPort } from 'node:worker_threads';
import { readFile } from 'node:fs/promises';
import './assets/wasm_exec.js';
import { runInspection } from './worker-runtime.js';
if (!parentPort) throw new Error('Worker required');
parentPort.once('message', request => void runInspection(request, async () => new Uint8Array(await readFile(new URL('./assets/resource.wasm', import.meta.url))), response => parentPort!.postMessage(response)));
