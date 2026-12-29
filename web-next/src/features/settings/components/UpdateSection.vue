<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/shared/api/apiClient'
import { updateMilestone, isHostOnly207 } from './updateProgress'
type Identity = {version:string; sequence:number}
type Candidate = Identity & {release_id:string; manifest_sha256:string; artifact_sha256:string; notes:string[]}
type Transaction = {id:string; phase:string; target:Identity}
type View = {installed:Identity; candidate:Candidate|null; transaction:Transaction|null; can_apply:boolean}
const {locale} = useI18n()
const vi = computed(()=>locale.value.toLowerCase().startsWith('vi'))
const tr=(a:string,b:string)=>vi.value?a:b
const view=ref<View|null>(null),password=ref(''),busy=ref(false),checked=ref(false),error=ref(''),waiting=ref(false),maintenance=ref(''),monitoringMaintenance=ref(false),manualCheck=ref(false)
let alive=true, polling=false, timer:ReturnType<typeof setTimeout>|undefined
let changed=0
const term=(p:string)=>['complete','rolled_back','blocked','manual_recovery','manual_forward'].includes(p)
const unresolved=computed(()=>waiting.value||monitoringMaintenance.value||!!(view.value?.transaction&&!term(view.value.transaction.phase)))
const candidate=computed(()=>view.value?.can_apply?view.value.candidate:null)
const observedProgress=computed(()=>updateMilestone({
 authenticatedPhase:view.value?.transaction?.phase,
 maintenancePhase:maintenance.value||undefined,
 currentStatus:!!view.value&&!busy.value&&!error.value&&!waiting.value&&!monitoringMaintenance.value,
 completeMatchesInstalled:!!view.value?.transaction&&view.value.installed.version===view.value.transaction.target?.version&&view.value.installed.sequence===view.value.transaction.target?.sequence,
}))
const hostOnlyRelease=computed(()=>!!view.value?.candidate&&!view.value.can_apply&&isHostOnly207(view.value.candidate))
const lastConfirmedVersion=computed(()=>busy.value||!!error.value||unresolved.value||!!maintenance.value||!!(view.value?.transaction&&view.value.transaction.phase!=='complete'))
const progressLabel=computed(()=>tr('Tiến độ theo mốc hệ thống đã xác nhận','Progress by system-confirmed milestones'))

