<script setup lang="ts">
/**
 * RemoteView — trang Remote / Import.
 * Compose 4 tab components + shared dest-path + task result + cancel.
 */
import { ref, inject, type Ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Link, Film, Magnet, Cloud, Globe2, Loader2, CheckCircle2, AlertCircle, X } from '@lucide/vue'
import PageHero from '@/shared/components/PageHero.vue'
import type { TaskUpdate } from '@/shared/types'
import { cancelUpload } from '@/features/upload/api/uploadApi'
import UrlUploadTab from '../components/UrlUploadTab.vue'
import YtdlpTab from '../components/YtdlpTab.vue'
import TorrentTab from '../components/TorrentTab.vue'
import GdriveTab from '../components/GdriveTab.vue'

const { t } = useI18n()
const taskUpdates = inject<Ref<Map<string, TaskUpdate>>>('taskUpdates')!

// ── Tab state ──
type TabKey = 'url' | 'ytdlp' | 'torrent' | 'gdrive'
const activeTab = ref<TabKey>('url')

const tabs: Array<{ key: TabKey; label: string; icon: typeof Link }> = [
  { key: 'url', label: 'remote.url_upload', icon: Link },
  { key: 'ytdlp', label: 'remote.ytdlp', icon: Film },
  { key: 'torrent', label: 'remote.torrent', icon: Magnet },
  { key: 'gdrive', label: 'remote.gdrive', icon: Cloud },
]

// ── Shared state ──
const destPath = ref('/')
const taskResult = ref<{ taskId: string; status: string } | null>(null)
const cancelling = ref(false)

function getTaskProgress(taskId: string): TaskUpdate | undefined {
  return taskUpdates.value.get(taskId)
}

function onTaskStarted(taskId: string) {
  taskResult.value = { taskId, status: 'started' }
}

/** Nhãn trạng thái hiển thị theo tiến trình thật của task. */
function statusLabel(taskId: string): string {
  const s = getTaskProgress(taskId)?.status
  if (s === 'done') return t('remote.task_done')
  if (s === 'error') return t('remote.task_error')
  if (s === 'cancelled') return t('remote.task_cancelled')
  return t('remote.task_started')
}

/** True khi task đã kết thúc (thành công / lỗi / huỷ). */
function isFinished(taskId: string): boolean {
  const s = getTaskProgress(taskId)?.status
  return s === 'done' || s === 'error' || s === 'cancelled'
}

async function handleCancelTask() {
  if (!taskResult.value) return
  cancelling.value = true
  try {
    await cancelUpload(taskResult.value.taskId)
    taskResult.value = null
  } catch {
    /* ignore */
  } finally {
    cancelling.value = false
  }
}
</script>

<template>
  <div class="flex h-full flex-col overflow-hidden">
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
      class="no-scrollbar m-4 min-h-0 flex-1 overflow-auto rounded-2xl border border-slate-200/80 bg-white p-5 dark:border-white/10 dark:bg-slate-900/60 md:m-6 md:mt-4"
    >
      <!-- Destination path -->
      <div class="mb-6 max-w-xl">
        <label class="mb-1 block text-sm font-medium">{{ t('remote.dest_path') }}</label>
        <input
          v-model="destPath"
          class="w-full rounded-lg border border-slate-300 px-3 py-2 text-sm dark:border-slate-600 dark:bg-slate-700"
          placeholder="/"
        />
      </div>

      <!-- Task result + cancel -->
      <div
        v-if="taskResult"
        class="mb-6 max-w-xl rounded-lg border border-primary-200 bg-primary-50 p-4 dark:border-primary-800 dark:bg-primary-900/20"
      >
        <div class="flex items-center justify-between">
          <div class="flex items-center gap-2">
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
            class="rounded-md px-2 py-1 text-xs font-medium text-red-500 hover:bg-red-50 disabled:opacity-50 dark:hover:bg-red-900/20"
            :disabled="cancelling"
            @click="handleCancelTask"
          >
            {{ cancelling ? '...' : t('upload.cancel') }}
          </button>
        </div>
        <div v-if="getTaskProgress(taskResult.taskId)" class="mt-2">
          <div class="mb-1 flex justify-between gap-3 text-xs text-slate-500">
            <span class="truncate">{{ getTaskProgress(taskResult.taskId)?.message ?? '' }}</span>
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
        <p
          v-if="getTaskProgress(taskResult.taskId)?.status === 'done'"
          class="mt-2 flex items-center gap-1.5 text-xs text-green-600"
        >
          <CheckCircle2 :size="13" />
          {{ getTaskProgress(taskResult.taskId)?.message || t('remote.task_done') }} —
          {{ t('remote.view_files_hint') }}
        </p>
        <p
          v-else-if="getTaskProgress(taskResult.taskId)?.status === 'error'"
          class="mt-2 flex items-start gap-1.5 text-xs text-red-600"
        >
          <AlertCircle :size="13" class="mt-0.5 shrink-0" />
          <span>{{ getTaskProgress(taskResult.taskId)?.message || t('remote.task_error') }}</span>
        </p>
        <button class="mt-2 text-xs text-slate-400 hover:text-slate-600" @click="taskResult = null">
          <X :size="12" class="mr-1 inline" />{{ t('clear') }}
        </button>
      </div>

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
    </div>
  </div>
</template>
