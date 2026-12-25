<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Archive, ArrowDownToLine, File, Folder, FolderOpen, FolderUp, ShieldCheck, Upload } from '@lucide/vue'
import SaveToolOutputDialog from '@/features/tools/components/SaveToolOutputDialog.vue'
import { planZip, safeZipPath, ZipError, ZIP_LIMITS, type ZipProblem, type ZipSource } from '../lib/zipTools'
import type { ZipJob } from '../lib/zipTools.worker'

const en = {
 title:'ZIP workspace', headline:'Turn a folder into one ZIP, or take just the file you need.',
 local:'Private until you choose to share', info:'All processing happens on this device. Save to Drive sends only the chosen result to your Drive storage.',
 create:'Create ZIP', inspect:'Open ZIP', inputs:'Source files', pick:'Choose files', folder:'Choose folder', archive:'Choose a ZIP file',
 pickNote:'Choose multiple files together, or one folder to preserve its paths. A new selection replaces the current one. Empty folders are not included by the file picker.',
 limits:'Up to 512 entries, 32 MiB per file and 48 MiB total. Archives up to 52 MiB. Maximum expansion 200×.',
 compat:'ZIP32, Store and Deflate only. Passwords, split archives, symbolic links and non-UTF-8 legacy names are not supported.',
 method:'Compression', balanced:'Compress when smaller', store:'Store only (fast)', archiveName:'ZIP name', items:'files',
 result:'Result', none:'Your result will appear here. Nothing is downloaded automatically.',
 save:'Save to Drive', download:'Download', reset:'Clear', cancel:'Cancel', working:'Working…', cancelled:'Cancelled. Nothing was uploaded.',
 requested:'Download requested. Your browser chooses the save location.', queued:'Added to your Drive upload queue.', done:'Your file is ready.',
 browse:'Archive contents', root:'Archive root', back:'Up one folder', emptyDir:'No items in this folder.', noZip:'Choose an archive to browse its folders and files.',
 take:'Extract', ready:'Archive opened. Choose a file to extract.', unsupported:'Your browser cannot start a background worker.',
 timeout:'Stopped after 90 seconds. Try a smaller archive.', more:'more', archiveFile:'ZIP file', selection:'Selection',
 errors:{format:'This ZIP is damaged or uses an unsupported structure.',encrypted:'Encrypted ZIPs are not supported.',method:'This ZIP uses an unsupported format or entry type.',path:'A filename or folder path is not safe to use.',duplicate:'The selection has duplicate or conflicting paths.',limit:'This selection exceeds the ZIP safety limits.',integrity:'File verification failed. No output was saved.',empty:'Choose at least one file.',codec:'This browser cannot process raw Deflate. For creation, choose Store only.',read:'The file could not be processed. Choose it again.'}
}
const vi:typeof en = {
 title:'Công cụ ZIP', headline:'Gói một thư mục thành ZIP, hoặc lấy đúng tệp bạn cần.',
 local:'Xử lý riêng tư trên thiết bị', info:'Dữ liệu chỉ được xử lý trên trình duyệt. Chỉ khi chọn Lưu vào Drive, kết quả mới được gửi đến kho Drive của bạn.',
 create:'Tạo ZIP', inspect:'Mở ZIP', inputs:'Tệp nguồn', pick:'Chọn tệp', folder:'Chọn thư mục', archive:'Chọn tệp ZIP',
 pickNote:'Chọn nhiều tệp cùng lúc hoặc chọn một thư mục để giữ nguyên đường dẫn. Lần chọn mới thay thế danh sách hiện tại. Trình duyệt không cung cấp thư mục trống.',
 limits:'Tối đa 512 mục, 32 MiB mỗi tệp, tổng 48 MiB. Tệp ZIP tối đa 52 MiB; tỷ lệ giải nén tối đa 200 lần.',
 compat:'Hỗ trợ ZIP32 dạng lưu trữ hoặc Deflate. Chưa hỗ trợ tệp có mật khẩu, ZIP chia phần, liên kết tượng trưng và tên cũ không dùng UTF-8.',
 method:'Kiểu nén', balanced:'Nén nếu giảm dung lượng', store:'Chỉ đóng gói (nhanh)', archiveName:'Tên tệp ZIP', items:'tệp',
 result:'Kết quả', none:'Kết quả sẽ hiện tại đây. Công cụ không tự động tải xuống.',
 save:'Lưu vào Drive', download:'Tải xuống', reset:'Làm trống', cancel:'Hủy', working:'Đang xử lý…', cancelled:'Đã hủy; chưa gửi dữ liệu lên Drive.',
 requested:'Đã yêu cầu tải xuống. Trình duyệt quyết định vị trí lưu.', queued:'Đã thêm vào hàng đợi tải lên Drive.', done:'Tệp đã sẵn sàng.',
 browse:'Nội dung ZIP', root:'Thư mục gốc', back:'Lên một cấp', emptyDir:'Không có mục nào ở thư mục này.', noZip:'Chọn tệp ZIP để xem các thư mục và tệp bên trong.',
 take:'Trích xuất', ready:'Đã mở ZIP. Chọn tệp cần trích xuất.', unsupported:'Trình duyệt không thể khởi chạy trình xử lý nền.',
 timeout:'Đã dừng sau 90 giây. Vui lòng thử tệp nhỏ hơn.', more:'mục khác', archiveFile:'Tệp ZIP', selection:'Đã chọn',
 errors:{format:'Tệp ZIP bị hỏng hoặc dùng cấu trúc chưa hỗ trợ.',encrypted:'Chưa hỗ trợ tệp ZIP mã hóa hoặc có mật khẩu.',method:'Chưa hỗ trợ định dạng hoặc kiểu mục này.',path:'Tên tệp hoặc đường dẫn thư mục không an toàn.',duplicate:'Có tên tệp hoặc đường dẫn trùng, xung đột.',limit:'Tệp đã vượt giới hạn an toàn của công cụ ZIP.',integrity:'Tệp không vượt qua bước kiểm tra toàn vẹn; chưa lưu kết quả.',empty:'Hãy chọn ít nhất một tệp.',codec:'Trình duyệt chưa hỗ trợ Deflate. Khi tạo ZIP, hãy chọn Chỉ đóng gói.',read:'Không thể xử lý tệp. Vui lòng chọn lại.'}
}
const { locale } = useI18n({useScope:'global'})
const t = computed(() => locale.value.startsWith('vi') ? vi : en)
const tab = ref<'create'|'inspect'>('create'), compress = ref(true), zipName = ref('archive.zip')
const filesInput = ref<HTMLInputElement>(), folderInput = ref<HTMLInputElement>(), archiveInput = ref<HTMLInputElement>()
const sources = shallowRef<ZipSource[]>([]), selected = shallowRef<globalThis.File>(), resultFile = shallowRef<globalThis.File>()
type Item = {path:string; directory:boolean; size:number}
const entries = shallowRef<Item[]>([]), cwd = ref(''), inspected = ref(false), busy = ref(false), saveOpen = ref(false)
const error = ref<ZipProblem|'timeout'|'unsupported'|''>(''), notice = ref<'cancelled'|'done'|'requested'|'ready'|'queued'|''>('')
const progress = ref<number|null>(null)
const bytes = (n:number) => n < 1024 ? n+' B' : n < 1048576 ? (n/1024).toFixed(1)+' KiB' : (n/1048576).toFixed(1)+' MiB'
const shownError = computed(()=>error.value === 'timeout' || error.value === 'unsupported' ? t.value[error.value] : error.value ? t.value.errors[error.value] : '')
const total = computed(() => sources.value.reduce((n,s)=>n+s.file.size,0))
const visible = computed(() => {
  const prefix = cwd.value ? cwd.value + '/' : '', rows = new Map<string,Item>()
  for (const e of entries.value) {
    if (!e.path.startsWith(prefix)) continue
    const suffix = e.path.slice(prefix.length); if (!suffix) continue
    const [name, ...more] = suffix.split('/'), path = prefix + name
    if (more.length) rows.set(path,{path,directory:true,size:0})
    else rows.set(path,e)
  }
  return [...rows.values()].sort((a,b)=> Number(b.directory)-Number(a.directory) || a.path.localeCompare(b.path,locale.value))
})
let worker:Worker|undefined, timer:ReturnType<typeof setTimeout>|undefined
const urls = new Set<string>()
function stop() { worker?.terminate(); worker=undefined; clearTimeout(timer); busy.value=false; progress.value=null }
function forgetResult(){ resultFile.value=undefined; saveOpen.value=false; error.value=''; notice.value='' }
watch([compress,zipName], () => { if (resultFile.value) forgetResult() })
function clearAll(){ stop(); forgetResult(); sources.value=[]; selected.value=undefined; entries.value=[]; inspected.value=false; cwd.value=''; zipName.value='archive.zip' }
function switchTab(v:'inspect'|'create'){ if(v!==tab.value){ clearAll(); tab.value=v } }
function cancel(){ stop(); notice.value='cancelled' }
onBeforeUnmount(()=>{ stop(); for(const url of urls) URL.revokeObjectURL(url); urls.clear() })
function chooseFiles(evt:Event) {
  const input=evt.target as HTMLInputElement
  if(!input.files?.length) return
  try {
    forgetResult()
    if(input.files.length>ZIP_LIMITS.count)throw new ZipError('limit')
    const files=Array.from(input.files)
    sources.value=planZip(files.map(file=>({file,path:file.webkitRelativePath || file.name,lastModified:file.lastModified})))
    const root=files[0]?.webkitRelativePath.split('/')[0]
    zipName.value=(root && root.length<220?root:'archive')+'.zip'
  } catch(e) { sources.value=[]; error.value = e instanceof ZipError ? e.code : 'read' }
  input.value=''
}
function go(job:ZipJob,name?:string) {
  stop(); forgetResult(); busy.value=true
  try { worker=new Worker(new URL('../lib/zipTools.worker.ts',import.meta.url), {type:'module'}) }
  catch {stop();error.value='unsupported';return}
  const current=worker
  timer=setTimeout(()=>{if(current===worker){stop();error.value='timeout'}},90000)
  current.onerror=e=>{e.preventDefault();if(current===worker){stop();error.value='read'}}
  current.onmessage=({data})=>{
    if(current!==worker)return
    if(data.kind==='progress'){ progress.value=Math.round(100*data.done/data.total);return }
    stop()
    if(data.kind==='error') { error.value=data.code;return }
    if(data.kind==='index') { entries.value=data.entries; inspected.value=true; cwd.value=''; notice.value='ready';return }
    if(data.kind==='result' && data.blob instanceof Blob && name) { resultFile.value=new globalThis.File([data.blob],name,{type:data.blob.type}); notice.value='done';return }
    error.value='read'
  }
  try{current.postMessage(job)}catch{stop();error.value='read'}
}
function create(){
  try{const s=zipName.value.trim();if(!s || s.includes('/'))throw new ZipError('path')
    const name=safeZipPath(/\.zip$/i.test(s)?s:s+'.zip')
    go({kind:'create',sources:sources.value,compress:compress.value},name)
  }catch(e){forgetResult();error.value=e instanceof ZipError?e.code:'read'}
}
function chooseArchive(evt:Event){
  const input=evt.target as HTMLInputElement, f=input.files?.[0]; input.value=''; if(!f)return
  clearAll(); if(f.size>ZIP_LIMITS.archive){error.value='limit';return}
  selected.value=f;go({kind:'inspect',archive:f})
}
function enter(path:string){cwd.value=path;forgetResult()}
function chooseEntry(e:Item){
  if(e.directory){enter(e.path);return}
  if(selected.value)go({kind:'extract',archive:selected.value,path:e.path},e.path.split('/').pop()!)
}
function download(){
  const f=resultFile.value;if(!f)return
  const url=URL.createObjectURL(f),a=document.createElement('a');urls.add(url)
  a.href=url;a.download=f.name;a.rel='noopener';a.click()
  setTimeout(()=>{if(urls.delete(url))URL.revokeObjectURL(url)},30000);notice.value='requested'
}
</script>

