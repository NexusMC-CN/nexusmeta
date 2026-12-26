import assert from 'node:assert/strict';
import test from 'node:test';
import {spawnSync} from 'node:child_process';
import {mkdtempSync,readFileSync,writeFileSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve,dirname} from 'node:path';
import {fileURLToPath,pathToFileURL} from 'node:url';

// A real module host and real worker must accept stdin/eval flags without losing preloads.
test('stdin and eval module hosts preserve worker-compatible execution arguments',()=>{
 const directory=mkdtempSync(join(tmpdir(),'nexusmeta-module-host-'));
 const api=new URL('../dist/index.js',import.meta.url).href;
 try{
  const marker=join(directory,'worker-args.json');
  const preload=join(directory,'preload.mjs');
  writeFileSync(preload,`import {isMainThread} from 'node:worker_threads'; import{writeFileSync}from'node:fs'; if(!isMainThread)writeFileSync(${JSON.stringify(marker)},JSON.stringify(process.execArgv));`);
  const source=`import {inspect_resource_bytes} from ${JSON.stringify(api)};const report=await inspect_resource_bytes(new TextEncoder().encode('{"schemaVersion":1,"id":"host","version":"1.0"}'),{file_name:'fabric.mod.json'});console.log(report.components[0].id);`;
  for(const mode of ['stdin','eval','eval-with-heap-option','eval-with-process-option']){
   const flags=['--import',pathToFileURL(preload).href,'--conditions=nexusmeta-consumer'];
   if(mode==='eval-with-heap-option')flags.push('--max-old-space-size=4096');
   if(mode==='eval-with-process-option')flags.push('--title=nexusmeta-inspect-consumer');
   flags.push(...(mode==='stdin'?['--input-type=module']:['--input-type','module','--eval',source]));
   const result=spawnSync(process.execPath,flags,{cwd:directory,input:mode==='stdin'?source:undefined,encoding:'utf8',windowsHide:true,timeout:15000});
   assert.equal(result.status,0,result.stderr);assert.equal(result.stdout.trim(),'host');
   const args=JSON.parse(readFileSync(marker,'utf8'));
   assert.ok(args.includes('--import'),'worker preload was not inherited');
   assert.ok(args.includes('--conditions=nexusmeta-consumer'),'compatible worker arguments were discarded');
  }
 }finally{
  if(dirname(resolve(directory))!==resolve(tmpdir()))throw new Error('Unexpected temporary path');
  rmSync(directory,{recursive:true,force:true});
 }
});
