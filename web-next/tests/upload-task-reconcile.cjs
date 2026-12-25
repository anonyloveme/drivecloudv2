const {test}=require('node:test')
const assert=require('node:assert/strict')
const fs=require('node:fs')
const path=require('node:path')
const ts=require('typescript')
const {parse}=require('@vue/compiler-sfc')
const root=path.join(__dirname,'..','src')
const source=fs.readFileSync(path.join(root,'features/upload/composables/useUploadQueue.ts'),'utf8')
const compiled=ts.transpileModule(source,{compilerOptions:{module:ts.ModuleKind.CommonJS,target:ts.ScriptTarget.ES2020}}).outputText

function pureModule(rel, resolver=()=>{throw Error("unexpected pure require")}) {
  const src=fs.readFileSync(path.join(root,rel),"utf8")
  const output=ts.transpileModule(src,{compilerOptions:{module:ts.ModuleKind.CommonJS,target:ts.ScriptTarget.ES2020}}).outputText
  const exports={};new Function("require","exports",output)(resolver,exports);return exports
}
const destinationHelpers=pureModule("features/remote/utils/gdriveDestination.ts")
const googleHelpers=pureModule("features/remote/utils/googleImportProgress.ts",name=>{if(name.includes("gdriveDestination"))return destinationHelpers;throw Error(name)})
function harness() {
  let snapshots={}, fetcher=async known=>({tasks:snapshots}), canceller=async()=>({status:'cancelled'})
  let upload=async()=>({status:'processing_telegram'}), checker=async()=>({existing:[]}), invalidations=0, nextId=0
  const calls=[], timers=[]
  const requireStub=(name)=>{
    if (name==='vue') return { reactive:v=>v, readonly:v=>v, computed:f=>({get value(){return f()}})}
    if (name==='uuid') return {v4:()=> 'task-'+(++nextId)}
    if (name.includes('uploadApi')) return {
      fetchTasks: (known=[])=>{calls.push([...known]);return fetcher(known)},
      cancelUpload:id=>canceller(id),
      fetchReceivedChunks:async()=>({chunks:[]}),
      uploadChunk:args=>upload(args),checkExists:(...args)=>checker(...args)
    }
    if (name.includes('filesApi')) return {createFolder:async()=>{}, fetchFiles:async()=>({files:[]})}
    if (name.includes('relativePath')) return {dirsToCreate:()=>[]}
    if (name.includes('shared/config')) return {UPLOAD_CHUNK_SIZE:4,UPLOAD_MAX_RETRIES:2}
    if (name.includes('googleImportProgress')) return googleHelpers
    if (name.includes('queryClient')) return {queryClient:{invalidateQueries(){invalidations++}}}
    throw Error('unexpected import '+name)
  }
  const exports={}
  new Function('require','exports','setTimeout','File',compiled)(requireStub,exports,
    (fn,ms)=>{timers.push({fn,ms}); if(ms===1000) queueMicrotask(fn);return timers.length},File)
  return {q:exports.useUploadQueue(),calls,timers,setSnapshot(v){snapshots=v},setFetch(fn){fetcher=fn},setCancel(fn){canceller=fn},setUpload(fn){upload=fn},setCheck(fn){checker=fn},get invalidations(){return invalidations}}
}
const active=(status='telegram',extra={})=>({status,phase:'telegram_upload',percent:34,total:10,uploaded:3,progress:34,filename:'qa.bin',...extra})
const tick=()=>new Promise(resolve=>setImmediate(resolve))
const add=async h=>{await h.q.enqueueFiles([new File(['123'],'qa.bin')],'/'); return h.q.taskList.value[0].taskId}
test('missed done signal recovered on reconnect/visibility refresh, stale phase and byte size handled', async()=>{
  const h=harness(), id=await add(h)
  assert.equal(h.q.tasks.get(id).phase,'processing')
  h.setSnapshot({[id]:active('done',{file_id:42,percent:100})})
  await h.q.rehydrate()
  assert.deepEqual(h.calls.at(-1),[id])
  assert.equal(h.q.tasks.get(id).phase,'done')
  assert.equal(h.q.tasks.get(id).phaseAProgress,100)
  assert.equal(h.q.tasks.get(id).phaseBProgress,100)
  assert.equal(h.q.tasks.get(id).fileId,42)
  assert.equal(h.invalidations,1)
  await h.q.rehydrate()
  assert.equal(h.invalidations,1)
  h.q.handleTaskUpdate({task_id:id,status:'telegram',percent:52,size:10})
  assert.equal(h.q.tasks.get(id).phase,'done')
})
test('fresh reload rehydrates active only, never shows historical terminals',async()=>{
  const h=harness()
  h.setSnapshot({fresh:active(), done:active('done'),error:active('error'),cancel:active('cancelled')})
  await h.q.rehydrate()
  assert.deepEqual([...h.q.tasks.keys()],['fresh'])
  assert.equal(h.q.tasks.get('fresh').phaseAProgress,100)
})
test('failed cancel does not hide or mark task cancelled; later HTTP terminal wins',async()=>{
  const h=harness(), id=await add(h)
  h.setSnapshot({[id]:active()})
  let reject
  h.setCancel(()=>new Promise((_,r)=>{reject=r}))
  const promise=h.q.cancelTask(id)
  assert.equal(h.q.tasks.get(id).phase,'processing')
  assert.equal(h.q.tasks.get(id).cancelPending,true)
  reject(new Error('403'))
  await promise; await h.q.rehydrate()
  assert.equal(h.q.tasks.get(id).phase,'processing')
  assert.equal(h.q.tasks.get(id).syncIssue,'cancel_failed')
  assert.equal(h.q.tasks.get(id).cancelPending,false)
  assert.ok(h.q.tasks.has(id))
  h.setSnapshot({[id]:active('done',{file_id:17})})
  await h.q.rehydrate()
  assert.equal(h.q.tasks.get(id).phase,'done')
  assert.equal(h.q.tasks.get(id).syncIssue,'')
})
test('confirmed cancel, racing actual committed done wins; error and progress cannot resurrect',async()=>{
  const h=harness(), id=await add(h)
  await h.q.cancelTask(id)
  assert.equal(h.q.tasks.get(id).phase,'cancelled')
  h.q.handleTaskUpdate({task_id:id,status:'error',percent:0})
  assert.equal(h.q.tasks.get(id).phase,'cancelled')
  h.q.handleTaskUpdate({task_id:id,status:'done',percent:100,size:999})
  assert.equal(h.q.tasks.get(id).phase,'done')
  assert.equal(h.q.tasks.get(id).fileId,null)
  h.setSnapshot({[id]:active('done',{file_id:81})})
  await h.q.rehydrate()
  assert.equal(h.q.tasks.get(id).fileId,81)
})
test('snapshot started before WS completion cannot regress; calls coalesce',async()=>{
  const h=harness(), id=await add(h)
  let resolve
  h.setFetch(()=>new Promise(r=>{resolve=r}))
  const p=h.q.rehydrate(), q=h.q.rehydrate()
  assert.equal(p,q)
  h.q.handleTaskUpdate({task_id:id,status:'done',percent:100,size:3})
  resolve({tasks:{[id]:active()}})
  await p
  assert.equal(h.q.tasks.get(id).phase,'done')
})
test('network failure is not disappearance; two successful absent snapshots are unknown, not done',async()=>{
  const h=harness(), id=await add(h)
  h.setFetch(async()=>{throw Error('offline')})
  await h.q.rehydrate(); await h.q.rehydrate()
  assert.equal(h.q.tasks.get(id).phase,'processing')
  h.setFetch(async()=>({tasks:{}}))
  await h.q.rehydrate()
  assert.equal(h.q.tasks.get(id).phase,'processing')
  await h.q.rehydrate()
  assert.equal(h.q.tasks.get(id).phase,'unknown')
  assert.equal(h.q.doneCount.value,0)
  assert.equal(h.q.hasActiveUploads.value,false)
  h.setFetch(async()=>({tasks:{[id]:active('done',{file_id:21})}}))
  await h.q.rehydrate()
  assert.equal(h.q.tasks.get(id).phase,'done')
})
test('cancel in flight never aborts a chunk on failed response; next chunk resumes after rejection',async()=>{
  const h=harness()
  let uploads=0, first, reject
  h.setUpload(()=> (++uploads===1) ? new Promise(r=>{first=r}) : Promise.resolve({status:'processing_telegram'}))
  h.setCancel(()=>new Promise((_,r)=>{reject=r}))
  const work=h.q.enqueueFiles([new File(['1234567'],'qa.bin')],'/')
  await tick()
  const id=h.q.taskList.value[0].taskId
  const cancellation=h.q.cancelTask(id)
  first({status:'chunk_received'})
  await tick()
  assert.equal(uploads,1)
  assert.equal(h.q.tasks.get(id).phase,'uploading')
  reject(Error('network'))
  await cancellation; await work
  assert.equal(uploads,2)
  assert.equal(h.q.tasks.get(id).phase,'processing')
  assert.equal(h.q.tasks.get(id).syncIssue,'cancel_failed')
})
test('all new state controls and reconnect hooks connected and translations valid',()=>{
  const read=p=>fs.readFileSync(path.join(root,p),'utf8')
  const layout=read('app/layouts/AppLayout.vue'), row=read('features/upload/components/UploadTaskRow.vue'),panel=read('features/upload/components/UploadPanel.vue')
  for(const file of [layout,row,panel]) assert.equal(parse(file).errors.length,0)
  assert.ok(layout.includes('onStatusChange(isConnected)')&&layout.includes("addEventListener('visibilitychange', syncUploadTasks)")&&layout.includes('clearInterval(taskSyncTimer)'))
  assert.ok(row.includes('task.cancelPending')&&row.includes('task.syncIssue')&&panel.includes('queue.dismissUnknown'))
  for(const lang of ['en','vi']){
    const upload=JSON.parse(read('locales/'+lang+'.json')).upload
    for(const k of ['cancel_pending','cancel_failed','phase_unknown','status_unknown','dismiss_status'])assert.ok(upload[k])
  }
})

