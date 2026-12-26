<script setup lang="ts">
/**
 * RemoteView — trang Remote / Import.
 * Compose 4 tab components + shared dest-path + task result + cancel.
 */
import { ref, inject, computed, type Ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { Link, Film, Magnet, Cloud, Globe2, Loader2, CheckCircle2, AlertCircle, X } from '@lucide/vue'
import PageHero from '@/shared/components/PageHero.vue'
import type { TaskUpdate } from '@/shared/types'
import { cancelUpload } from '@/features/upload/api/uploadApi'
import { useUploadQueue } from '@/features/upload/composables/useUploadQueue'
import { googleImportPercent } from '../utils/googleImportProgress'
import GoogleImportTaskDetails from '../components/GoogleImportTaskDetails.vue'
import UrlUploadTab from '../components/UrlUploadTab.vue'
import YtdlpTab from '../components/YtdlpTab.vue'
import TorrentTab from '../components/TorrentTab.vue'
import GdriveTab from '../components/GdriveTab.vue'

const { t, te } = useI18n()
const route = useRoute()
const queue = useUploadQueue()
const taskUpdates = inject<Ref<Map<string, TaskUpdate>>>('taskUpdates')!

// ── Tab state ──
type TabKey = 'url' | 'ytdlp' | 'torrent' | 'gdrive'
const activeTab = ref<TabKey>(route.query.tab === 'gdrive' ? 'gdrive' : 'url')

const tabs: Array<{ key: TabKey; label: string; icon: typeof Link }> = [
  { key: 'url', label: 'remote.url_upload', icon: Link },
  { key: 'ytdlp', label: 'remote.ytdlp', icon: Film },
  { key: 'torrent', label: 'remote.torrent', icon: Magnet },
  { key: 'gdrive', label: 'remote.gdrive', icon: Cloud },
]

// ── Shared state ──
const destPath = ref(typeof route.query.path === 'string' && route.query.path.startsWith('/') ? route.query.path : '/')
const taskResult = ref<{ taskId: string; status: string } | null>(null)
const cancelling = ref(false)

function getTaskProgress(taskId: string): TaskUpdate | undefined {
  const task = queue.taskList.value.find(item => item.taskId === taskId)
  if (task?.googleImport) {
    const percent = googleImportPercent(task.googleImport)
    return { task_id: taskId, status: task.phase, progress: percent, percent, filename: task.filename, message: task.errorMessage, google_import: task.googleImport }
  }
  if (task && taskId.startsWith('rw_')) {
    const percent = task.phase === 'done' ? 100 : task.phase === 'processing' ? task.phaseBProgress : task.phaseAProgress
    const message = task.remoteCancelRequested ? 'worker_cancel_requested' : task.errorMessage || (task.phase === 'uploading' ? 'worker_fetching' : task.phase === 'processing' ? 'worker_importing' : task.phase === 'done' ? 'worker_done' : task.phase === 'cancelled' ? 'worker_cancelled' : 'worker_result_unknown')
    return { task_id: taskId, status: task.phase, progress: percent, percent, message }
  }
  return taskUpdates.value.get(taskId)
}
function taskMessage(taskId: string): string {
  const msg=getTaskProgress(taskId)?.message ?? ''
  return taskId.startsWith('rw_') ? (msg && te('remote.'+msg) ? t('remote.'+msg) : t('remote.worker_result_unknown')) : msg
}
const workerCancelPending = computed(() => !!taskResult.value && taskResult.value.taskId.startsWith('rw_') && !!queue.taskList.value.find(task => task.taskId === taskResult.value?.taskId)?.remoteCancelRequested)
const googleDetail = computed(() => taskResult.value ? getTaskProgress(taskResult.value.taskId)?.google_import : undefined)

function onTaskStarted(taskId: string) {
  taskResult.value = { taskId, status: 'started' }
  if (taskId.startsWith('rw_')) queue.registerWorkerTask(taskId, activeTab.value === 'torrent' ? 'Torrent' : 'Media download')
  if (activeTab.value === 'gdrive') void queue.rehydrate()
}

/** Nhãn trạng thái hiển thị theo tiến trình thật của task. */
function statusLabel(taskId: string): string {
  const s = getTaskProgress(taskId)?.status
  if (taskId.startsWith('rw_') && getTaskProgress(taskId)?.message === 'worker_cancel_requested') return t('remote.worker_cancel_requested')
  if (s === 'done') return t('remote.task_done')
  if (s === 'error') return t('remote.task_error')
  if (s === 'cancelled') return t('remote.task_cancelled')
  if (s === 'unknown') return t('upload.phase_unknown')
  return t('remote.task_started')
}

/** True khi task đã kết thúc (thành công / lỗi / huỷ). */
function isFinished(taskId: string): boolean {
  const s = getTaskProgress(taskId)?.status
  return s === 'done' || s === 'error' || s === 'cancelled' || s === 'unknown'
}

async function handleCancelTask() {
  if (!taskResult.value) return
  cancelling.value = true
  try {
    if (taskResult.value.taskId.startsWith('rw_')) await queue.cancelTask(taskResult.value.taskId)
    else await cancelUpload(taskResult.value.taskId)
    // Keep the task visible until cancellation is confirmed by the server.
  } catch {
    /* ignore */
  } finally {
    cancelling.value = false
  }
}
</script>

<template>
  <div class="flex h-full min-w-0 w-full flex-col overflow-hidden">
    <!-- Header -->
    <div class="shrink-0 px-4 pt-4 md:px-6 md:pt-6">
      <PageHero
        :title="t('nav.remote_upload')"
        :subtitle="t('remote.desc')"
        :icon="Globe2"
        tone="sky"
        compact
      />
    </div>

    <!-- Tabs -->
    <div class="shrink-0 px-4 pt-4 md:px-6">
      <div
        class="no-scrollbar flex gap-1 overflow-x-auto rounded-2xl border border-slate-200/80 bg-white p-1.5 dark:border-white/10 dark:bg-slate-900/60"
      >
        <button
          v-for="tab in tabs"
          :key="tab.key"
          class="flex min-h-11 shrink-0 items-center gap-2 whitespace-nowrap rounded-xl px-4 py-2.5 text-sm font-bold transition-all"
          :class="
            activeTab === tab.key
              ? 'bg-linear-to-r from-primary-500 to-primary-600 text-white shadow-md shadow-primary-500/25'
              : 'text-slate-500 hover:bg-slate-50 hover:text-slate-700 dark:hover:bg-white/5 dark:hover:text-slate-200'
          "
          @click="activeTab = tab.key"
        >
          <component :is="tab.icon" :size="16" />
          {{ t(tab.label) }}
        </button>
      </div>
    </div>

    <!-- Content -->
    <div
      class="no-scrollbar mx-4 mt-4 mb-4 min-h-0 min-w-0 flex-1 overflow-auto md:mx-6 md:mb-6"
    >
      <div class="workspace-remote-grid min-w-0">
      <aside class="app-card min-w-0 space-y-4 p-4 sm:p-5">
      <!-- Destination path -->
      <div class="min-w-0">
        <label class="mb-1 block text-sm font-medium">{{ t('remote.dest_path') }}</label>
        <input
          v-model="destPath"
          :readonly="activeTab === 'gdrive'"
          class="min-h-11 min-w-0 w-full rounded-lg border border-slate-300 px-3 py-2 text-sm dark:border-slate-600 dark:bg-slate-700"
          placeholder="/"
        />
      </div>

      <!-- Task result + cancel -->
      <div
        v-if="taskResult"
        class="min-w-0 rounded-xl border border-primary-200 bg-primary-50 p-3 dark:border-primary-800 dark:bg-primary-900/20"
      >
        <div class="flex min-w-0 flex-wrap items-center justify-between gap-2">
          <div class="flex min-w-0 items-center gap-2">
            <Loader2
              v-if="
                !getTaskProgress(taskResult.taskId)?.status ||
                getTaskProgress(taskResult.taskId)?.status === 'processing'
              "
              :size="16"
              class="animate-spin text-primary-500"
            />
            <CheckCircle2
              v-else-if="getTaskProgress(taskResult.taskId)?.status === 'done'"
              :size="16"
              class="text-green-500"
            />
            <AlertCircle
              v-else-if="getTaskProgress(taskResult.taskId)?.status === 'error'"
              :size="16"
              class="text-red-500"
            />
            <span class="text-sm font-medium">
              {{ statusLabel(taskResult.taskId) }}
              <span class="text-xs font-normal text-slate-400">
                #{{ taskResult.taskId.slice(0, 8) }}
              </span>
            </span>
          </div>
          <button
            v-if="!isFinished(taskResult.taskId)"
            class="min-h-11 rounded-md px-2 py-1 text-xs font-medium text-red-500 hover:bg-red-50 disabled:opacity-50 dark:hover:bg-red-900/20"
            :disabled="cancelling || workerCancelPending"
            @click="handleCancelTask"
          >
            {{ cancelling || workerCancelPending ? t('upload.cancel_pending') : t('upload.cancel') }}
          </button>
        </div>
        <div v-if="getTaskProgress(taskResult.taskId)" class="mt-2">
          <div class="mb-1 flex justify-between gap-3 text-xs text-slate-500">
            <span v-if="!googleDetail" class="truncate">{{ taskMessage(taskResult.taskId) }}</span>
            <span v-else>Google Drive</span>
            <span class="shrink-0">{{ getTaskProgress(taskResult.taskId)?.percent ?? 0 }}%</span>
          </div>
          <div class="h-1.5 w-full overflow-hidden rounded-full bg-slate-200 dark:bg-slate-700">
            <div
              class="h-full rounded-full transition-all"
              :class="
                getTaskProgress(taskResult.taskId)?.status === 'error'
                  ? 'bg-red-500'
                  : getTaskProgress(taskResult.taskId)?.status === 'done'
                    ? 'bg-green-500'
                    : 'bg-primary-500'
              "
              :style="{ width: `${getTaskProgress(taskResult.taskId)?.percent ?? 0}%` }"
            />
          </div>
        </div>
        <!-- Kết quả cuối -->
        <GoogleImportTaskDetails v-if="googleDetail" :task-id="taskResult.taskId" :progress="googleDetail" :status="getTaskProgress(taskResult.taskId)?.status ?? 'processing'" />
        <p
          v-if="getTaskProgress(taskResult.taskId)?.status === 'done'"
          class="mt-2 flex items-center gap-1.5 text-xs text-green-600"
        >
          <CheckCircle2 :size="13" />
          {{ taskMessage(taskResult.taskId) || t('remote.task_done') }} —
          {{ t('remote.view_files_hint') }}
        </p>
        <p
          v-else-if="getTaskProgress(taskResult.taskId)?.status === 'error'"
          class="mt-2 flex items-start gap-1.5 text-xs text-red-600"
        >
          <AlertCircle :size="13" class="mt-0.5 shrink-0" />
          <span>{{ taskMessage(taskResult.taskId) || t('remote.task_error') }}</span>
        </p>
        <button class="mt-2 min-h-11 rounded-md px-2 text-xs font-medium text-slate-500 hover:text-slate-700 dark:text-slate-300" @click="taskResult = null">
          <X :size="12" class="mr-1 inline" />{{ t('clear') }}
        </button>
      </div>

      </aside>
      <section class="app-card min-w-0 p-4 sm:p-5">
      <!-- Tab content -->
      <UrlUploadTab
        v-if="activeTab === 'url'"
        v-model:dest-path="destPath"
        @task-started="onTaskStarted"
      />
      <YtdlpTab
        v-if="activeTab === 'ytdlp'"
        v-model:dest-path="destPath"
        @task-started="onTaskStarted"
      />
      <TorrentTab
        v-if="activeTab === 'torrent'"
        v-model:dest-path="destPath"
        @task-started="onTaskStarted"
      />
      <GdriveTab
        v-if="activeTab === 'gdrive'"
        v-model:dest-path="destPath"
        @task-started="onTaskStarted"
      />
      </section>
      </div>
    </div>
  </div>
</template>
