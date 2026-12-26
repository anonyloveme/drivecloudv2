<script setup lang="ts">
/**
 * YtdlpTab — tab tải video qua yt-dlp.
 */
import { ref, computed, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Upload, Download } from '@lucide/vue'
import {
  ytdlpStatus,
  ytdlpFormats,
  ytdlpDownload,
  ytdlpCookiesStatus,
  ytdlpUploadCookies,
  ytdlpDeleteCookies,
  type YTDLPInfo,
  type YTDLPFormat,
} from '../api/remoteApi'
import FormatFilter from './FormatFilter.vue'

const { t, te } = useI18n()

const destPath = defineModel<string>('destPath', { default: '/' })
const emit = defineEmits<{ taskStarted: [taskId: string] }>()

const ytdlpEnabled = ref(false)
const reviewRequired=ref(false)
const ytdlpUrl = ref('')
const ytdlpLoading = ref(false)
const ytdlpInfo = ref<YTDLPInfo | null>(null)
const ytdlpError = ref('')
const selectedFormat = ref<YTDLPFormat | null>(null)
const downloadType = ref<'video' | 'audio'>('video')
const hasCookies = ref(false)
const cookieUploading = ref(false)
const cookiesEnabled = ref(false)
const cookieProtected = ref(false)
const useCookies = ref(false)
const infoTarget = ref('')
const infoUseCookies = ref(false)
let infoEpoch = 0
function clearPreview() { infoEpoch++; ytdlpInfo.value = null; selectedFormat.value = null; infoTarget.value = '' }
watch([ytdlpUrl,useCookies], clearPreview)
function errorText(e: unknown): string { const code=(e as {body?:{error?:string}}).body?.error; return code&&te('remote.'+code)?t('remote.'+code):t('remote.worker_failed') }

// ── Format filter state ──
const filterType = ref<'all' | 'video' | 'audio'>('all')
const filterRes = ref('')

const filteredFormats = computed(() => {
  if (!ytdlpInfo.value) return []
  let fmts = ytdlpInfo.value.formats
  // Filter by type
  if (filterType.value === 'video') {
    fmts = fmts.filter((f) => f.vcodec !== 'none' && f.resolution !== 'audio only')
  } else if (filterType.value === 'audio') {
    fmts = fmts.filter(
      (f) => f.vcodec === 'none' || f.resolution === 'audio only' || f.acodec !== 'none',
    )
  }
  // Filter by resolution
  if (filterRes.value) {
    fmts = fmts.filter((f) => f.resolution === filterRes.value)
  }
  return fmts
})

async function refreshAvailability() {
  try {
    const status = await ytdlpStatus()
    ytdlpEnabled.value = status.enabled === true
    reviewRequired.value=status.review_required===true
    cookiesEnabled.value = status.cookies_enabled === true
    if (status.enabled) {
      const cs = await ytdlpCookiesStatus()
      hasCookies.value = cs.has_cookie === true
      cookieProtected.value = cs.protected === true
      cookiesEnabled.value = cs.cookies_enabled === true
    }
    if (!cookiesEnabled.value || !cookieProtected.value) useCookies.value = false
  } catch { ytdlpEnabled.value=false; cookiesEnabled.value=false; useCookies.value=false }
}
onMounted(refreshAvailability)

async function fetchFormats() {
  if (!ytdlpUrl.value.trim() || ytdlpLoading.value || !ytdlpEnabled.value) return
  clearPreview()
  const epoch=infoEpoch, target=ytdlpUrl.value.trim(), cookies=useCookies.value
  ytdlpLoading.value = true
  ytdlpError.value = ''
  try {
    const result=await ytdlpFormats(target,cookies)
    if (infoEpoch===epoch && ytdlpUrl.value.trim()===target && useCookies.value===cookies && /^[a-f0-9]{32}$/.test(result.info_job_id)) {
      ytdlpInfo.value=result; infoTarget.value=target; infoUseCookies.value=cookies
    }
  } catch(e: unknown) { if (epoch===infoEpoch) ytdlpError.value=errorText(e) }
  finally { ytdlpLoading.value = false }
}