<template>
  <section class="zip-tool w-full min-w-0 space-y-4" aria-labelledby="zip-title">
    <header class="app-card p-4 sm:p-6">
      <p class="flex items-center gap-2 text-sm font-bold text-primary-700 dark:text-primary-300"><Archive :size="18" aria-hidden="true"/>ZIP</p>
      <h1 id="zip-title" class="mt-1 text-2xl font-black">{{ t.title }}</h1>
      <p class="muted mt-1">{{ t.headline }}</p>
    </header>
    <div role="group" :aria-label="t.title" class="flex flex-wrap gap-2">
      <button type="button" :aria-pressed="tab==='create'" @click="switchTab('create')">{{ t.create }}</button>
      <button type="button" :aria-pressed="tab==='inspect'" @click="switchTab('inspect')">{{ t.inspect }}</button>
    </div>
    <div class="zip-grid">
      <div class="app-card min-w-0 space-y-4 p-4 sm:p-6">
        <template v-if="tab==='create'">
          <h2 class="section-title">{{ t.inputs }}</h2><p class="muted">{{ t.pickNote }}</p><p class="muted text-xs">{{ t.limits }}</p>
          <div class="flex flex-wrap gap-2">
            <button type="button" :disabled="busy" @click="filesInput?.click()"><Upload :size="17"/>{{ t.pick }}</button>
            <button type="button" :disabled="busy" @click="folderInput?.click()"><FolderOpen :size="17"/>{{ t.folder }}</button>
            <input ref="filesInput" hidden type="file" multiple @change="chooseFiles"/>
            <input ref="folderInput" hidden type="file" multiple webkitdirectory @change="chooseFiles"/>
          </div>
          <div v-if="sources.length" class="summary">
            <strong>{{ t.selection }}: {{ sources.length }} {{ t.items }} · {{ bytes(total) }}</strong>
            <ul class="mt-2 space-y-1 text-sm"><li v-for="s in sources.slice(0,5)" :key="s.path">{{ s.path }}</li></ul>
            <p v-if="sources.length>5" class="muted mt-1">+{{ sources.length-5 }} {{ t.more }}</p>
          </div>
          <label class="block font-semibold">{{ t.method }}<select v-model="compress" :disabled="busy" class="mt-1.5 w-full"><option :value="true">{{ t.balanced }}</option><option :value="false">{{ t.store }}</option></select></label>
          <label class="block font-semibold">{{ t.archiveName }}<input v-model="zipName" :disabled="busy" maxlength="240" class="mt-1.5 w-full"/></label>
          <button class="primary" type="button" :disabled="busy||!sources.length" @click="create"><Archive :size="17"/>{{ t.create }}</button>
        </template>
        <template v-else>
          <h2 class="section-title">{{ t.browse }}</h2><p class="muted text-xs">{{ t.limits }}</p>
          <button type="button" :disabled="busy" @click="archiveInput?.click()"><FolderOpen :size="17"/>{{ t.archive }}</button>
          <input ref="archiveInput" hidden type="file" accept=".zip,application/zip" @change="chooseArchive"/>
          <p v-if="selected" class="summary">{{ t.archiveFile }}: {{ selected.name }} · {{ bytes(selected.size) }}</p>
          <p v-if="!inspected&&!busy" class="muted">{{ t.noZip }}</p>
          <template v-if="inspected">
            <div class="flex flex-wrap items-center gap-3">
              <button v-if="cwd" type="button" :disabled="busy" @click="enter(cwd.split('/').slice(0,-1).join('/'))"><FolderUp :size="17"/>{{ t.back }}</button>
              <strong class="break-all">{{ cwd || t.root }}</strong>
            </div>
            <p v-if="!visible.length" class="muted">{{ t.emptyDir }}</p>
            <ul v-else class="divide-y divide-slate-200 dark:divide-white/10">
              <li v-for="e in visible" :key="e.path" class="flex min-w-0 items-center gap-2 py-1.5">
                <component :is="e.directory?Folder:File" class="shrink-0" :size="18" aria-hidden="true"/>
                <button v-if="e.directory" class="folder-row" type="button" :disabled="busy" @click="chooseEntry(e)">{{ e.path.split('/').pop() }}</button>
                <template v-else><span class="min-w-0 flex-1 break-all">{{ e.path.split('/').pop() }}<small class="muted block">{{ bytes(e.size) }}</small></span>
                <button type="button" :disabled="busy" :aria-label="t.take+': '+e.path" @click="chooseEntry(e)">{{ t.take }}</button></template>
              </li>
            </ul>
          </template>
        </template>
        <div v-if="busy" class="summary flex flex-wrap items-center justify-between gap-2"><span role="status">{{ t.working }} {{ progress!==null?progress+'%':'' }}</span><button type="button" @click="cancel">{{ t.cancel }}</button></div>
        <button v-else-if="sources.length||selected" type="button" @click="clearAll">{{ t.reset }}</button>
      </div>
      <aside class="min-w-0 space-y-4">
        <div class="app-card space-y-3 p-4 sm:p-6"><h2 class="section-title">{{ t.result }}</h2>
          <template v-if="resultFile"><p class="break-all font-bold">{{ resultFile.name }}</p><p class="muted">{{ bytes(resultFile.size) }}</p>
            <div class="flex flex-wrap gap-2"><button class="primary" type="button" @click="download"><ArrowDownToLine :size="17"/>{{ t.download }}</button>
            <button type="button" @click="saveOpen=true">{{ t.save }}</button></div>
          </template><p v-else class="muted">{{ t.none }}</p>
          <p v-if="error" role="alert" class="font-semibold text-red-700 dark:text-red-300">{{ shownError }}</p>
          <p v-else-if="notice" role="status" class="text-sm font-semibold text-primary-700 dark:text-primary-300">{{ t[notice] }}</p>
        </div>
        <details class="app-card p-4 sm:p-6"><summary class="cursor-pointer font-bold"><ShieldCheck class="inline" :size="17"/> {{ t.local }}</summary><p class="muted mt-2">{{ t.info }}</p><p class="muted mt-2">{{ t.limits }}</p><p class="muted mt-2">{{ t.compat }}</p></details>
      </aside>
    </div>
    <SaveToolOutputDialog v-if="saveOpen && resultFile" :file="resultFile" @queued="notice='queued'" @close="saveOpen=false"/>
  </section>
