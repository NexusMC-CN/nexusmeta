import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { readFile } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import { resolve,join,relative,sep,isAbsolute } from 'node:path';
import { pathToFileURL } from 'node:url';
import { chromium } from 'playwright';
import {root} from './tools.mjs';

export async function checkBrowser(directory=root){
 const executablePath=process.env.NEXUSMETA_TEST_BROWSER??[
  'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
  'C:/Program Files/Microsoft/Edge/Application/msedge.exe',
  'C:/Program Files/Google/Chrome/Application/chrome.exe',
 ].find(existsSync);
 const assets=new Set();
 const server=createServer(async(req,res)=>{
  try{
   const path=new URL(req.url,'http://localhost').pathname;
   if(path==='/'){res.setHeader('Content-Type','text/html');res.end('<!doctype html><title>NexusMeta consumer</title>');return;}
   const target=resolve(directory,'.'+decodeURIComponent(path));const rel=relative(directory,target);
   if(rel==='..'||rel.startsWith('..'+sep)||isAbsolute(rel)||!rel.startsWith('dist'+sep)){res.writeHead(404).end();return;}
   assets.add(path);res.setHeader('Content-Type',path.endsWith('.wasm')?'application/wasm':'text/javascript');res.end(await readFile(target));
  }catch{res.writeHead(404).end();}
 });
 await new Promise(done=>server.listen(0,'127.0.0.1',done));
 let browser;
 try{
  browser=await chromium.launch({executablePath,headless:true});
  const page=await browser.newPage();await page.goto(`http://127.0.0.1:${server.address().port}`);
  const result=await page.evaluate(async()=>{
   const check=(ok,name)=>{if(!ok)throw new Error(name);};
   const NativeWorker=Worker;const active=new Set();let created=0;
   globalThis.Worker=class extends NativeWorker{
    constructor(...args){super(...args);active.add(this);created++;}
    terminate(){active.delete(this);super.terminate();}
   };
   const api=await import('/dist/index.js');check(created===0,'import created worker');check(globalThis.Go===undefined,'Go leaked into page');
   const bytes=new TextEncoder().encode('{"schemaVersion":1,"id":"browser","version":"1.0"}');
   const before=Array.from(bytes);
   const report=await api.inspect_resource_bytes(bytes,{file_name:'metadata/fabric.mod.json'});
   check(report.components[0].id==='browser'&&report.status==='complete','browser report');
   check(report.components[0].descriptor_path==='fabric.mod.json','relative filename basename');
   check(report.input_size===bytes.length,'input size');check(JSON.stringify(before)===JSON.stringify(Array.from(bytes)),'caller buffer changed');
   check(active.size===0,'completed worker remained');
   const expectCode=async(op,code)=>{try{await op;}catch(e){check(e.code===code,`expected ${code}, got ${e.code}`);return;}throw new Error('missing rejection '+code);};
   const abort=new AbortController();const pending=api.inspect_resource_bytes(bytes,{file_name:'fabric.mod.json',signal:abort.signal});abort.abort();
   await expectCode(pending,'CANCELLED');check(active.size===0,'cancelled worker remained');
   await expectCode(api.inspect_resource_bytes(bytes,{file_name:'fabric.mod.json',timeout_ms:1}),'TIMEOUT');check(active.size===0,'timed out worker remained');
   await expectCode(api.inspect_resource_bytes(new Uint8Array(64*1024*1024+1),{file_name:'big.jar'}),'INPUT_TOO_LARGE');check(active.size===0,'oversize spawned worker');
   for(const [name,text,status] of [['fabric.mod.json','{','invalid'],['readme.txt','hello','unrecognized'],['pack.mcmeta','{"pack":{"pack_format":15,"description":"example"}}','partial']]){
    const r=await api.inspect_resource_bytes(new TextEncoder().encode(text),{file_name:name});check(r.status===status,status+' was not ordinary report');check(active.size===0,'status worker remained');
   }
   return {status:'pass',created_workers:created,remaining_workers:active.size};
  });
  assert.equal(result.status,'pass');assert.ok(assets.has('/dist/assets/resource.wasm'));
  return {...result,browser:browser.version(),assets:[...assets].sort()};
 }finally{await browser?.close();server.closeAllConnections();await new Promise(done=>server.close(done));}
}
if(process.argv[1]&&import.meta.url===pathToFileURL(resolve(process.argv[1])).href)console.log(JSON.stringify(await checkBrowser(),null,2));
