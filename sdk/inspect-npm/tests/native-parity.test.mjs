import assert from 'node:assert/strict';
import test from 'node:test';
import { resolve } from 'node:path';
import {root,run} from '../scripts/tools.mjs';
import { inspect_resource_bytes } from '../dist/index.js';
// Detects schema drift and lost nested/multiple components across the actual Wasm ABI.
test('same bytes produce identical native and Wasm reports for descriptor/container fixtures',async()=>{
 const fixtures=JSON.parse(run('go',['run','./cmd/resource-wasm/testdata/native.go'],resolve(root,'../inspect-go')));
 for(const fixture of fixtures){
  const report=await inspect_resource_bytes(new Uint8Array(Buffer.from(fixture.bytes,'base64')),{file_name:fixture.name});
  assert.deepEqual(report,fixture.report,fixture.name);
 }
 const mixed=fixtures.find(f=>f.name==='mixed.jar');assert.equal(mixed.report.components.length,3);
 assert.equal(mixed.report.components.find(c=>c.kind==='java_pack').scope,'embedded');
 assert.equal(fixtures.find(f=>f.name==='sample-shader.zip').report.components[0].kind,'shader_pack');
 assert.equal(fixtures.find(f=>f.name==='java-world.zip').report.components[0].game_id,'minecraft-java');
 assert.equal(fixtures.find(f=>f.name==='bedrock-world.mcworld').report.components[0].game_id,'minecraft-bedrock');
 assert.equal(fixtures.find(f=>f.name==='world-template.mctemplate').report.components[0].kind,'world_template');
 assert.equal(fixtures.find(f=>f.name==='worlds.mcaddon').report.components[0].kind,'world');
 for (const [name,loader] of [['velocity.jar','velocity'],['nukkit.jar','nukkit'],['levi.mcmod','levilamina'],['endstone-sample-1.0.0-py3-none-any.whl','endstone'],['pmmp.phar','pmmp']]) {
  const fixture=fixtures.find(f=>f.name===name);assert.equal(fixture.report.components[0].loader,loader,name);
 }
});
