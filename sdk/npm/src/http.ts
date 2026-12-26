export async function sha256(bytes: Uint8Array<ArrayBuffer>): Promise<string> {
  const hash = await globalThis.crypto.subtle.digest('SHA-256', bytes);
  return Array.from(new Uint8Array(hash), b => b.toString(16).padStart(2, '0')).join('');
}

/** The source origin is caller-trusted; paths are always constructed internally. */
export function source_origin(base_url: string): string {
  // URL normalizes dot segments and backslashes; reject them before parsing.
  if (!/^https?:\/\/[^/?#\\\s]+\/?$/i.test(base_url)) throw new Error('invalid base_url: expected an HTTP(S) origin');
  const url = new URL(base_url);
  if (!['https:', 'http:'].includes(url.protocol) || url.username || url.password || url.search || url.hash || url.pathname !== '/') {
    throw new Error('invalid base_url: expected an HTTP(S) origin');
  }
  return url.origin;
}

export async function read_bytes(fetch_impl: typeof fetch, url: string, limit: number, signal?: AbortSignal): Promise<Uint8Array<ArrayBuffer>> {
  signal?.throwIfAborted();
  const response = await fetch_impl(url, { method: 'GET', redirect: 'error', credentials: 'omit', ...(signal ? { signal } : {}) });
  // Check even injected fetch implementations that ignore redirect:error.
  if (!response.ok || response.redirected || (response.url && response.url !== url)) {
    await response.body?.cancel();
    throw new Error(`HTTP response rejected (${response.status}); redirects are forbidden`);
  }
  // Fetch exposes decoded body bytes, while Content-Length may still describe
  // gzip/br transfer bytes. Enforce budgets only against the stream we verify.
  if (!response.body) return new Uint8Array(0);
  const reader = response.body.getReader();
  const chunks: Uint8Array[] = [];
  let size = 0;
  const abort = () => { void reader.cancel(signal?.reason).catch(() => {}); };
  signal?.addEventListener('abort', abort, { once: true });
  try {
    for (;;) {
      signal?.throwIfAborted();
      const { done, value } = await reader.read();
      signal?.throwIfAborted();
      if (done) break;
      size += value.byteLength;
      if (size > limit) throw new Error('response size limit exceeded');
      chunks.push(value);
    }
    const bytes = new Uint8Array(size);
    let offset = 0;
    for (const chunk of chunks) { bytes.set(chunk, offset); offset += chunk.byteLength; }
    return bytes;
  } catch (error) {
    await reader.cancel().catch(() => {});
    throw error;
  } finally {
    signal?.removeEventListener('abort', abort);
    reader.releaseLock();
  }
}
