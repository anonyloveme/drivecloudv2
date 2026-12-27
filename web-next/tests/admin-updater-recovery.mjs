// Deterministic controller regression tests for the actual Vue SFC. The API,
// clock, timer and session storage are synthetic. No browser, Docker or VPS
// credentials are required. Real-browser rendering is covered separately.
import assert from 'node:assert/strict'
import vm from 'node:vm'
import { readFile } from 'node:fs/promises'
import { parse } from '@vue/compiler-sfc'
import ts from 'typescript'
const sfc=await readFile(new URL('../src/features/settings/components/UpdateSection.vue',import.meta.url),'utf8')
const {descriptor,errors}=parse(sfc);assert.equal(errors.length,0)
const src=descriptor.scriptSetup.content.replace(/^import .*$/gm,'')
const js=ts.transpileModule(src,{compilerOptions:{target:ts.ScriptTarget.ES2022}}).outputText
const initial={version:'2.0.0',sequence:1},target={version:'2.0.1',sequence:2}
const candidate={...target,release_id:'drivecloud-v2-2-2.0.1',manifest_sha256:'a'.repeat(64),artifact_sha256:'b'.repeat(64),notes:['Fixture only']}
const view=(i=initial,tx=null,c=candidate)=>({installed:i,transaction:tx,candidate:c,can_apply:!!c})
const tx=(phase)=>({id:'a'.repeat(32),phase,target})
const fail=(status,error)=>Object.assign(new Error('fake'),{status,body:{error}})
const bag=new Map()
function harness(mode, seed=1000000){
 let now=seed,posts=0,clicked=0,server=view(),publicPhase=null
 const root={ref:v=>({value:v}),computed:f=>({get value(){return f()}}),
   useI18n:()=>({locale:{value:'vi'}}),onMounted:()=>{},onBeforeUnmount:()=>{},
   AbortSignal,clearTimeout(){},setTimeout(){return 1},Date:{now:()=>now},
   sessionStorage:{getItem:k=>bag.get(k),setItem:(k,v)=>bag.set(k,v),removeItem:k=>bag.delete(k)},
   fetch:async()=>({ok:!!publicPhase,headers:{get:()=>'application/json'},json:async()=>({maintenance:true,phase:publicPhase})}),
   api:{get:async(_url,_p,o)=>{assert.equal(o.redirect,'error');if(server instanceof Error)throw server;return server},
     post:async(url,body,o)=>{assert.equal(o.redirect,'error');if(url==='/api/update/check')return server;
       assert.equal(url,'/api/update/apply');assert.equal(o._csrfRetried,true);assert.equal(body.password,'fixture-only');posts++;
       if(mode==='csrf')throw fail(403,'csrf token invalid')
       if(mode==='not-sent')throw fail(503,'update_not_dispatched')
       if(mode==='expired')throw fail(401,'unauthorized')
       if(mode==='lost-after')clicked++
       throw fail(503,'update_result_unknown')
     }}}
 vm.runInNewContext(js+';globalThis.c={adopt,main,poll,password,unresolved,manualCheck,maintenance,monitoringMaintenance,waiting,view,error};',root)
 const c=root.c
 return {c,apply:async()=>{c.adopt(view());c.password.value='fixture-only';await c.main()},
  setServer:v=>server=v,setPhase:p=>publicPhase=p,advance:n=>now+=n,counts:()=>[posts,clicked]}
}
for(const [mode,code] of [['csrf','update_csrf_or_origin'],['not-sent','update_not_dispatched'],['expired','update_admin_session_required']]){
 bag.clear();const h=harness(mode);await h.apply();assert.equal(h.c.error.value,code);assert.equal(h.c.waiting.value,false);assert.equal(bag.size,0);assert.deepEqual(h.counts(),[1,0])
}
bag.clear();{
 const h=harness('lost-before');await h.apply();assert.equal(bag.size,1);assert.equal(h.c.waiting.value,true);await h.c.poll();assert.equal(h.c.manualCheck.value,false)
 h.advance(47000);await h.c.poll();assert.equal(h.c.manualCheck.value,true);await h.c.main();await h.c.poll();assert.deepEqual(h.counts(),[1,0]);assert.equal(h.c.unresolved.value,true)
}
bag.clear();{
 const h=harness('lost-after');await h.apply();h.setServer(fail(503,'maintenance'));h.setPhase('saving');await h.c.poll();assert.equal(h.c.maintenance.value,'saving')
 h.setPhase(null);await h.c.poll();assert.equal(h.c.maintenance.value,'');assert.equal(h.c.monitoringMaintenance.value,true);await h.c.main()
 h.setServer(view(initial,tx('complete'),null));await h.c.poll();assert.notEqual(h.c.view.value.transaction?.phase,'complete');assert.equal(h.c.unresolved.value,true)
 h.setServer(view(target,tx('complete'),null));await h.c.poll();assert.equal(h.c.view.value.transaction.phase,'complete');assert.equal(h.c.unresolved.value,false);assert.equal(bag.size,0);assert.deepEqual(h.counts(),[1,1])
}
console.log('PASS admin updater lost-before/lost-after, no retry, definitive CSRF/401/non-dispatch, phase freshness and confirmed completion')
