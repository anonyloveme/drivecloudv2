<script setup lang="ts">
/**
 * StepQrScan — hiển thị QR code để scan.
 */
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Loader2 } from '@lucide/vue'
import { qrImageUrl } from '../api/setupApi'

const props = defineProps<{ authState: string; qrUrl?: string; errorCode?:string; loading?:boolean }>()
const emit = defineEmits<{ cancel: []; retry: []; editApi: [] }>()
const { t } = useI18n()

// Telegram hands out a new token every ~30s; the backend only has a QR to draw
// once it has one (state `qr_ready`), so key the URL on the token itself. When
// the token changes the <img> src changes and the browser fetches a fresh PNG.
const qrSrc = computed(() => qrImageUrl() + '?t=' + encodeURIComponent(props.qrUrl || 'pending'))
const imgFailed = ref(false)

watch(
  () => props.qrUrl,
  () => {
    imgFailed.value = false
  },
)

const hasQR = computed(
  () => !!props.qrUrl && ['qr', 'qr_ready', 'verifying'].includes(props.authState),
)
const isVerifying = computed(() => props.authState === 'verifying')
const invalidApi=computed(()=>['API_ID_INVALID','API_HASH_INVALID','API_ID_PUBLISHED_FLOOD'].includes(props.errorCode??''))
const failure=computed(()=>{
 if(invalidApi.value)return t('setup.qr_invalid_api')
 if(props.errorCode==='NETWORK_UNAVAILABLE'||props.errorCode==='QR_TIMEOUT')return t('setup.qr_connection_error')
 if(props.errorCode==='SETUP_SESSION_REQUIRED')return t('setup.qr_session_error')
 if(props.errorCode==='FLOOD_WAIT')return t('setup.qr_flood_error')
 if(props.errorCode||imgFailed.value)return t('setup.qr_generic_error')
 return ''
})
</script>

<template>
  <div class="space-y-4 text-center">
    <h2 class="text-lg font-semibold">{{ t('setup.qr_title') }}</h2>
    <p class="text-sm text-slate-500">{{ t('setup.qr_desc') }}</p>

    <div class="flex justify-center py-4">
      <div
        v-if="hasQR && !failure"
        class="relative flex h-56 w-56 items-center justify-center rounded-xl border-2 border-dashed border-slate-300 bg-white dark:border-slate-600 dark:bg-slate-900"
      >
        <img
          :key="props.qrUrl"
          :src="qrSrc"
          :alt="t('setup.qr_code')"
          class="h-52 w-52"
          @error="imgFailed = true"
        />
        <div
          v-if="isVerifying"
          class="absolute inset-0 flex items-center justify-center rounded-xl bg-white/80 dark:bg-slate-900/80"
        >
          <Loader2 :size="32" class="animate-spin text-primary-500" />
        </div>
      </div>
      <div
        v-else-if="!failure"
        class="flex h-56 w-56 items-center justify-center rounded-xl bg-slate-100 dark:bg-slate-800"
      >
        <Loader2 :size="32" class="animate-spin text-slate-400" />
      </div>
    </div>

    <div v-if="failure" role="alert" class="rounded-xl bg-rose-50 p-3 text-sm text-rose-700 dark:bg-rose-500/10 dark:text-rose-300">{{failure}}</div>
    <button v-if="failure && !invalidApi" :disabled="loading" class="btn-primary w-full" @click="emit('retry')">{{t('retry')}}</button>
    <button v-if="invalidApi" class="btn-primary w-full" @click="emit('editApi')">{{t('setup.qr_edit_api')}}</button>
    <p v-if="!failure" class="text-xs text-slate-400">{{ t('setup.qr_scan_hint') }}</p>

    <button
      class="w-full rounded-lg px-4 py-2.5 text-sm font-medium text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
      @click="emit('cancel')"
    >
      {{ t('cancel') }}
    </button>
  </div>
</template>
