// Local-only QA adapter serving the actual built SPA without live credentials,
// Telegram, Docker or production data. Not included in the SPA build.
import { createServer } from 'node:http'
import { readFile,stat } from 'node:fs/promises'
import { resolve,extname,sep } from 'node:path'
const host='127.0.0.1',port=18239,origin='http://'+host+':'+port,root=resolve('dist')
const scenario=process.env.QA_UPDATER_SCENARIO||'lost-after'
if(!['lost-before','lost-after','csrf','false-complete'].includes(scenario))throw Error('invalid QA scenario')
let start=0,calls=0,checked=false
const candidate={release_id:'drivecloud-v2-2-2.0.1',manifest_sha256:'a'.repeat(64),artifact_sha256:'b'.repeat(64),version:'2.0.1',sequence:2,notes:['Fixture: clearer system status.']}
const current={version:'2.0.0',sequence:1},next={version:'2.0.1',sequence:2}
const mime={'.html':'text/html; charset=utf-8','.js':'application/javascript','.css':'text/css','.svg':'image/svg+xml','.woff2':'font/woff2'}
const server=createServer(async(req,res)=>{try{
 if(req.headers.host!==host+':'+port){res.writeHead(403).end();return}
 const u=new URL(req.url,origin);const p=u.pathname;const headers={'Cache-Control':'no-store','Content-Type':'application/json','Set-Cookie':'csrf_token=synthetic-csrf; Path=/; SameSite=Strict'}
 const json=(status,o)=>{res.writeHead(status,headers);res.end(JSON.stringify(o))}
 const age=start?Date.now()-start:0;const inMaintenance=start&&age<9000;const done=start&&age>=9000
 if(p==='/api/system/status'){json(200,{authorized:true,ready:true,running:true,setup_complete:true,authenticated:true,is_admin:true,admin_exists:true});return}
 if(p==='/api/settings/user'){json(200,{username:'test-admin',is_admin:true,theme:'system'});return}
 if(p==='/api/settings/admin'){json(200,{admin_username:'test-admin'});return}
 if(p==='/api/update/status'&&inMaintenance){json(503,{error:'maintenance'});return}
 if(p==='/.well-known/drivecloud-update-status'){if(inMaintenance&&age>=4500){json(503,{});return}json(inMaintenance?200:204,inMaintenance?{maintenance:true,phase:'saving'}:null);return}
 if(p.startsWith('/api/update/')){
  if(req.method==='POST'&&(req.headers.origin!==origin||req.headers['x-csrf-token']!=='synthetic-csrf')){json(403,{error:'update_csrf_or_origin'});return}
  if(p==='/api/update/check'&&req.method==='POST')checked=true
  if(p==='/api/update/apply'&&req.method==='POST'){let input='';for await(const chunk of req){input+=chunk;if(input.length>2048){json(400,{});return}};const sel=JSON.parse(input)
   if(sel.release_id!==candidate.release_id||sel.manifest_sha256!==candidate.manifest_sha256||sel.artifact_sha256!==candidate.artifact_sha256||sel.password!=='fixture-only'){json(403,{error:'update_reauth_denied'});return}
   calls++;if(scenario==='csrf'){json(403,{error:'csrf token invalid'});return}if(scenario==='lost-before'){json(503,{error:'update_result_unknown'});return}if(!start)start=Date.now();json(503,{error:'update_result_unknown'});return // deliberate lost acknowledgment; NO second mutation allowed.
  }
  json(200,{installed:done&&scenario!=='false-complete'?next:current,candidate:!start&&checked?candidate:null,transaction:start?{id:'a'.repeat(32),phase:done?'complete':'accepted',target:next}:null,can_apply:!start&&checked});return
 }
 if(p==='/qa-result'){json(200,{applyCalls:calls,complete:!!done});return}
 if(p.startsWith('/api/')){json(200,{});return}
 let file=p.startsWith('/assets/')?resolve(root,'.'+p):resolve(root,'index.html');if(!file.startsWith(root+sep)||!(await stat(file)).isFile()){json(404,{});return}
 res.writeHead(200,{'Content-Type':mime[extname(file)]||'application/octet-stream','Set-Cookie':headers['Set-Cookie']});res.end(await readFile(file))
 }catch{if(!res.headersSent)res.writeHead(404);res.end()}})
server.listen(port,host,()=>console.log('Isolated admin test SPA: '+origin+'/settings'));setTimeout(()=>server.close(),12*60*1000).unref()
