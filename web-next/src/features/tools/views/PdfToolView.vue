<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import SaveToolOutputDialog from '../components/SaveToolOutputDialog.vue'
import { pdfName } from '../pdf/pdfRules'
import type { Failure, PdfMode } from '../pdf/pdfRules'
const { locale }=useI18n({useScope:'global'})
const t=computed(()=>locale.value.startsWith('vi')?vi:en)
const en={
  title:'PDF tools', lead:'Merge documents, extract a page range or rotate pages. Your originals stay unchanged.',
  merge:'Merge PDFs', split:'Extract pages', rotate:'Rotate pages', step:'1. Choose a task', sources:'2. Select documents', options:'3. Output settings',
  pick:'Choose PDF files', single:'Choose a PDF', drop:'or drop here', hint:'Up to 20 PDFs, 25 MiB per file, 48 MiB total, and 600 pages.',
  empty:'No PDF selected yet.', up:'Move up', down:'Move down', remove:'Remove', pages:'pages', range:'Page numbers', rangeTip:'Example: 1-3, 7, 9. Leave blank for all pages. No duplicate page numbers.',
  turn:'Clockwise rotation', name:'Output filename', ready:'PDF ready', out:'Download PDF', save:'Save to My Files', start:'Create PDF', stop:'Cancel', retry:'Read files again',
  inspecting:'Reading PDF files', working:'Creating your PDF…', cancelled:'Cancelled. Your original files have not changed.', submitted:'Sent to the upload queue. Check Tasks for progress.',
  note:'Files are processed on this device. Nothing is uploaded unless you choose Save to My Files.',
  scope:'Exports page content. Forms, annotations, signatures and bookmarks are not preserved. This is not a redaction tool.',
  order:'Files merge from top to bottom. Use the arrow buttons to change their order.', extra:'Choose a single PDF for this task.',
  err:{choose:'Choose two or more PDFs to merge, or one PDF to extract or rotate.',limit:'The input exceeds the file count or size limit.',pages:'Choose PDFs with 1–600 pages in total.',format:'This is not a supported PDF, or the file is damaged.',locked:'Password-protected or encrypted PDFs are not supported.',range:'Invalid page range. Use existing page numbers without duplicates.',angle:'Choose a supported rotation.',output:'The result exceeds 64 MiB. Try fewer pages.',timeout:'Processing took too long and was stopped. Try a smaller document.',failed:'Could not process this PDF. Try a smaller, valid file.'},
}
const vi:typeof en={
  title:'Công cụ PDF',lead:'Ghép tài liệu, tách các trang đã chọn hoặc xoay trang. Tệp gốc không thay đổi.',
  merge:'Ghép PDF',split:'Tách trang',rotate:'Xoay trang',step:'1. Chọn thao tác',sources:'2. Chọn tài liệu',options:'3. Thiết lập kết quả',
  pick:'Chọn các tệp PDF',single:'Chọn một tệp PDF',drop:'hoặc thả vào đây',hint:'Tối đa 20 PDF, mỗi tệp 25 MiB, tổng 48 MiB và 600 trang.',
  empty:'Chưa chọn tệp PDF.',up:'Di chuyển lên',down:'Di chuyển xuống',remove:'Bỏ tệp',pages:'trang',range:'Số trang',rangeTip:'Ví dụ: 1-3, 7, 9. Để trống để chọn tất cả. Không nhập trùng số trang.',
  turn:'Xoay theo chiều kim đồng hồ',name:'Tên tệp kết quả',ready:'Đã tạo PDF',out:'Tải PDF về máy',save:'Lưu vào Tệp của tôi',start:'Tạo PDF',stop:'Hủy',retry:'Đọc lại các tệp',
  inspecting:'Đang đọc tệp PDF',working:'Đang tạo PDF…',cancelled:'Đã hủy. Các tệp gốc không thay đổi.',submitted:'Đã đưa vào hàng đợi tải lên. Xem tiến trình trong Tác vụ.',
  note:'Tệp được xử lý trên thiết bị này. Chỉ gửi lên kho khi bạn chọn Lưu vào Tệp của tôi.',
  scope:'Chỉ xuất nội dung trang. Không giữ biểu mẫu, chú thích, chữ ký và dấu trang. Đây không phải công cụ che dữ liệu mật.',
  order:'Tệp được ghép từ trên xuống dưới. Dùng nút mũi tên để đổi thứ tự.',extra:'Chọn một tệp PDF cho thao tác này.',
  err:{choose:'Cần ít nhất hai PDF để ghép, hoặc một PDF để tách, xoay trang.',limit:'Vượt giới hạn số tệp hoặc dung lượng.',pages:'Tổng số trang phải nằm trong khoảng 1–600.',format:'Định dạng PDF không được hỗ trợ hoặc tệp bị hỏng.',locked:'Không hỗ trợ PDF có mật khẩu hoặc đã mã hóa.',range:'Khoảng trang không hợp lệ. Chọn trang có trong tài liệu và không trùng số.',angle:'Chọn một góc xoay được hỗ trợ.',output:'Kết quả vượt 64 MiB. Hãy chọn ít trang hơn.',timeout:'Đã dừng vì xử lý quá lâu. Hãy thử tài liệu nhỏ hơn.',failed:'Không xử lý được PDF. Hãy thử tệp nhỏ hơn, đúng định dạng.'},
}
const modes:PdfMode[]=['merge','split','rotate']
const mode=ref<PdfMode>('merge'),files=shallowRef<File[]>([]),counts=ref<number[]>([]),range=ref(''),angle=ref(90),name=ref('DriveCloud-PDF')
const state=ref<'idle'|'reading'|'ready'|'working'>('idle'),error=ref<Failure|null>(null),note=ref<'cancelled'|'submitted'|null>(null),progress=ref(0)
const result=shallowRef<{file:File,url:string,pages:number}|null>(null),saveOpen=ref(false),input=ref<HTMLInputElement|null>(null)
let worker:Worker|null=null,timer:ReturnType<typeof setTimeout>|undefined
const busy=computed(()=>state.value==='reading'||state.value==='working')
function clearOutput(){ if(result.value)URL.revokeObjectURL(result.value.url);result.value=null;saveOpen.value=false;note.value=null }
function stopWorker(){ clearTimeout(timer);worker?.terminate();worker=null }
function fail(code:Failure){stopWorker();state.value='idle';counts.value=[];error.value=code}
function deadline(){clearTimeout(timer);timer=setTimeout(()=>fail('timeout'),60000)}

