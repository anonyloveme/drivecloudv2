<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import SaveToolOutputDialog from '../components/SaveToolOutputDialog.vue'
import { IMAGE_LIMITS, outputName, validDimensions, type ImageFailure, type ImageFormat } from '../lib/imageStudio'
import type { StudioReply, StudioRequest } from '../lib/imageStudioWorker'

const { locale }=useI18n({useScope:'global'})
const en={
  title:'Image Studio', desc:'Resize, compress and convert a still image. Compare the result before saving.',
  badge:'Processed on this device', note:'Nothing is uploaded unless you choose Save to DriveCloud.',
  drop:'Choose an image or drop one here', limits:'Still JPEG, PNG or WebP · up to 16 MiB, 16 megapixels and 8,192 px per side.',
  choose:'Choose image', replace:'Replace image', clear:'Clear', cancel:'Cancel and clear', input:'Original', output:'Result',
  opts:'Output settings', fmt:'Format', width:'Width (px)', height:'Height (px)', lock:'Keep aspect ratio',
  quality:'Quality', qnote:'Lower quality generally gives a smaller file.', png:'PNG is lossless. Quality settings do not apply.',
  background:'JPEG background', flatten:'Transparent pixels are filled with this colour. JPEG does not support transparency.',
  meta:'Re-encoding pixels omits original EXIF/GPS metadata. Animation is not supported.',
  create:'Generate image', read:'Reading image…', processing:'Generating result…', placeholder:'Your comparison appears here after you generate an image.',
  invalidDim:'Use whole positive dimensions within 8,192 px per side and 16 megapixels.',
  smaller:'smaller', larger:'larger', same:'Same size', download:'Download', drive:'Save to DriveCloud',
  submitted:'Submitted to the upload queue. Check Tasks for the final result.',
  fail:'Could not process this image.', unsupported:'Choose a still JPEG, PNG or WebP. SVG, GIF and other formats are not supported.',
  animated:'Animated and multi-picture images are not supported. Choose a still image.',
  invalid:'This image is incomplete, corrupt or unsupported by your browser.',
  size:'Choose a file no larger than 16 MiB.', pixels:'Image dimensions exceed the 8,192 px / 16 megapixel limit.',
  unavailable:'This browser does not support the required image worker. Try an up-to-date browser.',
  encoder:'This browser could not encode the selected format. Choose another format.',
  settings:'Check your output settings.', none:'No result yet', unit:'px', busyTimeout:'Processing took too long. Try a smaller image.',
  ready:'Image ready.', done:'Result ready.', one:'Choose one image at a time.', resultAlt:'Converted image preview', sourceAlt:'Original image preview',
  smallNote:'A conversion is not always smaller than the original.'
}
const vi: typeof en={
  title:'Công cụ ảnh',desc:'Đổi kích thước, nén và chuyển định dạng ảnh tĩnh. So sánh kết quả trước khi lưu.',
  badge:'Xử lý trên thiết bị này',note:'Ảnh chỉ được gửi đi nếu bạn chọn Lưu vào DriveCloud.',
  drop:'Chọn hoặc thả một ảnh vào đây',limits:'JPEG, PNG hoặc WebP tĩnh · tối đa 16 MiB, 16 triệu điểm ảnh và 8.192 px mỗi chiều.',
  choose:'Chọn ảnh', replace:'Đổi ảnh', clear:'Bỏ ảnh',cancel:'Hủy và bỏ ảnh',input:'Ảnh gốc',output:'Kết quả',opts:'Thiết lập đầu ra',
  fmt:'Định dạng',width:'Chiều rộng (px)',height:'Chiều cao (px)', lock:'Giữ tỷ lệ ảnh',quality:'Chất lượng',
  qnote:'Chất lượng thấp thường cho tệp nhỏ hơn.',png:'PNG giữ nguyên chất lượng điểm ảnh và không có thanh chỉnh chất lượng.',
  background:'Màu nền JPEG',flatten:'Vùng trong suốt sẽ dùng màu nền này vì JPEG không hỗ trợ trong suốt.',
  meta:'Ảnh kết quả không sao chép siêu dữ liệu EXIF/GPS gốc. Không hỗ trợ ảnh động.',
  create:'Tạo ảnh kết quả',read:'Đang đọc ảnh…',processing:'Đang tạo ảnh…',placeholder:'Ảnh so sánh sẽ hiện ở đây sau khi bạn tạo kết quả.',
  invalidDim:'Nhập số nguyên dương, không quá 8.192 px mỗi chiều và 16 triệu điểm ảnh.',
  smaller:'nhỏ hơn', larger:'lớn hơn', same:'Cùng dung lượng', download:'Tải xuống',drive:'Lưu vào DriveCloud',
  submitted:'Đã gửi vào hàng đợi tải lên. Xem kết quả cuối trong Tác vụ.',
  fail:'Không xử lý được ảnh.',unsupported:'Chọn ảnh JPEG, PNG hoặc WebP tĩnh. Không hỗ trợ SVG, GIF và các định dạng khác.',
  animated:'Không hỗ trợ ảnh động hoặc tệp chứa nhiều ảnh. Hãy chọn ảnh tĩnh.',
  invalid:'Ảnh không đầy đủ, bị lỗi hoặc trình duyệt không đọc được.',size:'Chọn tệp không quá 16 MiB.',
  pixels:'Ảnh vượt quá 8.192 px mỗi chiều hoặc 16 triệu điểm ảnh.',
  unavailable:'Trình duyệt không hỗ trợ công cụ xử lý ảnh này. Hãy thử trình duyệt mới hơn.',
  encoder:'Trình duyệt không xuất được định dạng đã chọn. Hãy chọn định dạng khác.',
  settings:'Kiểm tra thiết lập đầu ra.', none:'Chưa có kết quả',unit:'px',busyTimeout:'Xử lý quá lâu. Hãy thử ảnh nhỏ hơn.',
  ready:'Ảnh đã sẵn sàng.',done:'Đã tạo ảnh kết quả.',one:'Vui lòng chọn mỗi lần một ảnh.', resultAlt:'Xem trước ảnh kết quả',sourceAlt:'Xem trước ảnh gốc',
  smallNote:'Tệp sau khi chuyển đổi không phải lúc nào cũng nhỏ hơn tệp gốc.'
}
const c=computed(()=>locale.value.toLowerCase().startsWith('vi')?vi:en)
const picker=ref<HTMLInputElement|null>(null),src=shallowRef<File|null>(null), resultFile=shallowRef<File|null>(null)
const inputUrl=ref(''),outputUrl=ref(''),inputWidth=ref(0),inputHeight=ref(0),inputMime=ref<ImageFormat>('image/jpeg')
const format=ref<ImageFormat>('image/webp'),width=ref<number>(0),height=ref<number>(0),quality=ref(82),bg=ref('#ffffff'),locked=ref(true)
const phase=ref<'empty'|'reading'|'ready'|'encoding'>('empty'),error=ref<ImageFailure|'busyTimeout'|'one'|null>(null)
const submitted=ref(false),saveOpen=ref(false),drag=ref(false)
let worker:Worker|null=null,timer:ReturnType<typeof setTimeout>|undefined
const processing=computed(()=>phase.value==='reading'||phase.value==='encoding')
const dimensionsOK=computed(()=>validDimensions(width.value,height.value))
const names:Record<ImageFormat,string>={'image/jpeg':'JPEG','image/webp':'WebP','image/png':'PNG'}
function pretty(v:number) {
  if(v<1024) return v+' B'
  const u=v<1024**2?'KiB':'MiB', n=v/(u==='KiB'?1024:1024**2)
  return new Intl.NumberFormat(locale.value,{maximumFractionDigits:2}).format(n)+' '+u
}
const comparison=computed(()=>{if(!src.value?.size||!resultFile.value)return ''
  const delta=resultFile.value.size-src.value.size
  return delta===0?c.value.same:new Intl.NumberFormat(locale.value,{style:'percent',maximumFractionDigits:1}).format(Math.abs(delta)/src.value.size)+' '+(delta<0?c.value.smaller:c.value.larger)
})
function revoke(url:string) {if(url)URL.revokeObjectURL(url)}
function clearOutput(){revoke(outputUrl.value);outputUrl.value='';resultFile.value=null;saveOpen.value=false;submitted.value=false}
function reset(){clearTimeout(timer);worker?.terminate();worker=null;clearOutput();revoke(inputUrl.value);inputUrl.value='';src.value=null;phase.value='empty';error.value=null;inputWidth.value=0;inputHeight.value=0;drag.value=false;if(picker.value)picker.value.value=''}
function timeout(){clearTimeout(timer);timer=setTimeout(()=>{reset();error.value='busyTimeout'},90000)}
function send(message:StudioRequest){worker!.postMessage(message)}
function pick(files:FileList|null){if(!files?.length)return
  if(files.length!==1){error.value='one';return}
  const file=files.item(0);if(!file)return
  reset()
  if(!file.size||file.size>IMAGE_LIMITS.bytes){error.value=file.size?'size':'invalid';return}
  if(typeof Worker==='undefined'){error.value='unavailable';return}
  src.value=file;phase.value='reading';locked.value=true
  try{
    const own=new Worker(new URL('../lib/imageStudioWorker.ts',import.meta.url),{type:'module'});worker=own
    own.onerror=()=>{if(worker===own){reset();error.value='unavailable'}}
    own.onmessage=(ev:MessageEvent<StudioReply>)=>{
      if(worker!==own)return
      clearTimeout(timer);const r=ev.data
      if(r.type==='error'){
        if(phase.value==='reading'){reset()}else{phase.value='ready'}
        error.value=r.code;return
      }
      if(r.type==='ready'){
        inputWidth.value=r.width;inputHeight.value=r.height;inputMime.value=r.mime;width.value=r.width;height.value=r.height
        format.value=r.mime==='image/png'?'image/png':'image/webp'
        inputUrl.value=URL.createObjectURL(r.preview);phase.value='ready';return
      }
      clearOutput()
      resultFile.value=new File([r.blob],outputName(file.name,r.mime),{type:r.mime})
      outputUrl.value=URL.createObjectURL(r.blob);phase.value='ready'
    }
    send({type:'load',file});timeout()
  }catch{reset();error.value='unavailable'}
}
function change(axis:'w'|'h',event:Event){
  const n=(event.target as HTMLInputElement).valueAsNumber
  const v=Number.isFinite(n)?n:0
  if(axis==='w'){width.value=v;if(locked.value && v>0)height.value=Math.max(1,Math.round(v*inputHeight.value/inputWidth.value))}
  else{height.value=v;if(locked.value && v>0)width.value=Math.max(1,Math.round(v*inputWidth.value/inputHeight.value))}
}
function lock(){locked.value=!locked.value;if(locked.value&&width.value>0)height.value=Math.max(1,Math.round(width.value*inputHeight.value/inputWidth.value))}
function encode(){
  if(!worker||phase.value!=='ready'||!dimensionsOK.value)return
  clearOutput();phase.value='encoding';error.value=null
  try{send({type:'encode',options:{mime:format.value,width:width.value,height:height.value,quality:quality.value,background:bg.value}});timeout()}
  catch{reset();error.value='unavailable'}
}
function dropped(e:DragEvent){drag.value=false;pick(e.dataTransfer?.files||null)}
watch([format,width,height,quality,bg],()=>{clearOutput();if(phase.value==='ready')error.value=null})
onBeforeUnmount(reset)
</script>

