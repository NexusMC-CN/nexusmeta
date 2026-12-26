import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { checkBrowser } from './browser-check.mjs';
import { nullable_wire_usage, publisher_fixture } from '../tests/publisher-fixture.mjs';
import { packConsumer } from './shared/pack-harness.mjs';

const root = fileURLToPath(new URL('..', import.meta.url));
const require = createRequire(import.meta.url);
const manifest = JSON.parse(readFileSync(join(root, 'package.json'), 'utf8'));

await packConsumer({
  root,
  prefix: 'nexusmeta-client-consumer-',
  tarball: 'client.tgz',
  variant: 'cli',
  assertFiles(files) {
    const expected = ['package.json', 'README.md'];
    for (const module of ['index', 'protocol', 'http', 'validation']) expected.push(`dist/${module}.js`, `dist/${module}.d.ts`);
    assert.deepEqual(files, expected.sort(), 'only compiled runtime, declarations and documentation may ship');
    assert.equal(Object.keys(manifest.dependencies ?? {}).length, 0);
  },
  consumerManifest: { name: 'snapshot-consumer', private: true, type: 'module', packageManager: manifest.packageManager, dependencies: { [manifest.name]: 'file:./client.tgz' } },
  install: 'offline-frozen',
  guardMessage: 'Unexpected temporary path',
  async verify({ temporary, files, run }) {
    const usage = `import { open_snapshot, type Snapshot, type Catalog, type DeepReadonly, type ResourceReport, type InstallationPlan, type JsonValue } from '${manifest.name}';
    const snapshot: Snapshot = await open_snapshot({base_url:'http://localhost', fetch_impl:fetch});
    const loaded = await snapshot.get_catalog('fabric');
    const catalog: DeepReadonly<Catalog> = loaded;
    const wire: Catalog = {schemaVersion:1,gameId:'minecraft-java',provider:'minecraft',gameVersions:null,loaderVersions:null,compatibility:{status:'unknown',pairs:null}};
    const count: number = loaded.gameVersions.length + loaded.loaderVersions.length + loaded.compatibility.pairs.length;
    const report: ResourceReport = await snapshot.get_resource_report(snapshot.list_resource_reports()[0]!);
    const plan: InstallationPlan = await snapshot.get_installation_plan(snapshot.list_installation_plans()[0]!);
    const declaration: JsonValue = (plan.profiles ?? [])[0]!.data;
    console.log(catalog.provider, report.components, declaration, count, wire);
    // @ts-expect-error IDs are strings.
    snapshot.get_resource_report(1);
    // @ts-expect-error Read-only manifest protects the pinned snapshot.
    snapshot.manifest.files.push({});
  `;
    writeFileSync(join(temporary, 'consumer.mts'), usage);
    writeFileSync(join(temporary, 'bundler.ts'), usage);
    writeFileSync(join(temporary, 'nullable.mts'), nullable_wire_usage(manifest.name));
    const compiler = require.resolve('typescript/bin/tsc');
    const flags = ['--noEmit', '--strict', '--target', 'ES2022', '--lib', 'ES2022,DOM,DOM.Iterable', '--skipLibCheck', 'false'];
    run(process.execPath, [compiler, ...flags, '--module', 'NodeNext', '--moduleResolution', 'NodeNext', 'consumer.mts', 'nullable.mts'], temporary);
    run(process.execPath, [compiler, ...flags, '--module', 'ESNext', '--moduleResolution', 'Bundler', 'bundler.ts', 'nullable.mts'], temporary);
    const published = publisher_fixture();
    const origin = 'https://metadata.example';
    const prefix = `${origin}/v1/snapshots/${published.id}/`;
    const runtime_routes = [
      [`${origin}/v1/index.json`, published.index.toString('utf8')],
      [`${prefix}manifest.json`, published.manifest.toString('utf8')],
      ...published.files.map(file => [`${prefix}${file.path}`, published.bodies.get(file.path).toString('utf8')]),
    ];
    writeFileSync(join(temporary, 'consumer.mjs'), `
    import assert from 'node:assert/strict';
    // Import is safe without fetch, crypto or DOM (SSR module evaluation).
    const saved_fetch = globalThis.fetch;
    globalThis.fetch = () => {throw Error('import I/O');};
    const {open_snapshot} = await import('${manifest.name}');
    globalThis.fetch = saved_fetch;
    const routes = new Map(${JSON.stringify(runtime_routes)});
    const snapshot = await open_snapshot({base_url:'https://metadata.example',fetch_impl:async (url,init)=>{assert.equal(init.redirect,'error');if(!routes.has(url))throw Error('unexpected URL');return new Response(routes.get(url));}});
    assert.equal(snapshot.snapshot_id,${JSON.stringify(published.id)});
    assert.equal(snapshot.list_resource_reports().length,1);
    const plan = await snapshot.get_installation_plan(snapshot.list_installation_plans()[0]);
    assert.equal(plan.launch.game_arguments,null);
    assert.equal(plan.launch.jvm_arguments,null);
    console.log('Installed Node ESM and DOM-free SSR import: pass');
  `);
    console.log(run(process.execPath, ['consumer.mjs'], temporary).trim());
    await checkBrowser(join(temporary, 'node_modules', ...manifest.name.split('/')));
    console.log(`Tarball ${files.length} files, offline frozen install, NodeNext and Bundler declarations: pass`);
  },
});