function inspect(){
  stopWorker();clearOutput();counts.value=[];error.value=null;progress.value=0
  if(!files.value.length){state.value='idle';return}
  try{worker=new Worker(new URL('../pdf/pdf.worker.ts',import.meta.url),{type:'module'})
    const current=worker
    current.onmessage=(e)=>{
      if(current!==worker)return
      const m=e.data
      if(m.type==='error'){const code:Failure=Object.prototype.hasOwnProperty.call(en.err,m.code)?m.code:'failed';if(m.retryable){clearTimeout(timer);error.value=code;state.value='ready'}else fail(code);return}
      if(m.type==='progress'){progress.value=m.done;return}
      clearTimeout(timer)
      if(m.type==='ready'){counts.value=m.counts;state.value='ready'}
      if(m.type==='result'){
        const file=new File([m.buffer],pdfName(name.value),{type:'application/pdf'})
        result.value={file,url:URL.createObjectURL(file),pages:m.pages};state.value='ready'
      }
    }
    current.onerror=()=>{if(current===worker)fail('failed')}
    state.value='reading';deadline();current.postMessage({type:'inspect',files:files.value,mode:mode.value})
  }catch{fail('failed')}
}
function pick(list:File[]){
  if(!list.length)return
  const next=mode.value==='merge'?[...files.value,...list]:list
  if((mode.value!=='merge'&&next.length!==1)||next.length>20||next.some(f=>f.size<1||f.size>25*1024**2)||next.reduce((a,f)=>a+f.size,0)>48*1024**2){error.value=mode.value!=='merge'&&next.length!==1?'choose':'limit';return}
  files.value=next;inspect()
}
function changeMode(m:PdfMode){if(mode.value===m)return;mode.value=m;range.value='';if(m!=='merge'&&files.value.length>1)files.value=[];inspect()}
function choose(e:Event){const el=e.currentTarget as HTMLInputElement;pick(Array.from(el.files??[]));el.value=''}
function reorder(i:number,delta:number){const a=[...files.value],j=i+delta;if(!a[i]||!a[j])return;[a[i],a[j]]=[a[j]!,a[i]!];files.value=a;inspect()}
function remove(i:number){files.value=files.value.filter((_,j)=>j!==i);inspect()}
function cancel(){stopWorker();clearOutput();counts.value=[];error.value=null;state.value='idle';note.value='cancelled'}
function run(){if(!worker||state.value!=='ready')return;clearOutput();error.value=null;state.value='working';deadline();worker.postMessage({type:'run',mode:mode.value,range:range.value,angle:angle.value})}
watch([name,range,angle],()=>{clearOutput();error.value=null})
onBeforeUnmount(()=>{stopWorker();clearOutput()})
</script>
<template>
  <main class="workspace-fluid pdf-tool">
    <header><h1>{{ t.title }}</h1><p>{{t.lead}}</p></header>
    <div class="pdf-grid">
      <section class="pdf-card">
        <h2>{{t.step}}</h2>
        <div class="pdf-tabs" role="group" :aria-label="t.step"><button v-for="m in modes" :key="m" type="button" :aria-pressed="m===mode" @click="changeMode(m)">{{t[m]}}</button></div>
        <h2>{{t.sources}}</h2>
        <input ref="input" type="file" accept="application/pdf,.pdf" :multiple="mode==='merge'" hidden @change="choose">
        <button type="button" class="pdf-drop" @click="input?.click()" @dragover.prevent @drop.prevent="pick(Array.from($event.dataTransfer?.files??[]))"><strong>{{mode==='merge'?t.pick:t.single}}</strong><span>{{t.drop}}</span></button>
        <p class="pdf-muted">{{t.hint}}</p><p v-if="mode==='merge'&&files.length" class="pdf-muted">{{t.order}}</p>
        <ol v-if="files.length" class="pdf-list">
          <li v-for="(f,i) in files" :key="i"><div class="pdf-filename"><strong>{{i+1}}. {{f.name}}</strong><small>{{(f.size/1024).toLocaleString(locale,{maximumFractionDigits:1})}} KiB<span v-if="counts[i]"> · {{counts[i]}} {{t.pages}}</span></small></div>
            <div class="pdf-actions"><template v-if="mode==='merge'">
              <button type="button" :aria-label="t.up+': '+f.name" :title="t.up" :disabled="i===0" @click="reorder(i,-1)">↑</button>
              <button type="button" :aria-label="t.down+': '+f.name" :title="t.down" :disabled="i===files.length-1" @click="reorder(i,1)">↓</button></template>
              <button type="button" :aria-label="t.remove+': '+f.name" :title="t.remove" @click="remove(i)">×</button>
            </div></li>
        </ol><p v-else class="pdf-muted">{{t.empty}}</p>
      </section>
      <section class="pdf-card"><h2>{{t.options}}</h2>
        <label v-if="mode!=='merge'">{{t.range}}<input v-model="range" maxlength="4096" :disabled="busy" placeholder="1-3, 7, 9"><small>{{t.rangeTip}}</small></label>
        <label v-if="mode==='rotate'">{{t.turn}}<select v-model.number="angle" :disabled="busy"><option v-for="a in [90,180,270]" :value="a" :key="a">{{a}}°</option></select></label>
        <label>{{t.name}}<input v-model="name" maxlength="110" :disabled="busy" placeholder="DriveCloud-PDF"></label>
        <p role="alert" v-if="error" class="pdf-error">{{t.err[error]}}</p>
        <div class="pdf-row"><button class="pdf-primary" type="button" :disabled="state!=='ready'||(mode==='merge'&&files.length<2)" @click="run">{{t.start}}</button>
        <button v-if="busy" type="button" @click="cancel">{{t.stop}}</button>
        <button v-else-if="files.length&&state==='idle'" type="button" @click="inspect">{{t.retry}}</button></div>
        <p role="status" aria-live="polite"><span v-if="state==='reading'">{{t.inspecting}} ({{progress}}/{{files.length}})…</span><span v-else-if="state==='working'">{{t.working}}</span><span v-else-if="note">{{t[note]}}</span></p>
        <div v-if="result" class="pdf-result"><strong role="status">{{t.ready}} · {{result.pages}} {{t.pages}}</strong><small>{{result.file.name}}</small><div class="pdf-row"><a :href="result.url" :download="result.file.name">{{t.out}}</a><button type="button" @click="saveOpen=true">{{t.save}}</button></div></div>
        <p class="pdf-muted">{{t.note}}</p><p class="pdf-muted">{{t.scope}}</p>
      </section>
    </div>
    <SaveToolOutputDialog v-if="saveOpen&&result" :file="result.file" @queued="note='submitted'" @close="saveOpen=false"/>
  </main>