test('lost final HTTP response can recover authoritative Telegram processing, then actual failure',async()=>{
  const h=harness()
  h.setUpload(async()=>{ throw Error('response lost') })
  const id=await add(h)
  assert.equal(h.q.tasks.get(id).phase,'error')
  assert.equal(h.q.tasks.get(id).terminalConfirmed,false)
  h.setSnapshot({[id]:active()})
  await h.q.rehydrate()
  assert.equal(h.q.tasks.get(id).phase,'processing')
  h.setSnapshot({[id]:active('error',{message:'remote failed'})})
  await h.q.rehydrate()
  assert.equal(h.q.tasks.get(id).phase,'error')
  h.setSnapshot({[id]:active()})
  await h.q.rehydrate()
  assert.equal(h.q.tasks.get(id).phase,'error')
})

test('one admission returns its exact ID before network processing finishes',async()=>{
  const h=harness()
  let resolve
  h.setUpload(()=>new Promise(r=>{resolve=r}))
  assert.deepEqual(await h.q.enqueueFiles([], '/', {awaitProcessing:false}),[])
  const ids=await h.q.enqueueFiles([new File(['x'],'generated.zip')],'/selected',{awaitProcessing:false})
  assert.equal(ids.length,1)
  assert.equal(h.q.tasks.get(ids[0]).path,'/selected')
  await tick()
  assert.equal(h.q.tasks.get(ids[0]).phase,'uploading')
  resolve({status:'processing_telegram'})
  await tick()
  assert.equal(h.q.tasks.get(ids[0]).phase,'processing')
})

