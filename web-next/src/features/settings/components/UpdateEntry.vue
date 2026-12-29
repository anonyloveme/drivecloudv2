<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/shared/api/apiClient'
import UpdateSection from './UpdateSection.vue'

type Challenge = { challenge_id: string; expires_unix: number; version: string }
const { locale } = useI18n()
const tr = (vi: string, en: string) => locale.value.toLowerCase().startsWith('vi') ? vi : en
const privateEntry = window.location.origin === 'http://localhost:18191'
const state = ref<'normal'|'loading'|'ready'|'unavailable'|'authorized'|'unknown'>(privateEntry ? 'loading' : 'normal')
const busy = ref(false), challenge = ref<Challenge|null>(null), remaining = ref(0)
const expired = computed(() => remaining.value <= 0)
let alive = true
let interval: ReturnType<typeof setInterval>|undefined
const opts = {cache:'no-store' as const, redirect:'error' as const, _csrfRetried:true}
function tick() { remaining.value = challenge.value ? Math.max(0, challenge.value.expires_unix - Math.floor(Date.now()/1000)) : 0 }

async function availability() {
  if (!privateEntry || !alive || state.value === 'unknown' || state.value === 'authorized') return
  try {
    const r = await api.get<{available:boolean}>('/api/update/bootstrap/availability', undefined, {...opts, signal:AbortSignal.timeout(6000)})
    if (alive) state.value = r.available === true ? 'ready' : 'unavailable'
  } catch(e) {
    if (alive) state.value = (e as {status?:number}).status === 404 ? 'normal' : 'unavailable'
  }
}
async function begin() {
  if (state.value!=='ready' || busy.value || challenge.value || !alive) return
  busy.value=true
  try {
    const ch=await api.post<Challenge>('/api/update/bootstrap/begin', undefined, {...opts,signal:AbortSignal.timeout(10000)})
    const now=Math.floor(Date.now()/1000)
    if (!ch || !/^[a-f0-9]{64}$/.test(ch.challenge_id) || /^0+$/.test(ch.challenge_id) || ch.version!=='2.0.2' || !Number.isSafeInteger(ch.expires_unix) || ch.expires_unix<=now || ch.expires_unix>now+120) throw Error('invalid response')
    if (alive) {challenge.value=ch;tick()}
  } catch { if(alive) state.value='unknown' }
  finally {if (alive) busy.value=false}
}
async function confirm() {
  if (!alive || busy.value || state.value!=='ready' || !challenge.value || expired.value) return
  busy.value=true
  const challenge_id=challenge.value.challenge_id
  // Do not replay a lost POST. A root-protected receipt is authoritative.
  challenge.value=null
  try {
    const r=await api.post<{authorized:boolean}>('/api/update/bootstrap/confirm',{challenge_id},{...opts,signal:AbortSignal.timeout(15000)})
    if(alive) state.value=r.authorized===true?'authorized':'unknown'
  } catch { if(alive) state.value='unknown' }
  finally { if(alive) busy.value=false }
}
onMounted(()=>{ void availability();if(privateEntry)interval=setInterval(tick,1000) })
onBeforeUnmount(()=>{ alive=false;clearInterval(interval);challenge.value=null })
</script>

<template>
  <UpdateSection v-if="state==='normal'" />
  <section v-else class="min-w-0 space-y-4" aria-live="polite">
    <h2 class="text-lg font-semibold">{{tr('Kích hoạt bộ cập nhật (một lần)','Enable the updater (one time)')}}</h2>
    <p class="text-sm">{{tr('Chỉ dành cho quản trị viên chính trong chế độ bảo trì. Việc xác nhận không tự động cài đặt bất kỳ bản phát hành nào.','Primary administrator only, during maintenance. Authorizing does not automatically install a release.')}}</p>
    <p v-if="state==='loading'">{{tr('Đang kiểm tra yêu cầu xác nhận…','Checking authorization availability…')}}</p>
    <p v-if="state==='unavailable'">{{tr('Chưa có yêu cầu xác nhận hợp lệ. Hãy đợi bộ cài kiểm tra hoặc tiếp tục trên địa chỉ chính thức sau khi bảo trì kết thúc.','There is no available authorization request. Wait for the installer, or return to the official site once maintenance ends.')}}</p>
    <button v-if="state==='unavailable'" type="button" class="btn-secondary min-h-11" @click="availability">{{tr('Kiểm tra lại','Check again')}}</button>
    <button v-if="state==='ready'&&!challenge" type="button" class="btn-primary min-h-11" :disabled="busy" @click="begin">{{tr('Bắt đầu xác nhận','Start authorization')}}</button>
    <div v-if="state==='ready'&&challenge" class="space-y-3">
      <p>{{tr('Phiên bản cài đặt:','Installed version:')}} <strong>{{challenge.version}}</strong></p>
      <p>{{expired?tr('Yêu cầu đã hết hạn. Không chạy lại tự động.','Authorization expired. No automatic retry.'):tr('Xác nhận còn hiệu lực (giây):','Authorization expires in (seconds):')+' '+remaining}}</p>
      <button type="button" class="btn-primary min-h-11" :disabled="busy||expired" @click="confirm">{{tr('Xác nhận quyền quản trị','Authorize as administrator')}}</button>
    </div>
    <p v-if="state==='authorized'" role="status">{{tr('Đã xác nhận quyền quản trị. Đang chờ máy chủ hoàn tất kích hoạt bộ cập nhật.','Administrator authorization accepted. Waiting for the server to finish enabling the updater.')}}</p>
    <p v-if="state==='unknown'" role="alert">{{tr('Chưa xác định được kết quả. Không gửi lại yêu cầu. Hãy đợi máy chủ kiểm tra biên nhận.','The result is unknown. Do not resubmit. Wait for the server to check its receipt.')}}</p>
  </section>
</template>