async function startYtdlpDownload() {
  if (!ytdlpEnabled.value || !selectedFormat.value || !ytdlpInfo.value || ytdlpLoading.value || ytdlpUrl.value.trim()!==infoTarget.value || useCookies.value!==infoUseCookies.value) return
  ytdlpLoading.value = true; ytdlpError.value=''
  try {
    const resp = await ytdlpDownload(infoTarget.value,selectedFormat.value.format_id,downloadType.value,destPath.value,ytdlpInfo.value.info_job_id,infoUseCookies.value)
    if (!/^rw_[a-f0-9-]{36}$/.test(resp.task_id) || resp.status!=='started') throw Error('unconfirmed admission')
    emit('taskStarted',resp.task_id)
  } catch(e:unknown) { ytdlpError.value=errorText(e) }
  finally { ytdlpLoading.value=false }
}

async function handleCookieUpload(e: Event) {
  const input=e.target as HTMLInputElement
  if (!input.files?.length || !cookiesEnabled.value) return
  cookieUploading.value=true; ytdlpError.value=''
  try { await ytdlpUploadCookies(input.files[0]!); useCookies.value=false; clearPreview(); await refreshAvailability() }
  catch(ex:unknown){ytdlpError.value=errorText(ex)}
  finally {cookieUploading.value=false; input.value=''}
}
async function removeCookies(){
 try {await ytdlpDeleteCookies();useCookies.value=false;clearPreview();await refreshAvailability()}
 catch(e:unknown){ytdlpError.value=errorText(e)}
}

function formatDuration(sec: number): string {
  const m = Math.floor(sec / 60)
  const s = Math.floor(sec % 60)
  return `${m}:${s.toString().padStart(2, '0')}`
}
</script>