test('admission returns exact conflict ID; no upload starts before overwrite/skip choice',async()=>{
  const h=harness()
  h.setCheck(async()=>({existing:['generated.zip']}))
  let uploads=0
  h.setUpload(async()=>{uploads++;return {status:'processing_telegram'}})
  const ids=await h.q.enqueueFiles([new File(['x'],'generated.zip')],'/selected',{awaitProcessing:false})
  assert.equal(ids.length,1)
  assert.equal(h.q.tasks.get(ids[0]).phase,'checking')
  assert.equal(uploads,0)
  await h.q.resolveConflicts([{taskId:ids[0],action:'skip'}])
  assert.equal(h.q.tasks.has(ids[0]),false)
  assert.equal(uploads,0)
})
test('unresponsive duplicate check fails safely to unique filename, with no overwrite flag',async()=>{
  const h=harness()
  h.setCheck(()=>new Promise(()=>{}))
  let sent
  h.setUpload(async(args)=>{sent=args;return{status:'processing_telegram'}})
  const admission=h.q.enqueueFiles([new File(['x'],'generated.zip')],'/selected',{awaitProcessing:false})
  await tick()
  h.timers.find(t=>t.ms===5000).fn()
  const ids=await admission
  await tick()
  assert.equal(ids.length,1)
  assert.equal(sent.overwrite,false)
  assert.equal(h.q.tasks.get(ids[0]).phase,'processing')
})

