import { createHash } from 'node:crypto';
import { mkdirSync,readFileSync,writeFileSync,copyFileSync,rmSync } from 'node:fs';
import { createRequire } from 'node:module';
import { join,resolve,dirname } from 'node:path';
import {root,run} from './tools.mjs';
const output=resolve(root,'dist');
if(dirname(output)!==resolve(root))throw new Error('Output must stay in package');
rmSync(output,{recursive:true,force:true});
const assets=join(output,'assets');mkdirSync(assets,{recursive:true});
const engine=resolve(root,'../inspect-go');
const environment=JSON.parse(run('go',['env','-json','GOROOT','GOVERSION'],engine));
if(environment.GOVERSION!=='go1.27.4')throw new Error('Build requires Go 1.27.4');
run('go',['mod','download'],engine);run('go',['mod','verify'],engine);
run('go',['build','-trimpath','-buildvcs=false','-ldflags=-s -w','-o',join(assets,'resource.wasm'),'./cmd/resource-wasm'],engine,{GOOS:'js',GOARCH:'wasm',CGO_ENABLED:'0'});
copyFileSync(join(environment.GOROOT,'lib/wasm/wasm_exec.js'),join(assets,'wasm_exec.js'));
copyFileSync(join(environment.GOROOT,'LICENSE'),join(assets,'GO-LICENSE.txt'));
copyFileSync(join(root,'licenses/APACHE-2.0.txt'),join(assets,'APACHE-2.0.txt'));
const dependencies=[];
for(const [name,licenseFile] of [['github.com/pelletier/go-toml/v2','TOML-LICENSE.txt'],['go.yaml.in/yaml/v3','YAML-LICENSE.txt']]){
 const module=JSON.parse(run('go',['list','-m','-json',name],engine));
 copyFileSync(join(module.Dir,'LICENSE'),join(assets,licenseFile));
 const dependency={name,version:module.Version,license_file:licenseFile};
 if(name==='go.yaml.in/yaml/v3'){
  copyFileSync(join(module.Dir,'NOTICE'),join(assets,'YAML-NOTICE.txt'));
  dependency.notice_file='YAML-NOTICE.txt';
  dependency.apache_license_file='APACHE-2.0.txt';
 }
 dependencies.push(dependency);
}
const require=createRequire(import.meta.url);
run(process.execPath,[require.resolve('typescript/bin/tsc'),'-p',join(root,'tsconfig.json')]);
const sha256=path=>createHash('sha256').update(readFileSync(path)).digest('hex');
writeFileSync(join(assets,'build-info.json'),JSON.stringify({go_version:environment.GOVERSION,dependencies,wasm_sha256:sha256(join(assets,'resource.wasm')),runtime_sha256:sha256(join(assets,'wasm_exec.js'))},null,2)+'\n');
console.log(`Built ${readFileSync(join(assets,'resource.wasm')).byteLength} Wasm bytes with ${environment.GOVERSION}`);