const phaseText=(p:string)=>({
 accepted:tr('Đã nhận yêu cầu cập nhật.','Update accepted.'),
 preparing:tr('Đang chuẩn bị cập nhật.','Preparing update.'),
 maintenance_pending:tr('Đang chuyển sang chế độ bảo trì.','Entering maintenance.'),
 draining:tr('Đang chờ các tác vụ hiện tại hoàn tất.','Waiting for current jobs to finish.'),
 stop_pending:tr('Đang dừng bản hiện tại an toàn.','Stopping the current version safely.'),
 saving:tr('Đang sao lưu dữ liệu.','Backing up data.'),snapshot_pending:tr('Đang sao lưu dữ liệu.','Backing up data.'),
 checking:tr('Đang kiểm tra phiên bản mới.','Checking the new version.'),trial_pending:tr('Đang thử bản mới trên bản sao dữ liệu.','Testing the new version on a copy.'),
 switching:tr('Đang chuyển phiên bản.','Switching versions.'),activate_pending:tr('Đang kích hoạt bản mới.','Activating the new version.'),open_pending:tr('Đang xác minh trước khi mở lại.','Verifying before reopening.'),
 complete:tr('Cập nhật thành công.','Update completed.'),
 rollback_pending:tr('Đang quay lại phiên bản trước.','Restoring the previous version.'),
 rolled_back:tr('Đã quay lại phiên bản trước.','The previous version was restored.'),
 blocked:tr('Đã dừng cập nhật trước khi chuyển bản.','The update stopped before switching versions.'),
 manual_recovery:tr('Cần quản trị viên kiểm tra. Không cập nhật lại.','Operator review required. Do not reapply.'),
 manual_forward:tr('Cần tiếp tục khôi phục bản hiện tại. Không quay lui dữ liệu.','Forward recovery required. Do not restore older data.'),
 waiting:tr('Bảo trì tiếp tục. Đang chờ xác nhận.','Maintenance continues. Waiting for confirmation.')
}[p]||tr('Đang chờ xác nhận từ hệ thống.','Waiting for system confirmation.'))
function reason(code:string){switch(code){
 case 'update_reauth_denied':return tr('Mật khẩu quản trị không được chấp nhận.','Admin password not accepted.')
 case 'update_not_provisioned':return tr('Bộ cập nhật chưa được cài trên máy chủ.','The update service is not provisioned.')
 case 'update_admin_session_required':return tr('Cần phiên đăng nhập quản trị còn hiệu lực.','A current administrator session is required.')
 case 'update_not_dispatched':return tr('Yêu cầu chưa được gửi tới bộ cập nhật. Hãy kiểm tra lại.','The request did not reach the updater. Check again.')
 case 'update_csrf_or_origin':return tr('Phiên xác minh không hợp lệ. Hãy tải lại trang.','Request verification failed. Reload the page.')
 case 'update_busy':case 'update_rate_limited':return tr('Đang có lượt kiểm tra hoặc cập nhật; vui lòng chờ.','Another check or update is running. Please wait.')
 case 'update_release_rejected':case 'update_candidate_changed':return tr('Không thể dùng bản đã chọn. Hãy kiểm tra lại bản phát hành.','This release is not applicable. Check again.')
 default:return tr('Chưa xác minh được trạng thái bộ cập nhật.','Could not verify updater status.')
}}
function parsed(e:unknown):string{const r=e as {status?:number;body?:{error?:string}};const s=r?.body?.error||'';if(r?.status===401)return 'update_admin_session_required';if(r?.status===403&&(s==='csrf token missing'||s==='csrf token invalid'))return 'update_csrf_or_origin';return s}
function valid(v:View){return v&&typeof v.installed?.version==='string'&&typeof v.can_apply==='boolean'&&('transaction' in v)&&('candidate' in v)&&(!v.transaction||v.transaction.phase!=='complete'||(v.installed.version===v.transaction.target?.version&&v.installed.sequence===v.transaction.target?.sequence))}
// Store only public release identity and the prior id, never an admin password,
// ticket, notes, or session. A lost POST response is never automatically retried.
const pendingKey='drivecloudv2.pending-update.v2'
let awaitingTarget='',priorID='',submittedAt=0
function remember(target:string,prior:string){awaitingTarget=target;priorID=prior;submittedAt=Date.now();manualCheck.value=false;try{sessionStorage.setItem(pendingKey,JSON.stringify([target,prior,submittedAt]))}catch{/* storage unavailable */}}
function clearPending(){awaitingTarget='';priorID='';submittedAt=0;manualCheck.value=false;waiting.value=false;try{sessionStorage.removeItem(pendingKey)}catch{/* no storage */}}
function resetForLogin(){clearPending();password.value='';view.value=null;maintenance.value='';monitoringMaintenance.value=false}
function adopt(v:View){if(!valid(v))throw Error('invalid');view.value=v;maintenance.value='';monitoringMaintenance.value=false;error.value='';if(v.transaction&&awaitingTarget&&v.transaction.id!==priorID&&v.transaction.target.version===awaitingTarget)clearPending()}
async function publicPhase(){
 maintenance.value='';const gen=changed
 try{
  const res=await fetch('/.well-known/drivecloud-update-status',{credentials:'omit',cache:'no-store',redirect:'error',signal:AbortSignal.timeout(3500)})
  if(!res.ok||!res.headers.get('content-type')?.startsWith('application/json'))return
  const m=await res.json();if(alive&&gen===changed&&m.maintenance===true&&['preparing','saving','checking','switching','waiting'].includes(m.phase)){maintenance.value=m.phase;monitoringMaintenance.value=true}
 }catch{/* no guessed progress */}
}
async function poll(){
 if(!alive||polling||busy.value)return
 polling=true;const gen=changed
 try{const v=await api.get<View>('/api/update/status',undefined,{cache:'no-store',redirect:'error',signal:AbortSignal.timeout(6000)});if(alive&&gen===changed)adopt(v)}
 catch(e){if(alive&&gen===changed){const code=parsed(e);if(code==='update_admin_session_required'||(e as {status?:number}).status===401){resetForLogin();error.value='update_admin_session_required'}else{error.value=code||'unavailable';await publicPhase()}}}
 finally{if(waiting.value&&Date.now()-submittedAt>=45000)manualCheck.value=true;polling=false;schedule()}
}
function schedule(){clearTimeout(timer);if(alive&&(unresolved.value||!!maintenance.value))timer=setTimeout(()=>void poll(),manualCheck.value?15000:2500)}
async function main(){
 if(busy.value||unresolved.value||!alive)return

 if(candidate.value&&!password.value)return
 busy.value=true;changed++;error.value=''
 try{if(candidate.value){
    const c=candidate.value;const pass=password.value;password.value=''
    remember(c.version,view.value?.transaction?.id||'');waiting.value=true
    const v=await api.post<View>('/api/update/apply',{release_id:c.release_id,manifest_sha256:c.manifest_sha256,artifact_sha256:c.artifact_sha256,password:pass},{cache:'no-store',redirect:'error',_csrfRetried:true,signal:AbortSignal.timeout(24000)})
    if(alive){adopt(v);if(v.transaction?.target.version!==c.version)throw Error('no acceptance')}
  }else{
    const v=await api.post<View>('/api/update/check',undefined,{cache:'no-store',redirect:'error',signal:AbortSignal.timeout(24000)})
    if(alive){adopt(v);checked.value=true}
  }}
 catch(e){if(!alive)return; const code=parsed(e)
  if(waiting.value){if(['update_not_dispatched','update_admin_session_required','update_csrf_or_origin','update_reauth_denied','update_candidate_changed','update_rate_limited','update_release_rejected','update_invalid_request','update_no_release','update_busy','update_not_provisioned','update_recovery_required'].includes(code)){clearPending();if(code==='update_admin_session_required'){resetForLogin()}else if(code==='update_candidate_changed'||code==='update_not_dispatched'){view.value=null;checked.value=false}}}
  error.value=code||'unavailable'
 }finally{if(alive){busy.value=false;schedule()}}
}
onMounted(()=>{try{const [t,id,stamp]=JSON.parse(sessionStorage.getItem(pendingKey)||'[]');if(typeof t==='string'&&/^2[.]\d{1,6}[.]\d{1,6}$/.test(t)&&typeof id==='string'&&(!id||/^[0-9a-f]{32}$/.test(id))){awaitingTarget=t;priorID=id;submittedAt=Number.isSafeInteger(stamp)&&stamp>0&&stamp<=Date.now()?stamp:Date.now()-45000;waiting.value=true;manualCheck.value=Date.now()-submittedAt>=45000}}catch{/* no persisted pending */}
 void poll()})
