import assert from 'node:assert/strict';
import test from 'node:test';
import { createHash } from 'node:crypto';
import { inspect_resource_bytes } from '../dist/index.js';
const bytes = new TextEncoder().encode('{"schemaVersion":1,"id":"example","version":"1.0","depends":{"minecraft":">=1.20"}}');
// Detects lost original bytes, parser substitutions, and transfer of caller buffers.
test('Fabric report preserves bytes and declared constraints',async()=>{
 const input=bytes.slice();
 const report=await inspect_resource_bytes(input,{file_name:'fabric.mod.json'});
 assert.equal(report.document_type,'resource_report');assert.equal(report.schema_version,1);
 assert.equal(report.input_size,bytes.length);assert.equal(report.input_sha256,createHash('sha256').update(bytes).digest('hex'));
 assert.equal(report.status,'complete');assert.equal(report.components[0].id,'example');
 assert.equal(report.components[0].constraints.game_version,'>=1.20');assert.deepEqual(input,bytes);
});
test('invalid, unrecognized and partial are ordinary reports',async()=>{
 for(const [file_name,text,status] of [
  ['fabric.mod.json','{','invalid'],['readme.txt','hello','unrecognized'],
  ['pack.mcmeta','{"pack":{"pack_format":15,"description":"Example"}}','partial']]){
   const report=await inspect_resource_bytes(new TextEncoder().encode(text),{file_name});assert.equal(report.status,status);
 }
});
test('invalid calls and bridge size limits have stable codes',async()=>{
 for(const [input,options,code] of [
 [[],{file_name:'x'},'INVALID_INPUT'],[bytes,{},'INVALID_INPUT'],[bytes,{file_name:'../x'},'INVALID_INPUT'],
 [bytes,{file_name:'x',timeout_ms:0},'INVALID_INPUT'],[bytes,{file_name:'x',timeout_ms:120001},'INVALID_INPUT'],
 [bytes,{file_name:'x',signal:{}},'INVALID_INPUT'],[new Uint8Array(64*1024*1024+1),{file_name:'x'},'INPUT_TOO_LARGE'],
 [bytes,{file_name:'sample.jar'},'INVALID_INPUT']]){
 await assert.rejects(inspect_resource_bytes(input,options),{code});
 }
});
test('abort and timeout settle then permit subsequent inspections',async()=>{
 const pre=new AbortController();pre.abort();await assert.rejects(inspect_resource_bytes(bytes,{file_name:'fabric.mod.json',signal:pre.signal}),{code:'CANCELLED'});
 const controller=new AbortController();const operation=inspect_resource_bytes(bytes,{file_name:'fabric.mod.json',signal:controller.signal});
 setTimeout(()=>controller.abort(),5);await assert.rejects(operation,{code:'CANCELLED'});
 await assert.rejects(inspect_resource_bytes(bytes,{file_name:'fabric.mod.json',timeout_ms:1}),{code:'TIMEOUT'});
 assert.equal((await inspect_resource_bytes(bytes,{file_name:'fabric.mod.json'})).status,'complete');
});
test('concurrent calls retain independent metadata',async()=>{
 const reports=await Promise.all(['one','two','three'].map(id=>inspect_resource_bytes(new TextEncoder().encode(JSON.stringify({schemaVersion:1,id,version:'1.0'})),{file_name:'fabric.mod.json'})));
 assert.deepEqual(reports.map(r=>r.components[0].id),['one','two','three']);
});
