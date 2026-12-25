import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createToolSaveAdmission, ownToolFolders, safeToolSaveName, toolFolderPath, verifyToolDestination } from '../src/features/tools/lib/toolSave.ts'

const row = (id, filename, path='/', owner='alice', extras={}) => ({ id, filename, path, owner, is_folder:true, ...extras })
const folder = { id: 1, filename:'Ảnh' }
const nested = { id: 2, filename:'Đã chỉnh' }
const result = new File([new Uint8Array([1,2,3])], 'result.webp')
const chain = [folder,nested]
const fresh = () => {
  let account = 'alice'
  const rows = new Map([
    ['/', [row(1,folder.filename),row(4,'other','/','bob'),row(5,'bad/name'),row(6,'deleted','/','alice',{deleted_at:'today'}),row(7,'file','/','alice',{is_folder:false})]],
    ['/Ảnh', [row(2,nested.filename,'/Ảnh')]],
    ['/Ảnh/Đã chỉnh', []],
  ])
  const requests = []
  let enqueues = []
  return {
    rows, requests, enqueues,
    setAccount(value) { account = value },
    backend: {
      async session() { requests.push('session'); return account },
      async list(path) { requests.push(path); return rows.get(path) || [] },
      async enqueue(file, path, owner) { enqueues.push({file,path,owner}); return ['task-123'] },
    },
  }
}
const hasCode = code => error => error.code === code
const signal = () => new AbortController().signal
test('guard private destination names before path construction and temporary-file creation', () => {
  for (const name of ['', '.', '..', '../test', 'x\\y', 'x|y', 'a\u202e.png', 'a\n.png', 'a\uD800', 'a\u200b', 'CON.txt', 'name.', ' a', '😀'.repeat(51)]) assert.equal(safeToolSaveName(name), false, name)
  for (const name of ['ảnh.png', 'image.2025.webp', 'a'.repeat(200)]) assert.equal(safeToolSaveName(name), true, name)
  assert.throws(() => toolFolderPath([{id:1, filename:'../escape'}]), hasCode('destination'))
  assert.throws(() => toolFolderPath(Array.from({length:33},(_,id)=>({id:id+1,filename:'safe'}))), hasCode('destination'))
  assert.equal(toolFolderPath(chain), '/Ảnh/Đã chỉnh')
})
test('fresh identity and exact folder chain check excludes other-owner, deleted/nonfolder and unsafe entries', async () => {
  const ctx = fresh()
  assert.deepEqual(ownToolFolders(ctx.rows.get('/'), 'alice', '/'), [folder])
  const verified = await verifyToolDestination(ctx.backend, 'alice', chain)
  assert.deepEqual(verified, {path:'/Ảnh/Đã chỉnh',folders:[]})
  assert.deepEqual(ctx.requests, ['session','/','/Ảnh','/Ảnh/Đã chỉnh','session'])
  const root = await verifyToolDestination(ctx.backend,'alice',[])
  assert.deepEqual(root.folders,[folder])
})
test('reject stale/deleted/recreated or mis-owned destination even when /api/files could return empty', async () => {
  for (const changed of [[],[row(99,nested.filename,'/Ảnh')],[row(2,'Renamed','/Ảnh')],[row(2,nested.filename,'/Ảnh','bob')]]) {
    const ctx=fresh(); ctx.rows.set('/Ảnh',changed)
    await assert.rejects(createToolSaveAdmission()(ctx.backend,'alice',chain,result,signal()), hasCode('destination'))
    assert.equal(ctx.enqueues.length,0)
  }
  const ctx=fresh(); ctx.rows.set('/',[])
  await assert.rejects(verifyToolDestination(ctx.backend,'alice',chain), hasCode('destination'))
})
test('account change before or during verification cannot enqueue into another account', async () => {
  const ctx=fresh();ctx.setAccount('bob')
  await assert.rejects(createToolSaveAdmission()(ctx.backend,'alice',[],result,signal()),hasCode('session'))
  const other=fresh(), list=other.backend.list
  other.backend.list=async path=>{const rows=await list(path);other.setAccount('bob');return rows}
  await assert.rejects(createToolSaveAdmission()(other.backend,'alice',[],result,signal()),hasCode('session'))
  assert.equal(ctx.enqueues.length,0);assert.equal(other.enqueues.length,0)
})
test('only explicit confirmation admits exact task IDs and concurrent/second submission cannot duplicate', async () => {
  const ctx=fresh()
  const gate=createToolSaveAdmission()
  let finish
  const pending=new Promise(resolve=>{finish=resolve})
  let admissions=0
  ctx.backend.enqueue=async(file,path,owner)=>{ admissions++;assert.equal(path,'/Ảnh/Đã chỉnh');assert.equal(owner,'alice');assert.equal(file,result);return pending }
  const first=gate(ctx.backend,'alice',chain,result,signal())
  const double=await gate(ctx.backend,'alice',chain,result,signal())
  assert.equal(double,null)
  await new Promise(resolve=>setImmediate(resolve))
  assert.equal(admissions,1)
  finish(['exact-task-id'])
  assert.deepEqual(await first,['exact-task-id'])
  assert.equal(await gate(ctx.backend,'alice',chain,result,signal()),null)
  assert.equal(admissions,1)
})
test('no IDs / admission rejection never claims success; retry must be explicit', async () => {
  const ctx=fresh(), gate=createToolSaveAdmission()
  let admissions=0
  ctx.backend.enqueue=async()=>{admissions++;if(admissions===1)return [];if(admissions===2)throw Error('no admission');return ['new-id']}
  await assert.rejects(gate(ctx.backend,'alice',[],result,signal()),hasCode('admission'))
  assert.equal(admissions,1)
  await assert.rejects(gate(ctx.backend,'alice',[],result,signal()),/no admission/)
  assert.equal(admissions,2)
  assert.deepEqual(await gate(ctx.backend,'alice',[],result,signal()),['new-id'])
})
test('prevalidation abort and invalid result never enqueue', async () => {
  const ctx=fresh(), controller=new AbortController()
  controller.abort()
  await assert.rejects(createToolSaveAdmission()(ctx.backend,'alice',[],result,controller.signal),{name:'AbortError'})
  await assert.rejects(createToolSaveAdmission()(ctx.backend,'alice',[],new File([result],'bad|file.png'),signal()),hasCode('name'))
  assert.equal(ctx.enqueues.length,0)
})
test('shared dialog has fresh same-origin reads, explicit busy state, exact queue IDs, no premature native modal close', () => {
  const vue=readFileSync(new URL('../src/features/tools/components/SaveToolOutputDialog.vue',import.meta.url),'utf8')
  const save=vue.slice(vue.indexOf('async function save()'), vue.indexOf('onMounted(() =>'))
  assert.match(vue,/\/api\/settings\/user.*cache: 'no-store'/)
  assert.match(vue,/\/api\/files.*cache: 'no-store'/)
  assert.doesNotMatch(vue,/useFilesQuery|checkUploadDone/)
  assert.match(save,/busy\.value = true/)
  assert.match(save,/awaitProcessing: false, expectedOwner/)
  assert.ok(save.indexOf('if (!ids) return') < save.indexOf('dialog.value?.close()'))
  assert.match(save,/emit\('queued', ids\)/)
  assert.match(vue,/:disabled="busy \|\| loading \|\| !ready \|\| invalidName"/)
  assert.match(vue,/Tác vụ|Tác v/)
  assert.match(vue,/check Tasks for the final result/i)
})