onBeforeUnmount(()=>{alive=false;clearTimeout(timer);password.value=''})
</script>
<template>
 <section class="min-w-0 space-y-4" aria-live="polite">
  <p v-if="view" class="text-sm">{{ lastConfirmedVersion ? tr('Phiên bản ứng dụng được xác nhận lần cuối','Last confirmed application version') : tr('Phiên bản ứng dụng đang chạy','Running application version') }}: <strong>{{view.installed.version}}</strong></p>
  <div v-if="observedProgress!==null" class="rounded-lg border border-slate-200 bg-slate-50 p-3 dark:border-slate-700 dark:bg-slate-800/60">
   <div class="flex flex-wrap items-baseline justify-between gap-2 text-sm">
    <span class="font-medium">{{progressLabel}}</span>
    <strong class="tabular-nums">{{observedProgress.lowerBound?'≥ ':''}}{{observedProgress.percent}}%</strong>
   </div>
   <progress class="mt-2 block h-3 w-full overflow-hidden rounded-full accent-blue-600" max="100" :value="observedProgress.percent" :aria-label="progressLabel" :aria-valuetext="(observedProgress.lowerBound?tr('Ít nhất ','At least '):'')+observedProgress.percent+'%'"></progress>
   <p class="mt-2 text-xs text-slate-600 dark:text-slate-300">{{tr('Phần trăm theo mốc đã ghi nhận, không phải lượng dữ liệu hay thời gian còn lại.','Percent reflects recorded milestones, not bytes or estimated time remaining.')}}</p>
  </div>
  <p v-if="maintenance" role="status">{{phaseText(maintenance)}}</p>
  <div v-else-if="manualCheck" role="status"><p>{{tr('Chưa xác nhận được hệ thống đã nhận yêu cầu. Không gửi lại. Nếu trạng thái không đổi, hãy đối chiếu nhật ký của bộ cập nhật.','Acceptance could not be confirmed. Do not resubmit. If unchanged, reconcile the updater journal.')}}</p><button type="button" class="underline" @click="poll">{{tr('Kiểm tra trạng thái','Check status')}}</button></div>
  <p v-else-if="waiting||monitoringMaintenance" role="status">{{tr('Đang chờ xác nhận yêu cầu. Không bấm cập nhật lại.','Waiting for confirmation. Do not submit another update.')}}</p>
  <p v-else-if="view?.transaction&&!error&&!busy" role="status">{{phaseText(view.transaction.phase)}} <span>{{view.transaction.phase==='rolled_back'?view.installed.version:view.transaction.target.version}}</span></p>
  <template v-if="view?.candidate && !unresolved">
   <h3 class="font-bold">{{tr('Bản phát hành đã xác minh','Verified release')}} {{view.candidate.version}}</h3>
   <p v-if="hostOnlyRelease" class="text-sm text-amber-700 dark:text-amber-300">{{tr('Bản này chỉ dành cho bộ điều phối trên máy chủ, không áp dụng cho phiên bản ứng dụng đang chạy. Việc hiển thị bản phát hành không có nghĩa là đã cài đặt.','This is a host-only compatibility release, not applicable to the running application. Displaying it does not mean it is installed.')}}</p>
   <p v-else-if="!view.can_apply" class="text-sm text-slate-600 dark:text-slate-300">{{tr('Hiện chưa thể áp dụng bản phát hành này.','This verified release cannot currently be applied.')}}</p>
   <ul v-if="view.candidate.notes?.length" class="list-disc pl-5"><li v-for="(note,i) in view.candidate.notes" :key="i">{{note}}</li></ul>
  </template>
  <p v-else-if="checked && view && !unresolved && !view.candidate">{{tr('Bạn đang dùng bản mới nhất.','Your installation is up to date.')}}</p>
  <p v-if="error && !maintenance && !waiting && !monitoringMaintenance" role="alert">{{reason(error)}}</p>
  <form class="space-y-3" @submit.prevent="main">
   <label v-if="candidate&&!unresolved" class="block text-sm">{{tr('Xác nhận bằng mật khẩu quản trị','Confirm with your administrator password')}}
    <input v-model="password" type="password" autocomplete="current-password" maxlength="72" class="block w-full rounded border p-2 dark:bg-slate-900" required>
   </label>
   <button type="submit" class="btn-primary min-h-11" :disabled="busy||unresolved||!!maintenance||error==='update_admin_session_required'||error==='update_not_provisioned'||(!!candidate&&!password)">{{ busy||unresolved||maintenance ? tr('Đang xử lý…','Working…') : candidate ? tr('Cập nhật','Update') : tr('Kiểm tra cập nhật','Check for updates') }}</button>
  </form>
 </section>
</template>
