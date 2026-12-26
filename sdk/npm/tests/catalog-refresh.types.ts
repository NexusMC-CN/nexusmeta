import type { Manifest, RefreshRun } from '../src/protocol.js';

declare const manifest: Manifest;
const refresh: RefreshRun | undefined = manifest.catalogRefresh;
if (refresh) {
  const mode: 'publish' | 'sync' | 'sync-partial' = refresh.mode;
  const startedAt: string = refresh.startedAt;
  const completedAt: string = refresh.completedAt;
  const selectedProviders: string[] = refresh.selectedProviders;
  const failedProviders: string[] | undefined = refresh.failedProviders;
  void [mode, startedAt, completedAt, selectedProviders, failedProviders];
}