</template>
<style scoped>
.pdf-tool{--line:color-mix(in srgb,currentColor 17%,transparent);--tint:color-mix(in srgb,currentColor 4%,transparent);color:inherit;min-width:0;width:100%;padding-bottom:1.5rem}.pdf-tool h1{font-size:clamp(1.5rem,3vw,2rem);font-weight:750;line-height:1.2}.pdf-tool header p,.pdf-muted,.pdf-tool small{opacity:.8}.pdf-tool h2{font-weight:700;font-size:1.08rem;margin:0 0 .55rem}.pdf-tool header p{margin-top:.4rem}.pdf-grid{display:grid;grid-template-columns: minmax(0,1.15fr) minmax(0,1fr);gap:1rem;align-items:start;margin-top:1.2rem}.pdf-card{min-width:0;border:1px solid var(--line);border-radius:1rem;padding:clamp(.85rem,2vw,1.5rem);background:var(--tint)}.pdf-tool button,.pdf-result a,.pdf-tool input:not([hidden]),.pdf-tool select{min-height:44px;border:1px solid var(--line);border-radius:.65rem;padding:.45rem .8rem;color:inherit;background:transparent}.pdf-tool button:enabled,.pdf-result a{cursor:pointer}.pdf-tool button:disabled{opacity:.48;cursor:not-allowed}.pdf-tool :is(button,a,input,select):focus-visible{outline:3px solid #3089e8;outline-offset:2px}.pdf-tabs,.pdf-row,.pdf-actions{display:flex;flex-wrap:wrap;gap:.4rem}.pdf-tabs{margin-bottom:1.3rem}.pdf-tabs button{flex:1}.pdf-tabs button[aria-pressed=true],.pdf-tool button.pdf-primary,.pdf-result a{background:#205bc5;color:white;border-color:transparent}.pdf-drop{width:100%;display:grid;place-content:center;gap:.3rem;border-style:dashed!important;min-height:100px!important}.pdf-drop span,.pdf-muted,.pdf-tool small{font-size:.875rem;line-height:1.45}.pdf-muted,.pdf-tool p[role=status]:not(:empty){margin:.7rem 0 0}.pdf-list{margin:.75rem 0 0;padding:0;list-style:none}.pdf-list li{display:flex;align-items:center;gap:.5rem;justify-content:space-between;border-top:1px solid var(--line);padding:.5rem 0}.pdf-filename,.pdf-result{min-width:0;overflow-wrap:anywhere}.pdf-filename small,.pdf-result small{display:block}.pdf-actions{flex:none}.pdf-actions button{width:44px;padding:0;font-size:1.1rem}.pdf-tool label{display:grid;gap:.3rem;margin-bottom:1rem;font-weight:600}.pdf-tool label small{font-weight:400}.pdf-tool input:not([hidden]),.pdf-tool select{width:100%;min-width:0}.pdf-tool select option{color:CanvasText;background:Canvas}.pdf-error{color:#b42318;margin-bottom:.7rem}.dark .pdf-error{color:#ffada6}.pdf-result{border-top:1px solid var(--line);margin-top:1rem;padding-top:1rem}.pdf-result .pdf-row{margin-top:.6rem}.pdf-result a{display:inline-flex;align-items:center;text-decoration:none}@media(max-width:820px){.pdf-grid{grid-template-columns:minmax(0,1fr)}}@media(max-width:460px){.pdf-list li{align-items:flex-start;flex-wrap:wrap}.pdf-actions{margin-left:auto}.pdf-tabs button{padding:.45rem .35rem}.pdf-row>*{flex:1;text-align:center;justify-content:center}}
</style>