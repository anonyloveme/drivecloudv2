<script setup lang="ts">
/**
 * UploadTaskRow — 1 hàng trong upload panel.
 * Hiển thị two-phase progress, speed, ETA, nút Cancel/Retry.
 */
import { useI18n } from 'vue-i18n'
import { X, RotateCcw, CheckCircle2, AlertCircle, Loader2 } from '@lucide/vue'
import type { UploadTask } from '../composables/useUploadQueue'

defineProps<{ task: UploadTask }>()

const emit = defineEmits<{
  cancel: []
  retry: []
}>()

const { t } = useI18n()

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
    default:
      return ''
  }
}

function activeProgress(task: UploadTask): number {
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
        {{ task.filename }}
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
        <div class="h-1.5 w-full overflow-hidden rounded-full bg-slate-200 dark:bg-slate-700">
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
        v-if="task.phase === 'uploading' || task.phase === 'processing'"
        class="mt-0.5 text-xs text-slate-400"
      >
        {{ formatSpeed(task.speed) }} · ETA {{ formatEta(task.eta) }}
      </p>

      <!-- Error message -->
      <p v-if="task.phase === 'error' && task.errorMessage" class="mt-0.5 text-xs text-red-500">
        {{ task.errorMessage }}
      </p>
    </div>

    <!-- Actions -->
    <div class="shrink-0">
      <button
        v-if="task.phase === 'uploading' || task.phase === 'processing' || task.phase === 'queued'"
        class="rounded-md p-1 text-slate-400 transition-colors hover:bg-slate-100 hover:text-red-500 dark:hover:bg-slate-700"
        :title="t('upload.cancel')"
        @click="emit('cancel')"
      >
        <X :size="16" />
      </button>
      <button
        v-if="task.phase === 'error'"
        class="rounded-md p-1 text-slate-400 transition-colors hover:bg-slate-100 hover:text-primary-500 dark:hover:bg-slate-700"
        :title="t('upload.retry')"
        @click="emit('retry')"
      >
        <RotateCcw :size="16" />
      </button>
    </div>
  </div>
</template>
