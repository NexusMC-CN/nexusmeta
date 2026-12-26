import { createHash } from 'node:crypto';
import { createServer } from 'node:http';
export const hash = bytes => createHash('sha256').update(bytes).digest('hex');
export const json = value => Buffer.from(JSON.stringify(value));
export function fixture(entries = [['sources/fixture/0.json', Buffer.from('{}')]], mutate = m => m) {
  const bodies = new Map();
  const files = entries.map(([path, value, extra = {}]) => {
    const body = value instanceof Uint8Array ? value : json(value);
    const sha256 = hash(body);
    path = path.replace('{id}', sha256);
    bodies.set(path, body);
    return { path, sha256, size: body.length, contentType: 'application/json', provider: '', ...extra };
  });
  const manifest = json(mutate({ schemaVersion: 1, createdAt: '2026-10-31T00:00:00Z', files }));
  const id = hash(manifest);
  const index = json({ schemaVersion: 1, snapshotId: id, manifestUrl: `/v1/snapshots/${id}/manifest.json`, publishedAt: '2026-10-31T00:00:00Z' });
  return { id, index, manifest, bodies, files };
}
export const catalog = status => ({ schemaVersion: 1, gameId: 'minecraft-java', provider: 'fabric', gameVersions: [{ id: '1.20.1' }, { id: '1.21' }], loaderVersions: [{ id: '0.16' }, { id: '0.17' }], compatibility: { status, pairs: status === 'unknown' ? [] : [{ gameVersion: '1.20.1', loaderVersion: '0.16', evidenceUrl: 'https://meta.fabricmc.net/v2/versions/loader/1.20.1' }] } });
export async function serve(t, initial) {
  let current = initial;
  const snapshots = new Map([[initial.id, initial]]);
  const overrides = new Map();
  const requests = [];
  const server = createServer((req, res) => {
    requests.push(req.url);
    const override = overrides.get(req.url);
    if (override) { res.writeHead(override.status ?? 200, override.headers ?? {}); res.end(override.body); return; }
    if (req.url === '/v1/index.json') { res.end(current.index); return; }
    const match = req.url.match(/^\/v1\/snapshots\/([^/]+)\/(.+)$/);
    const snapshot = snapshots.get(match?.[1]);
    const body = match?.[2] === 'manifest.json' ? snapshot?.manifest : snapshot?.bodies.get(match?.[2]);
    if (!body) { res.writeHead(404); res.end(); return; }
    res.end(body);
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  t.after(() => new Promise(resolve => { server.close(resolve); server.closeAllConnections(); }));
  return { base_url: `http://127.0.0.1:${server.address().port}`, overrides, requests, switch_to(next) { current = next; snapshots.set(next.id, next); } };
}
