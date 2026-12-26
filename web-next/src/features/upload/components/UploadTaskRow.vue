<script setup lang="ts">
/**
 * UploadTaskRow — 1 hàng trong upload panel.
 * Hiển thị two-phase progress, speed, ETA, nút Cancel/Retry.
 */
import { useI18n } from 'vue-i18n'
import { X, RotateCcw, CheckCircle2, AlertCircle, Loader2 } from '@lucide/vue'
import type { UploadTask } from '../composables/useUploadQueue'
import { googleImportPercent } from '@/features/remote/utils/googleImportProgress'
import GoogleImportTaskDetails from '@/features/remote/components/GoogleImportTaskDetails.vue'

defineProps<{ task: UploadTask }>()

const emit = defineEmits<{
  cancel: []
  retry: []
  dismiss: []
}>()

const { t, te } = useI18n()

function formatBytes(bytes: number): string {
  if (bytes === 0) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  return `${parseFloat((bytes / Math.pow(k, i)).toFixed(1))} ${sizes[i]}`
}

function formatSpeed(bytesPerSec: number): string {
  if (!bytesPerSec) return '—'
  return `${formatBytes(bytesPerSec)}/s`
}

function formatEta(seconds: number): string {
  if (!seconds || seconds <= 0) return '—'
  if (seconds < 60) return `${seconds}s`
  const m = Math.floor(seconds / 60)
  const s = seconds % 60
  return `${m}m ${s}s`
}

function phaseLabel(task: UploadTask): string {
  if (task.remoteCancelRequested) return t('remote.worker_cancel_requested')
  if (task.cancelPending) return t('upload.cancel_pending')
  if (task.taskId.startsWith('rw_') && task.phase === 'uploading') return t('remote.worker_fetching')
  if (task.taskId.startsWith('rw_') && task.phase === 'processing') return t('remote.worker_importing')
  switch (task.phase) {
    case 'queued':
      return t('upload.phase_queued')
    case 'checking':
      return t('upload.phase_checking')
    case 'uploading':
      return t('upload.phase_uploading')
    case 'processing':
      return t('upload.phase_processing')
    case 'done':
      return t('upload.phase_done')
    case 'error':
      return t('upload.phase_error')
    case 'cancelled':
      return t('upload.phase_cancelled')
    case 'unknown':
      return t('upload.phase_unknown')
    default:
      return ''
  }
}

function activeProgress(task: UploadTask): number {
  if (task.googleImport) return googleImportPercent(task.googleImport)
  if (task.phase === 'uploading') return task.phaseAProgress
  if (task.phase === 'processing') return task.phaseBProgress
  if (task.phase === 'done') return 100
  return 0
}
</script>