</template>
<style scoped>
.zip-grid {display:grid;min-width:0;align-items:start;gap:1rem;grid-template-columns:minmax(0,1fr)}
@media(min-width:1000px){.zip-grid{grid-template-columns:minmax(0,3fr) minmax(270px,2fr)}}
.zip-tool button,.zip-tool input:not([hidden]),.zip-tool select{min-height:44px;border:1px solid #64748b66;border-radius:.72rem;padding:.5rem .8rem;background:transparent;color:inherit}
.zip-tool button{display:inline-flex;align-items:center;justify-content:center;gap:.45rem;font-weight:700;cursor:pointer}
.zip-tool button:disabled{opacity:.55;cursor:not-allowed}
.zip-tool button.primary,.zip-tool button[aria-pressed=true]{color:white;background:#1a63c1;border-color:#1a63c1}
.zip-tool :is(button,input,select,summary):focus-visible{outline:3px solid #4285f4;outline-offset:2px}
.zip-tool .folder-row{flex:1;min-width:0;justify-content:start;text-align:start;border:none;overflow-wrap:anywhere}
.zip-tool .summary{background:rgb(127 145 175 / .08);border-radius:.7rem;padding:.8rem;overflow-wrap:anywhere}
.zip-tool select option{color:#142032;background:#fff}
</style>
