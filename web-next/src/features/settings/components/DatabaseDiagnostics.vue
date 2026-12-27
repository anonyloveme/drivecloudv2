<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { API_BASE } from '@/shared/config'
const {locale}=useI18n()
const vi=computed(()=>locale.value.startsWith('vi'))
const tr=(v:string,e:string)=>vi.value?v:e
type DatabaseInfo={engine:'sqlite'|'external';connected:boolean;quick_check:boolean;database_bytes?:number}
const db=ref<DatabaseInfo|null>(null),busy=ref(false),loading=ref(false),error=ref(''),checked=ref(false)
const ctl=new AbortController()
async function refresh(){
 loading.value=true;error.value='';checked.value=false
 try {const r=await fetch(API_BASE+'/api/settings/database/status',{signal:ctl.signal,credentials:'same-origin',cache:'no-store',redirect:'error'});if(!r.ok)throw Error('unavailable')
 const j=await r.json() as DatabaseInfo;if(j.connected!==true||!['sqlite','external'].includes(j.engine))throw Error('unavailable');db.value=j
 }catch{if(!ctl.signal.aborted){db.value=null;error.value='unavailable'}}finally{loading.value=false}
}
async function check(){
 if(!db.value?.quick_check||busy.value)return
 busy.value=true;checked.value=false;error.value=''
 try{const c=document.cookie.match(/(?:^|; )csrf_token=([^;]*)/);if(!c)throw Error('session')
 const r=await fetch(API_BASE+'/api/settings/database/check',{method:'POST',headers:{'X-CSRF-Token':decodeURIComponent(c[1]!),'Accept':'application/json'},signal:ctl.signal,credentials:'same-origin',cache:'no-store',redirect:'error'})
 const j=await r.json();if(!r.ok||j.result!=='ok'||j.check!=='sqlite_quick_check')throw Error(['check_failed','check_running'].includes(j.error)?j.error:'inconclusive');checked.value=true
 }catch(e){if(!ctl.signal.aborted)error.value=e instanceof Error?e.message:'inconclusive'}finally{busy.value=false}
}
const errorText=computed(()=>error.value==='check_failed'?tr('Kiểm tra phát hiện lỗi. Không khôi phục hoặc ghi đè dữ liệu; hãy kiểm tra bản sao ngoại tuyến.','Check found an error. Do not overwrite the database; inspect an offline copy.'):error.value==='check_running'?tr('Một lượt kiểm tra đang chạy.','A check is already running.'):error.value==='session'?tr('Phiên bảo mật đã hết hạn. Tải lại trang.','Security session expired. Reload this page.'):tr('Chưa xác minh được. Thử lại sau; kết quả này không khẳng định cơ sở dữ liệu bị hỏng.','Could not verify. Retry later; this does not imply corruption.'))
onMounted(()=>void refresh());onBeforeUnmount(()=>ctl.abort())
</script>
<template>
 <aside class="mb-6 rounded-xl border border-slate-200 p-4 dark:border-slate-700" aria-labelledby="db-diag-title">
  <h3 id="db-diag-title" class="font-semibold">{{tr('Cơ sở dữ liệu','Database')}}</h3>
  <p v-if="loading" role="status">{{tr('Đang đọc trạng thái…','Reading database status…')}}</p>
  <p v-else-if="db">{{db.engine==='sqlite'?'SQLite':tr('Cơ sở dữ liệu ngoài','External database')}} · {{tr('Đã kết nối','Connected')}}<span v-if="typeof db.database_bytes==='number'"> · {{(db.database_bytes/1048576).toLocaleString(vi?'vi-VN':'en-US',{maximumFractionDigits:2})}} MiB</span></p>
  <p class="text-sm text-slate-500">{{tr('Kiểm tra nhanh SQLite chỉ đọc dữ liệu. Kết quả không thay cho việc kiểm thử khôi phục bản sao.','SQLite quick check is read-only. It is not a backup restoration test.')}}</p>
  <div class="mt-2 flex flex-wrap gap-2"><button type="button" :disabled="busy||loading" @click="refresh" class="min-h-11 rounded-lg border px-3">{{tr('Làm mới trạng thái','Refresh status')}}</button>
  <button v-if="db?.quick_check" type="button" :disabled="busy||loading" @click="check" class="min-h-11 rounded-lg border px-3">{{busy?tr('Đang kiểm tra…','Checking…'):tr('Kiểm tra nhanh','Run quick check')}}</button></div>
  <p v-if="checked" role="status" class="text-emerald-700 dark:text-emerald-400">{{tr('Kiểm tra nhanh SQLite: đạt.','SQLite quick check passed.')}}</p>
  <p v-if="error" role="alert" class="text-red-600 dark:text-red-400">{{errorText}}</p>
 </aside>
</template>
