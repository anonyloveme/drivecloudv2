<script setup lang="ts">
/**
 * YtdlpTab — tab tải video qua yt-dlp.
 */
import { ref, computed, onMounted } from 'vue'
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

const { t } = useI18n()

const destPath = defineModel<string>('destPath', { default: '/' })
const emit = defineEmits<{ taskStarted: [taskId: string] }>()

const ytdlpEnabled = ref(false)
const ytdlpUrl = ref('')
const ytdlpLoading = ref(false)
const ytdlpInfo = ref<YTDLPInfo | null>(null)
const ytdlpError = ref('')
const selectedFormat = ref<YTDLPFormat | null>(null)
const downloadType = ref<'video' | 'audio'>('video')
const hasCookies = ref(false)
const cookieUploading = ref(false)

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

onMounted(async () => {
  try {
    const status = await ytdlpStatus()
    ytdlpEnabled.value = status.enabled
    if (status.enabled) {
      const cs = await ytdlpCookiesStatus()
      hasCookies.value = cs.has_cookie
    }
  } catch {
    /* ignore */
  }
})

async function fetchFormats() {
  if (!ytdlpUrl.value.trim()) return
  ytdlpLoading.value = true
  ytdlpInfo.value = null
  ytdlpError.value = ''
  selectedFormat.value = null
  try {
    ytdlpInfo.value = await ytdlpFormats(ytdlpUrl.value.trim())
  } catch (e: unknown) {
    ytdlpError.value = (e as { body?: { error?: string } }).body?.error ?? 'fetch_failed'
  } finally {
    ytdlpLoading.value = false
  }
}

async function startYtdlpDownload() {
  if (!ytdlpUrl.value || !selectedFormat.value) return
  ytdlpLoading.value = true
  try {
    const resp = await ytdlpDownload(
      ytdlpUrl.value,
      selectedFormat.value.format_id,
      downloadType.value,
      destPath.value,
    )
    emit('taskStarted', resp.task_id)
  } catch {
    /* ignore */
  } finally {
    ytdlpLoading.value = false
  }
}

async function handleCookieUpload(e: Event) {
  const input = e.target as HTMLInputElement
  if (!input.files?.length) return
  cookieUploading.value = true
  try {
    await ytdlpUploadCookies(input.files[0]!)
    hasCookies.value = true
  } catch {
    /* ignore */
  } finally {
    cookieUploading.value = false
    input.value = ''
  }
}

async function removeCookies() {
  try {
    await ytdlpDeleteCookies()
    hasCookies.value = false
  } catch {
    /* ignore */
  }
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
      {{ t('remote.ytdlp_not_available') }}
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
            <label
              class="cursor-pointer rounded px-2 py-1 text-xs text-primary-600 hover:bg-primary-50 dark:hover:bg-primary-900/20"
            >
              <Upload :size="12" class="mr-1 inline" />
              {{ t('remote.upload_cookies') }}
              <input type="file" class="hidden" accept=".txt,.json" @change="handleCookieUpload" />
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
              <p class="text-xs text-slate-400">
                {{ ytdlpInfo.uploader }} · {{ formatDuration(ytdlpInfo.duration) }}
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
          <div
            v-for="fmt in filteredFormats"
            :key="fmt.format_id"
            class="flex cursor-pointer items-center justify-between rounded-lg px-3 py-2 text-sm transition-colors"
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
          </div>
        </div>

        <button
          class="flex items-center gap-2 rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700 disabled:opacity-50"
          :disabled="!selectedFormat || ytdlpLoading"
          @click="startYtdlpDownload"
        >
          <Download :size="16" />
          {{ t('remote.start_download') }}
        </button>
      </div>
    </template>
  </div>
</template>