<template>
  <div class="w-full min-w-0 space-y-4">
    <div
      v-if="!ytdlpEnabled"
      class="rounded-lg bg-amber-50 p-4 text-sm text-amber-700 dark:bg-amber-900/20 dark:text-amber-300"
    >
      {{ t(reviewRequired ? 'remote.worker_review_required' : 'remote.worker_not_ready') }}
      <button type="button" class="ml-2 min-h-11 underline" @click="refreshAvailability">{{ t('remote.worker_check_ready') }}</button>
    </div>

    <template v-else>
      <!-- Cookie management -->
      <div class="rounded-lg border border-slate-200 p-3 dark:border-slate-700">
        <div class="flex items-center justify-between">
          <span class="text-sm">
            {{ t('remote.cookies') }}:
            {{ hasCookies ? t('remote.cookies_set') : t('remote.cookies_none') }}
          </span>
          <div class="flex min-w-0 flex-wrap gap-2">
            <label v-if="cookiesEnabled && !cookieUploading"
              class="cursor-pointer rounded px-2 py-1 text-xs text-primary-600 hover:bg-primary-50 dark:hover:bg-primary-900/20"
            >
              <Upload :size="12" class="mr-1 inline" />
              {{ t('remote.upload_cookies') }}
              <input type="file" class="hidden" accept=".txt" @change="handleCookieUpload" />
            </label>
            <button
              v-if="hasCookies"
              class="rounded px-2 py-1 text-xs text-red-500 hover:bg-red-50"
              @click="removeCookies"
            >
              {{ t('delete') }}
            </button>
          </div>
        </div>
        <p v-if="cookiesEnabled" class="mt-2 text-xs text-slate-500">{{ t('remote.worker_cookie_scoped_hint') }}</p>
        <p v-if="!cookiesEnabled" class="mt-2 text-xs text-amber-700 dark:text-amber-300">{{ t('remote.worker_cookie_unavailable') }}</p>
        <p v-else-if="hasCookies && !cookieProtected" class="mt-2 text-xs text-amber-700 dark:text-amber-300">{{ t('remote.worker_cookie_requires_protected_file') }}</p>
        <label v-if="cookiesEnabled && hasCookies && cookieProtected" class="mt-2 flex min-h-11 items-center gap-2 text-sm"><input v-model="useCookies" type="checkbox" />{{ t('remote.worker_use_cookies') }}</label>
      </div>

      <div>
        <label class="mb-1 block text-sm font-medium">{{ t('remote.video_url') }}</label>
        <div class="flex min-w-0 flex-wrap gap-2">
          <input
            v-model="ytdlpUrl"
            class="min-h-11 min-w-0 flex-[1_1_12rem] rounded-lg border border-slate-300 px-3 py-2.5 text-sm dark:border-slate-600 dark:bg-slate-700"
            placeholder="https://youtube.com/watch?v=..."
            @keydown.enter="fetchFormats"
          />
          <button
            class="rounded-lg bg-slate-200 px-4 py-2 text-sm font-medium hover:bg-slate-300 dark:bg-slate-600"
            :disabled="ytdlpLoading || !ytdlpUrl.trim()"
            @click="fetchFormats"
          >
            {{ ytdlpLoading ? '...' : t('remote.fetch_formats') }}
          </button>
        </div>
      </div>

      <div
        v-if="ytdlpError"
        class="rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-900/20"
      >
        {{ ytdlpError }}
      </div>

      <!-- Video info + format picker -->
      <div v-if="ytdlpInfo" class="space-y-3">
        <div class="rounded-lg border border-slate-200 p-4 dark:border-slate-700">
          <div class="flex flex-wrap gap-4">
            <img
              v-if="ytdlpInfo.thumbnail"
              :src="ytdlpInfo.thumbnail"
              class="h-20 w-32 rounded object-cover"
            />
            <div>
              <p class="font-medium">{{ ytdlpInfo.title }}</p>
              <p v-if="ytdlpInfo.uploader || ytdlpInfo.duration" class="text-xs text-slate-400">
                {{ ytdlpInfo.uploader || '' }} · {{ ytdlpInfo.duration ? formatDuration(ytdlpInfo.duration) : '' }}
              </p>
            </div>
          </div>
        </div>

        <!-- Download type -->
        <div class="flex min-w-0 flex-wrap gap-2">
          <button
            class="rounded-lg px-3 py-1.5 text-sm font-medium"
            :class="
              downloadType === 'video'
                ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30'
                : 'bg-slate-100 dark:bg-slate-700'
            "
            @click="downloadType = 'video'"
          >
            {{ t('remote.video') }}
          </button>
          <button
            class="rounded-lg px-3 py-1.5 text-sm font-medium"
            :class="
              downloadType === 'audio'
                ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30'
                : 'bg-slate-100 dark:bg-slate-700'
            "
            @click="downloadType = 'audio'"
          >
            {{ t('remote.audio_only') }}
          </button>
        </div>

        <!-- Format filter -->
        <FormatFilter
          :formats="ytdlpInfo.formats"
          :model-type="filterType"
          :model-res="filterRes"
          @update:model-type="filterType = $event"
          @update:model-res="filterRes = $event"
        />

        <!-- Format list -->
        <div class="max-h-48 space-y-1 overflow-y-auto">
          <button
            v-for="fmt in filteredFormats"
            :key="fmt.format_id"
            type="button"
            :aria-pressed="selectedFormat?.format_id === fmt.format_id"
            class="flex min-h-11 w-full cursor-pointer items-center justify-between rounded-lg px-3 py-2 text-sm transition-colors"
            :class="
              selectedFormat?.format_id === fmt.format_id
                ? 'bg-primary-50 ring-1 ring-primary-300 dark:bg-primary-900/20'
                : 'hover:bg-slate-50 dark:hover:bg-slate-800'
            "
            @click="selectedFormat = fmt"
          >
            <span>{{ fmt.resolution || fmt.format_note || fmt.format_id }}</span>
            <span class="text-xs text-slate-400">
              {{ fmt.ext }} ·
              {{
                fmt.filesize
                  ? `${(fmt.filesize / 1024 / 1024).toFixed(1)} MB`
                  : fmt.filesize_approx
                    ? `~${(fmt.filesize_approx / 1024 / 1024).toFixed(1)} MB`
                    : '—'
              }}
            </span>
          </button>
        </div>

        <button
          class="flex min-h-11 items-center gap-2 rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
          :disabled="!selectedFormat || ytdlpLoading || ytdlpUrl.trim() !== infoTarget || useCookies !== infoUseCookies"
          @click="startYtdlpDownload"
        >
          <Download :size="16" />
          {{ t('remote.start_download') }}
        </button>
      </div>
    </template>
  </div>
</template>
