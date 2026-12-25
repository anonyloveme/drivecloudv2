import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import ts from 'typescript'
import { parse, compileTemplate } from '@vue/compiler-sfc'
const root=new URL('../src/',import.meta.url)
async function load(rel,dependencies={}) {
 const source=fs.readFileSync(new URL(rel,root),'utf8')
 const code=ts.transpileModule(source,{compilerOptions:{target:ts.ScriptTarget.ES2020,module:ts.ModuleKind.CommonJS}}).outputText
 const out={};new Function('require','exports',code)(name=>{if(name in dependencies)return dependencies[name];throw Error(name)},out);return out
}
const folder=await load('features/remote/utils/gdriveDestination.ts')
const {decodeGoogleImportProgress,googleImportTitle,googleImportPercent}=await load('features/remote/utils/googleImportProgress.ts',{'./gdriveDestination':folder})
const base={revision:2,plan_ready:true,finished:false,source_name:'Folder name',source_kind:'folder',planned_items:4,planned_files:3,planned_folders:1,completed_items:1,imported_files:0,created_folders:1,skipped_items:0,failed_items:0,known_bytes:26456998543,unknown_sizes:1,destination_ready:true,destination_path:'/QA/Folder name (1)'}
test('only safe structured task metadata, item progress and planned bytes',()=>{
 const data=decodeGoogleImportProgress({...base,token:'SECRET',source_url:'https://example.invalid/file',destination_folder_id:42})
 assert.equal(googleImportTitle(data),'Folder name');assert.equal(googleImportPercent(data),25);assert.equal(data.known_bytes,26456998543)
 assert.ok(!('token' in data)&&!('source_url' in data)&&!('destination_folder_id' in data))
 for(const v of [{...base,completed_items:3},{...base,destination_path:'/../other'},{...base,known_bytes:-1},{...base,source_name:'bad\u0000name'}])assert.equal(decodeGoogleImportProgress(v),null)
})
test('open destination is owner rechecked; no speculative ETA and compile templates',()=>{
 const api=fs.readFileSync(new URL('features/remote/api/remoteApi.ts',root),'utf8')
 const row=fs.readFileSync(new URL('features/upload/components/UploadTaskRow.vue',root),'utf8')
 const detail=fs.readFileSync(new URL('features/remote/components/GoogleImportTaskDetails.vue',root),'utf8')
 const remote=fs.readFileSync(new URL('features/remote/views/RemoteView.vue',root),'utf8')
 assert.match(api,/open_task_id: taskId/);assert.match(api,/before\.username !== after\?\.username/);assert.match(api,/validDriveDestinationPath\(result\.path\)/)
 assert.match(row,/!task\.googleImport && \(task\.phase === 'uploading'/);assert.match(detail,/Known planned source size/);assert.match(detail,/Dung lượng nguồn đã biết \(dự kiến\)/)
 assert.doesNotMatch(detail,/\bETA\b|formatSpeed/);assert.match(detail,/gdriveOpenTaskDestination\(id, request\.signal\)/);assert.match(detail,/min-h-11/);assert.match(remote,/GoogleImportTaskDetails/)
 for(const [name,source] of [['task row',row],['task details',detail],['remote',remote]]){const p=parse(source);assert.equal(p.errors.length,0,name);const c=compileTemplate({source:p.descriptor.template.content,filename:name,id:name});assert.equal(c.errors.length,0,name)}
})