test('generated admission binds selected owner and refuses retry after account switched',async()=>{
  const h=harness()
  let sends=0, sent
  h.setUpload(async(args)=>{sends++;sent=args;throw {status:403,body:{error:'upload_owner_changed'}}})
  const ids=await h.q.enqueueFiles([new File(['x'],'saved.pdf')],'/selected',{awaitProcessing:false,expectedOwner:'tài-khoản'})
  await tick()
  assert.equal(ids.length,1)
  assert.equal(sent.expectedOwner,'tài-khoản')
  assert.equal(sends,1)
  assert.equal(h.q.tasks.get(ids[0]).phase,'error')
  assert.equal(h.q.tasks.get(ids[0]).syncIssue,'owner_changed')
  await h.q.retryTask(ids[0]); assert.equal(sends,1)
  h.q.dismissUnknown(ids[0]); assert.equal(h.q.tasks.has(ids[0]),false)
  const api=fs.readFileSync(path.join(root,'features/upload/api/uploadApi.ts'),'utf8')
  assert.ok(api.includes("'X-DriveCloud-Upload-Owner': encodeURIComponent(params.expectedOwner)"))
})

test("Google import owner WS adopts real name and monotonic item metadata without fake ETA",async()=>{
 const h=harness();const id="google-task";
 const meta={revision:1,plan_ready:true,finished:false,source_name:"Folder",source_kind:"folder",planned_items:4,planned_files:2,planned_folders:1,completed_items:1,imported_files:0,created_folders:1,skipped_items:0,failed_items:0,known_bytes:24000000000,unknown_sizes:1,destination_ready:true,destination_path:"/QA/Folder (1)"}
 const push=(m,status="processing")=>h.q.handleTaskUpdate({task_id:id,status,percent:2,progress:2,filename:"File",size:999,speed:999,eta:999,google_import:m})
 push(meta);let row=h.q.taskList.value.find(t=>t.taskId===id);assert.equal(row.filename,"Folder");assert.equal(row.phaseBProgress,25);assert.equal(row.totalSize,0);assert.equal(row.speed,0);assert.equal(row.eta,0)
 const later={...meta,revision:2,imported_files:1,completed_items:2};push(later);push(meta);row=h.q.taskList.value.find(t=>t.taskId===id);assert.equal(row.googleImport.revision,2);assert.equal(row.googleImport.completed_items,2)
 const end={...later,revision:3,finished:true,imported_files:2,skipped_items:1,completed_items:4};push(end,"error");row=h.q.taskList.value.find(t=>t.taskId===id);assert.equal(row.phase,"error");assert.equal(row.googleImport.completed_items,4);assert.equal(row.googleImport.destination_path,"/QA/Folder (1)")
})
test("fresh terminal Google WS preserves confirmed empty-folder result but historical terminal snapshot is ignored",async()=>{
 const h=harness(),id="google-empty";const meta={revision:2,plan_ready:true,finished:true,source_name:"Empty",source_kind:"folder",planned_items:1,planned_files:0,planned_folders:1,completed_items:1,imported_files:0,created_folders:1,skipped_items:0,failed_items:0,known_bytes:0,unknown_sizes:0,destination_ready:true,destination_path:"/Empty"}
 h.setSnapshot({old:{status:"done",percent:100,google_import:meta}});await h.q.rehydrate();assert.equal(h.q.taskList.value.length,0)
 h.q.handleTaskUpdate({task_id:id,status:"done",percent:100,progress:100,google_import:meta});const row=h.q.taskList.value.find(t=>t.taskId===id);assert.equal(row.phase,"done");assert.equal(row.googleImport.created_folders,1);assert.equal(row.filename,"Empty")
 h.q.handleTaskUpdate({task_id:id,status:"processing",percent:0,progress:0,google_import:{...meta,revision:1,finished:false}});assert.equal(row.phase,"done");assert.equal(row.googleImport.revision,2)
})
