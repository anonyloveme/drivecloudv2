import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
const read=p=>readFileSync(new URL('../src/'+p,import.meta.url),'utf8')
test('remote requires attested readiness and explicit cookie consent',()=>{
 const api=read('features/remote/api/remoteApi.ts'),media=read('features/remote/components/YtdlpTab.vue'),torrent=read('features/remote/components/TorrentTab.vue')
 assert.match(api,/info_job_id:\s*infoJobId/)
 assert.match(media,/useCookies = ref\(false\)/)
 assert.match(media,/infoEpoch===epoch/)
 assert.match(media,/infoTarget\.value/)
 assert.match(media,/worker_cookie_scoped_hint/)
 assert.match(torrent,/torrentFileEnabled\.value = status\.torrent_upload === true/)
 assert.match(torrent,/reviewRequired/)
})
test('worker task cancel stays pending, no auto retry and scope-polled reconciliation',()=>{
 const q=read('features/upload/composables/useUploadQueue.ts'),row=read('features/upload/components/UploadTaskRow.vue'),view=read('features/remote/views/RemoteView.vue')
 assert.match(q,/response\.status === 'cancel_requested' && taskId\.startsWith\('rw_'\)/)
 assert.match(q,/task\.googleImport \|\| task\.taskId\.startsWith\('rw_'\)/)
 assert.match(q,/registerWorkerTask/)
 assert.match(row,/task\.remoteCancelRequested/)
 assert.match(view,/queue\.registerWorkerTask/)
 assert.match(view,/queue\.cancelTask/)
 for(const lang of ['vi','en']){
  const v=JSON.parse(read('locales/'+lang+'.json')).remote
  for(const key of ['worker_review_required','worker_empty_artifact_unsupported','worker_result_unknown','worker_cancel_requested','worker_cookie_scoped_hint','worker_done_cleanup_pending'])assert.ok(v[key],lang+' '+key)
 }
})
