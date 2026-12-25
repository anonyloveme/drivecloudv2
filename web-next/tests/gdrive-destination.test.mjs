import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import ts from 'typescript'
const root = new URL('../src/features/remote/', import.meta.url)
const src = fs.readFileSync(new URL('utils/gdriveDestination.ts',root),'utf8')
const js = ts.transpileModule(src,{compilerOptions:{target:ts.ScriptTarget.ES2020,module:ts.ModuleKind.ES2020}}).outputText
const {decodeDriveDestination,driveDestinationReady,joinDriveDestination,validGoogleImportTaskID} = await import('data:text/javascript;base64,'+Buffer.from(js).toString('base64'))

test('verified empty owned folder and account root are valid selectable destinations',()=>{
 for(const path of ['/','/QA-public-empty','/Thư mục trống']) {
  const verified=decodeDriveDestination({path,folders:[]},path)
  assert.deepEqual(verified,{path,folders:[]})
  assert.equal(driveDestinationReady(verified.path,path,false,false),true)
 }
 const verified=decodeDriveDestination({path:'/QA',folders:[{id:5,filename:'Empty',share_token:'fixture-not-projected'}]},'/QA')
 assert.deepEqual(verified.folders,[{id:5,filename:'Empty'}])
 assert.equal(joinDriveDestination('/QA','Empty'),'/QA/Empty')
})
test('missing, foreign, malformed, or stale response never unlocks destination',()=>{
 for(const body of [null,{path:'/missing',folders:null},{path:'/other',folders:[]},{path:'/QA',files:null},{path:'/QA',folders:[{id:2,filename:'..'}]},{path:'/QA',folders:[{id:0,filename:'X'}]},{path:'/QA',folders:[{id:2,filename:'A'},{id:2,filename:'B'}]}])
  assert.throws(()=>decodeDriveDestination(body,'/QA'))
 assert.equal(driveDestinationReady(null,'/QA',false,false),false)
 assert.equal(driveDestinationReady('/QA','/Other',false,false),false)
 assert.equal(driveDestinationReady('/QA','/QA',true,false),false)
 assert.equal(driveDestinationReady('/QA','/QA',false,true),false)
 for(const name of ['','..','.','a/b','a\\b','a\u0000b'])assert.equal(joinDriveDestination('/QA',name),null)
})
test('only an actual admitted task ID can show task-created and preview stays mandatory',()=>{
 assert.equal(validGoogleImportTaskID('12345678-1234-4abc-9abc-123456789abc'),true)
 for(const bad of [undefined,null,'',{},'done','fake-task'])assert.equal(validGoogleImportTaskID(bad),false)
 const view=fs.readFileSync(new URL('components/GdriveTab.vue',root),'utf8')
 const api=fs.readFileSync(new URL('api/remoteApi.ts',root),'utf8')
 assert.match(api,/destination_only:\s*true/)
 assert.match(view,/const result = await gdriveDestination\(requested\)/)
 assert.doesNotMatch(view,/fetchFiles|result\.files\.filter/)
 assert.match(view,/request === folderSeq && requested === destPath\.value/)
 assert.match(view,/verifiedDestination\.value = null/)
 assert.match(view,/!destinationReady\.value/)
 assert.match(view,/!preview\.value/)
 assert.match(view,/validGoogleImportTaskID\(resp\?\.task_id\)/)
 assert.match(view,/v-else class="text-xs text-slate-500">\{\{ ui.empty \}\}/)
 assert.match(view,/importUnconfirmed/)
})
