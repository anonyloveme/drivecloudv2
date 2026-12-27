// Non-executable dependency setup for offline release builds. npm ci runs with
// --ignore-scripts; only these five reviewed Vue 3 assets are materialized.
import * as fs from 'node:fs'
import * as path from 'node:path'
import { createHash } from 'node:crypto'
import { fileURLToPath } from 'node:url'
const root=path.dirname(path.dirname(fileURLToPath(import.meta.url)))
function check(c){if(!c)throw Error('Vue Office asset drift; abort, review lock and source')}
check(path.resolve(process.cwd())===root)
const lock=JSON.parse(fs.readFileSync(path.join(root,'package-lock.json'),'utf8')).packages
const pack=JSON.parse(fs.readFileSync(path.join(root,'package.json'),'utf8'))
check(!pack.scripts?.prebuild&&!pack.scripts?.postbuild&&/^3\./.test(lock?.['node_modules/vue']?.version))
function safe(p,dir){const s=fs.lstatSync(p);check(!s.isSymbolicLink()&&(dir?s.isDirectory():s.isFile()&&s.nlink===1));check(fs.realpathSync.native(p)===fs.realpathSync.native(path.dirname(p))+path.sep+path.basename(p))}
const sha=b=>createHash('sha256').update(b).digest('hex')
const mods={pptx:['1.0.1','9fcbc3e292e68b0b7cf24cbfca4d6c5bb1d320b0607853e76f90292eccd98acc'],docx:['1.6.3','8f90070aa7936d8b49d0df4f3516703558d5be6a80c58006d9af8658cc6a5c72','74513cf2b9649fb031115ade240b3e0623883e38104a79ccf81135c76faeb1f8'],excel:['1.7.14','6d324c26903986cc309e771ee0f444f0957e2542ae31fee616491bed35fab2a5','e73feae329a22115cd71b66e581f707508ea97a961d06af1cfda4533ffe262c3']}
for(const [n,[version,...pins]] of Object.entries(mods)){
 const rel='node_modules/@vue-office/'+n
 for(const p of ['node_modules','node_modules/@vue-office',rel,rel+'/lib',rel+'/lib/v3'])safe(path.join(root,p),true)
 const manifest=path.join(root,rel,'package.json');safe(manifest,false)
 const pkg=JSON.parse(fs.readFileSync(manifest,'utf8'))
 check(lock[rel]?.version===version&&pkg.version===version&&pkg.name==='@vue-office/'+n&&pkg.main==='lib/index.js'&&typeof lock[rel]?.integrity==='string'&&lock[rel].integrity.startsWith('sha512-'))
 for(const [i,file] of (n==='pptx'?['index.js']:['index.js','index.css']).entries()){
  const from=path.join(root,rel,'lib/v3',file),to=path.join(root,rel,'lib',file);safe(from,false);const raw=fs.readFileSync(from);check(sha(raw)===pins[i])
  let exists=true;try{fs.lstatSync(to)}catch(e){if(e.code!=='ENOENT')throw e;exists=false}
  if(!exists)fs.writeFileSync(to,raw,{flag:'wx',mode:0o644})
  safe(to,false);check(sha(fs.readFileSync(to))===pins[i])
 }
}
console.log('Verified five Vue 3 Office entrypoints without executing package lifecycle scripts.')