<template>
  <section class="w-full min-w-0 space-y-4 p-3 sm:p-5 lg:p-6">
    <header class="flex flex-wrap items-start justify-between gap-3">
      <div class="min-w-0"><h1 class="text-2xl font-extrabold tracking-tight sm:text-3xl">{{ c.title }}</h1>
      <p class="mt-1 text-sm text-slate-600 dark:text-slate-300">{{ c.desc }}</p></div>
      <span class="rounded-full bg-emerald-50 px-3 py-1.5 text-sm font-semibold text-emerald-800 dark:bg-emerald-950 dark:text-emerald-200">{{ c.badge }}</span>
    </header>
    <p class="text-sm text-slate-600 dark:text-slate-300">{{ c.note }}</p>
    <input ref="picker" class="hidden" type="file" accept="image/jpeg,image/png,image/webp,.jpg,.jpeg,.png,.webp" @change="pick(($event.target as HTMLInputElement).files)" />
    <div class="rounded-2xl border-2 border-dashed p-4 transition-colors sm:p-5" :class="drag ? 'border-primary-500 bg-primary-50 dark:bg-slate-800' : 'border-slate-300 bg-white dark:border-slate-700 dark:bg-slate-900'" @dragover.prevent="drag=true" @dragleave="drag=false" @drop.prevent="dropped">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="min-w-0 flex-1 basis-64"><h2 class="break-words font-bold"><bdi v-if="src">{{ src.name }}</bdi><template v-else>{{ c.drop }}</template></h2>
          <p class="mt-1 text-xs text-slate-600 dark:text-slate-300">{{ c.limits }}</p></div>
        <div class="flex flex-wrap gap-2"><button class="btn-outline min-h-11" type="button" @click="picker?.click()">{{ src?c.replace:c.choose }}</button>
          <button v-if="src" class="btn-outline min-h-11" type="button" @click="reset">{{ processing?c.cancel:c.clear }}</button></div>
      </div>
    </div>
    <p v-if="error" role="alert" class="rounded-xl bg-red-50 p-3 text-sm text-red-800 dark:bg-red-950 dark:text-red-200">{{ c[error] }}</p>
    <p v-if="processing" role="status" class="text-sm text-primary-700 dark:text-primary-200">{{ phase==='reading'?c.read:c.processing }}</p>
    <div v-if="inputUrl" class="grid min-w-0 items-start gap-4 xl:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_minmax(16rem,0.78fr)]">
      <article class="min-w-0 rounded-2xl border border-slate-200 bg-white p-4 dark:border-slate-700 dark:bg-slate-900">
        <h2 class="mb-3 font-bold">{{ c.input }}</h2>
        <div class="image-studio-preview"><img :src="inputUrl" :alt="c.sourceAlt" /></div>
        <p class="mt-3 text-sm">{{ names[inputMime] }} · {{ inputWidth }} × {{ inputHeight }} px · {{ pretty(src!.size) }}</p>
      </article>
      <article class="min-w-0 rounded-2xl border border-slate-200 bg-white p-4 dark:border-slate-700 dark:bg-slate-900 max-xl:order-3">
        <h2 class="mb-3 font-bold">{{ c.output }}</h2>
        <div class="image-studio-preview"><img v-if="outputUrl" :src="outputUrl" :alt="c.resultAlt" /><p v-else class="px-4 text-center text-sm">{{ c.placeholder }}</p></div>
        <template v-if="resultFile">
          <p role="status" class="mt-3 text-sm">{{ names[format] }} · {{ width }} × {{ height }} px · {{ pretty(resultFile.size) }} <strong>({{ comparison }})</strong></p>
          <p class="mt-1 truncate text-xs" :title="resultFile.name"><bdi>{{ resultFile.name }}</bdi></p>
          <div class="mt-3 flex flex-wrap gap-2"><a class="btn-primary min-h-11" :href="outputUrl" :download="resultFile.name">{{ c.download }}</a>
          <button type="button" class="btn-outline min-h-11" @click="saveOpen=true">{{ c.drive }}</button></div>
          <p v-if="submitted" role="status" class="mt-2 text-sm">{{ c.submitted }}</p>
        </template>
      </article>
      <form class="min-w-0 rounded-2xl border border-slate-200 bg-white p-4 dark:border-slate-700 dark:bg-slate-900" @submit.prevent="encode">
        <fieldset class="min-w-0 space-y-3" :disabled="processing">
          <legend class="mb-2 font-bold">{{ c.opts }}</legend>
          <label class="field">{{ c.fmt }}<select v-model="format" class="image-studio-control"><option v-for="(name,value) in names" :key="value" :value="value">{{ name }}</option></select></label>
          <div class="grid grid-cols-2 gap-2">
            <label class="field">{{ c.width }}<input class="image-studio-control" type="number" min="1" :max="IMAGE_LIMITS.side" step="1" required :value="width || ''" @input="change('w',$event)"></label>
            <label class="field">{{ c.height }}<input class="image-studio-control" type="number" min="1" :max="IMAGE_LIMITS.side" step="1" required :value="height || ''" @input="change('h',$event)"></label>
          </div>
          <label class="flex min-h-11 cursor-pointer items-center gap-2 text-sm"><input type="checkbox" :checked="locked" @change="lock" />{{ c.lock }}</label>
          <p v-if="!dimensionsOK" role="alert" class="text-sm text-red-700 dark:text-red-300">{{ c.invalidDim }}</p>
          <label v-if="format!=='image/png'" class="field">{{ c.quality }} · {{ quality }}%<input v-model.number="quality" class="min-h-11 w-full" type="range" min="1" max="100" step="1" /> <small>{{ c.qnote }}</small></label>
          <p v-else class="text-xs">{{ c.png }}</p>
          <label v-if="format==='image/jpeg'" class="field">{{ c.background }}<input v-model="bg" type="color" class="h-11 w-full rounded-lg" /><small>{{ c.flatten }}</small></label>
          <button type="submit" class="btn-primary min-h-11 w-full" :disabled="!dimensionsOK||processing">{{ processing?c.processing:c.create }}</button>
        </fieldset>
        <p class="mt-3 text-xs text-slate-600 dark:text-slate-300">{{ c.meta }} {{ c.smallNote }}</p>
      </form>
    </div>
    <SaveToolOutputDialog v-if="saveOpen && resultFile" :file="resultFile" @close="saveOpen=false" @queued="submitted=true" />
  </section>
</template>

<style scoped>
.image-studio-preview{display:grid;place-items:center;min-height:9rem;aspect-ratio:4/3;overflow:hidden;border-radius:.75rem;background-color:#f1f5f9;background-image:repeating-conic-gradient(#e2e8f0 0 25%,transparent 0 50%);background-size:16px 16px;color:#334155}
.image-studio-preview img{width:100%;height:100%;object-fit:contain;min-height:0}
:global(.dark .image-studio-preview){background-color:#1e293b;background-image:repeating-conic-gradient(#29384c 0 25%,transparent 0 50%);color:#e2e8f0}
.field{display:flex;flex-direction:column;gap:.25rem;font-size:.875rem;min-width:0}
.image-studio-control{min-height:44px;width:100%;min-width:0;padding:.4rem .65rem;border:1px solid #94a3b8;border-radius:.6rem;background:transparent;color:inherit}
.image-studio-control option{color:#0f172a;background:#fff}
:global(.dark .image-studio-control option){color:#f1f5f9;background:#1e293b}
</style>