<template>
  <div
    class="flex items-center gap-3 rounded-lg px-3 py-2 transition-colors hover:bg-slate-50 dark:hover:bg-slate-700/50"
  >
    <!-- Status icon -->
    <div class="shrink-0">
      <Loader2
        v-if="task.phase === 'uploading' || task.phase === 'processing'"
        :size="18"
        class="animate-spin text-primary-500"
      />
      <CheckCircle2 v-else-if="task.phase === 'done'" :size="18" class="text-green-500" />
      <AlertCircle v-else-if="task.phase === 'error'" :size="18" class="text-red-500" />
      <div v-else class="h-[18px] w-[18px] rounded-full bg-slate-300 dark:bg-slate-600" />
    </div>

    <!-- Info + progress -->
    <div class="min-w-0 flex-1">
      <!-- Filename -->
      <p class="truncate text-sm font-medium text-slate-800 dark:text-slate-200">
        {{ task.taskId.startsWith('rw_') ? t(task.filename === 'Torrent' ? 'remote.worker_torrent_label' : 'remote.worker_media_label') : task.filename }}
      </p>
      <!-- Khi kéo cả thư mục: cho biết tệp đang đi vào thư mục nào -->
      <p
        v-if="task.relDir"
        class="truncate text-[11px] font-medium text-primary-500 dark:text-primary-400"
        :title="task.relDir"
      >
        {{ task.relDir }}
      </p>

      <!-- Phase label + progress bar -->
      <div class="mt-1">
        <div class="mb-0.5 flex items-center justify-between text-xs text-slate-500">
          <span>{{ phaseLabel(task) }}</span>
          <span v-if="task.phase === 'uploading' || task.phase === 'processing'">
            {{ activeProgress(task) }}%
          </span>
        </div>
        <div
          class="h-1.5 w-full overflow-hidden rounded-full bg-slate-200 dark:bg-slate-700"
          :role="task.phase === 'uploading' || task.phase === 'processing' ? 'progressbar' : undefined"
          :aria-label="task.phase === 'uploading' || task.phase === 'processing' ? phaseLabel(task) : undefined"
          :aria-valuenow="task.phase === 'uploading' || task.phase === 'processing' ? activeProgress(task) : undefined"
        >
          <div
            class="h-full rounded-full transition-all duration-300"
            :class="{
              'bg-primary-500': task.phase === 'uploading',
              'bg-amber-500': task.phase === 'processing',
              'bg-green-500': task.phase === 'done',
              'bg-red-500': task.phase === 'error',
              'bg-slate-400': task.phase === 'queued' || task.phase === 'cancelled',
            }"
            :style="{ width: `${activeProgress(task)}%` }"
          />
        </div>
      </div>

      <!-- Speed + ETA (chỉ hiện khi đang upload) -->
      <p
        v-if="!task.googleImport && (task.phase === 'uploading' || task.phase === 'processing') && !task.taskId.startsWith('rw_')"
        class="mt-0.5 text-xs text-slate-400"
      >
        {{ formatSpeed(task.speed) }} · ETA {{ formatEta(task.eta) }}
      </p>

      <GoogleImportTaskDetails v-if="task.googleImport" :task-id="task.taskId" :progress="task.googleImport" :status="task.phase" :show-title="false" />

      <p v-if="task.syncIssue === 'cancel_failed'" role="status" class="mt-1 break-words text-xs text-amber-700 dark:text-amber-300">
        {{ t('upload.cancel_failed') }}
      </p>
      <p v-if="task.phase === 'unknown'" role="status" class="mt-1 break-words text-xs text-amber-700 dark:text-amber-300">
        {{ t('upload.status_unknown') }}
      </p>
      <p v-if="task.syncIssue === 'owner_changed'" role="alert" class="mt-1 break-words text-xs font-medium text-red-700 dark:text-red-300">
        {{ t('upload.owner_changed') }}
      </p>
      <p v-if="task.taskId.startsWith('rw_') && task.phase === 'done' && task.errorMessage === 'worker_done_cleanup_pending'" role="status" class="mt-1 break-words text-xs text-amber-700 dark:text-amber-300">{{ t('remote.worker_done_cleanup_pending') }}</p>
      <!-- Error message -->
      <p v-if="task.phase === 'error' && task.errorMessage" class="mt-0.5 break-words text-xs text-red-700 dark:text-red-300">
        {{ task.taskId.startsWith('rw_') ? (te('remote.' + task.errorMessage) ? t('remote.' + task.errorMessage) : t('remote.worker_failed')) : task.errorMessage }}
      </p>
    </div>

    <!-- Actions -->
    <div class="shrink-0">
      <button
        v-if="task.phase === 'uploading' || task.phase === 'processing' || task.phase === 'queued'"
        type="button"
        class="grid size-11 place-items-center rounded-md text-slate-500 transition-colors hover:bg-slate-100 hover:text-red-700 dark:text-slate-300 dark:hover:bg-slate-700 dark:hover:text-red-300"
        :title="t('upload.cancel')"
        :aria-label="t('upload.cancel')"
        :disabled="task.cancelPending || task.remoteCancelRequested"
        @click="emit('cancel')"
      >
        <X :size="16" />
      </button>
      <button
        v-if="task.phase === 'unknown' || (task.phase === 'error' && (task.syncIssue === 'owner_changed' || !!task.googleImport || task.taskId.startsWith('rw_')))"
        type="button"
        class="grid size-11 place-items-center rounded-md text-slate-500 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
        :title="t('upload.dismiss_status')"
        :aria-label="t('upload.dismiss_status')"
        @click="emit('dismiss')"
      >
        <X :size="16" />
      </button>
      <button
        v-if="task.phase === 'error' && task.syncIssue !== 'owner_changed' && !task.googleImport && !task.taskId.startsWith('rw_')"
        type="button"
        class="grid size-11 place-items-center rounded-md text-slate-500 transition-colors hover:bg-slate-100 hover:text-primary-700 dark:text-slate-300 dark:hover:bg-slate-700 dark:hover:text-primary-200"
        :title="t('upload.retry')"
        :aria-label="t('upload.retry')"
        :disabled="task.cancelPending || task.remoteCancelRequested"
        @click="emit('retry')"
      >
        <RotateCcw :size="16" />
      </button>
    </div>
  </div>
</template>
