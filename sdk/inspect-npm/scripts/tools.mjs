import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { dirname,join } from 'node:path';
export const root=fileURLToPath(new URL('..',import.meta.url));
export function run(command,args,cwd=root,env={}){
 if(command==='pnpm' && process.platform==='win32'){
  command=process.execPath;args=[join(process.env.APPDATA,'npm/node_modules/pnpm/bin/pnpm.cjs'),...args];
 }
 const result=spawnSync(command,args,{cwd,env:{...process.env,...env},encoding:'utf8',windowsHide:true,maxBuffer:16*1024*1024});
 if(result.error)throw result.error;
 if(result.status!==0)throw new Error(`${command} ${args.join(' ')} failed\n${result.stdout}\n${result.stderr}`);
 return result.stdout;
}
