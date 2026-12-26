import assert from 'node:assert/strict';
import {mkdtempSync,readFileSync,writeFileSync,rmSync} from 'node:fs';
import {createHash} from 'node:crypto';
import {createRequire} from 'node:module';
import {tmpdir} from 'node:os';
import {resolve,dirname,join,basename} from 'node:path';
import {root,run} from './tools.mjs';
import {checkBrowser} from './browser-check.mjs';
const temporary=mkdtempSync(join(tmpdir(),'nexusmeta-inspect-consumer-'));
try{
 const archive=join(temporary,'inspect.tgz');
 const packed=JSON.parse(run('pnpm',['--config.ignore-scripts=true','pack','--json','--out',archive]));
 const files=(Array.isArray(packed)?packed[0]:packed).files.map(f=>f.path);
 for(const path of ['README.md','THIRD_PARTY_NOTICES.md','dist/index.js','dist/index.d.ts','dist/worker-node.js','dist/worker-browser.js','dist/assets/resource.wasm','dist/assets/wasm_exec.js','dist/assets/build-info.json','dist/assets/GO-LICENSE.txt','dist/assets/TOML-LICENSE.txt','dist/assets/YAML-LICENSE.txt','dist/assets/YAML-NOTICE.txt','dist/assets/APACHE-2.0.txt'])assert.ok(files.includes(path),'missing '+path);
 assert.ok(files.every(f=>f==='package.json'||f==='README.md'||f==='THIRD_PARTY_NOTICES.md'||f.startsWith('dist/')),'unexpected source files');
 writeFileSync(join(temporary,'package.json'),JSON.stringify({private:true,type:'module',packageManager:'pnpm@11.25.0',dependencies:{'@nexusmc-cn/nexusmeta-inspect':'file:./inspect.tgz'}}));
 writeFileSync(join(temporary,'pnpm-workspace.yaml'),'packages: []\n');
 run('pnpm',['install','--offline','--ignore-scripts'],temporary);
 const installed=join(temporary,'node_modules/@nexusmc-cn/nexusmeta-inspect');
 const info=JSON.parse(readFileSync(join(installed,'dist/assets/build-info.json'),'utf8'));
 const hash=p=>createHash('sha256').update(readFileSync(join(installed,p))).digest('hex');
 assert.equal(hash('dist/assets/resource.wasm'),info.wasm_sha256);assert.equal(hash('dist/assets/wasm_exec.js'),info.runtime_sha256);
 // Verify delivered license contents, including the complete Apache appendix and
 // the pinned upstream NOTICE; allow checkout line endings without altering text.
 const licenseHash=name=>createHash('sha256').update(readFileSync(join(installed,'dist/assets',name),'utf8').replace(/\r\n/g,'\n')).digest('hex');
 assert.equal(licenseHash('APACHE-2.0.txt'),'cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30');
 assert.equal(licenseHash('YAML-NOTICE.txt'),'f6c2dd3a67b576eafb89b80200b8b1627230bf3821a0c14cb99a22ac19107d00');
 writeFileSync(join(temporary,'consumer.mjs'),`
 import assert from 'node:assert/strict';
 import {inspect_resource_bytes} from '@nexusmc-cn/nexusmeta-inspect';
 assert.equal(globalThis.Go,undefined);
 const r=await inspect_resource_bytes(new TextEncoder().encode('{"schemaVersion":1,"id":"packed","version":"1.0"}'),{file_name:'metadata/fabric.mod.json'});
 assert.equal(r.status,'complete');assert.equal(r.components[0].id,'packed');assert.equal(globalThis.Go,undefined);
 assert.equal(r.components[0].descriptor_path,'fabric.mod.json');
 `);
 // An empty PATH demonstrates no runtime Go compiler or executable dependency.
 run(process.execPath,['consumer.mjs'],temporary,{PATH:''});
 run(process.execPath,['--max-old-space-size=4096','--input-type=module','--eval',readFileSync(join(temporary,'consumer.mjs'),'utf8')],temporary,{PATH:''});
 writeFileSync(join(temporary,'consumer.mts'),`
 import {inspect_resource_bytes,InspectError,type ResourceReport,type InspectOptions} from '@nexusmc-cn/nexusmeta-inspect';
 const options:InspectOptions={file_name:'fabric.mod.json',signal:new AbortController().signal,timeout_ms:1000};
 const report:Promise<ResourceReport>=inspect_resource_bytes(new Uint8Array(),options);void report;void new InspectError('TIMEOUT');
 // @ts-expect-error Public options use snake_case.
 inspect_resource_bytes(new Uint8Array(),{fileName:'x'});
 `);
 const require=createRequire(import.meta.url);const tsc=require.resolve('typescript/bin/tsc');
 for(const [module,resolution]of [['NodeNext','NodeNext'],['ESNext','Bundler']])run(process.execPath,[tsc,'--noEmit','--strict','--target','ES2022','--lib','ES2022,DOM','--module',module,'--moduleResolution',resolution,'consumer.mts'],temporary);
 const browser=await checkBrowser(installed);
 console.log(JSON.stringify({status:'pass',tarball_bytes:readFileSync(archive).length,wasm_bytes:readFileSync(join(installed,'dist/assets/resource.wasm')).length,go_version:info.go_version,browser},null,2));
}finally{
 if(dirname(resolve(temporary))!==resolve(tmpdir())||!basename(temporary).startsWith('nexusmeta-inspect-consumer-'))throw new Error('Unexpected temporary path');
 rmSync(temporary,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}
