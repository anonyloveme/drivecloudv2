<script setup lang="ts">
/**
 * UploadPanel — panel docked phía dưới bên phải.
 * Hiển thị tất cả upload tasks với two-phase progress.
 * Collapsible, hiện summary khi thu gọn.
 */
import { useI18n } from 'vue-i18n'
import { ChevronUp, ChevronDown, Trash2, Upload } from '@lucide/vue'
import { useUploadQueue } from '../composables/useUploadQueue'
import UploadTaskRow from './UploadTaskRow.vue'

defineProps<{ collapsed: boolean }>()
const emit = defineEmits<{
  'update:collapsed': [value: boolean]
}>()

const { t } = useI18n()
const queue = useUploadQueue()

function handleCancel(taskId: string) {
  queue.cancelTask(taskId)
}

function handleRetry(taskId: string) {
  queue.retryTask(taskId)
}
</script>

<template>
  <div
    class="fixed bottom-4 right-4 z-30 w-96 max-w-[calc(100vw-2rem)] rounded-2xl border border-slate-200 bg-white shadow-xl transition-all dark:border-slate-700 dark:bg-slate-800"
    :class="collapsed ? 'h-14' : 'max-h-[60vh]'"
  >
    <!-- Header (always visible) -->
    <button
      class="flex h-14 w-full items-center justify-between rounded-t-2xl px-4 transition-colors hover:bg-slate-50 dark:hover:bg-slate-700/50"
      @click="emit('update:collapsed', !collapsed)"
    >
      <div class="flex items-center gap-2">
        <Upload :size="18" class="text-primary-500" />
        <span class="text-sm font-semibold">{{ t('upload.title') }}</span>
        <span
          v-if="queue.uploadingCount.value > 0"
          class="rounded-full bg-primary-100 px-2 py-0.5 text-xs font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300"
        >
          {{ queue.uploadingCount.value }}
        </span>
        <span
          v-if="queue.doneCount.value > 0"
          class="rounded-full bg-green-100 px-2 py-0.5 text-xs font-medium text-green-700 dark:bg-green-900/30 dark:text-green-300"
        >
          {{ queue.doneCount.value }} {{ t('upload.done_short') }}
        </span>
        <span
          v-if="queue.errorCount.value > 0"
          class="rounded-full bg-red-100 px-2 py-0.5 text-xs font-medium text-red-700 dark:bg-red-900/30 dark:text-red-300"
        >
          {{ queue.errorCount.value }} {{ t('upload.error_short') }}
        </span>
      </div>
      <div class="flex items-center gap-1">
        <button
          v-if="queue.doneCount.value > 0"
          class="rounded-md p-1 text-slate-400 transition-colors hover:bg-slate-100 hover:text-slate-600 dark:hover:bg-slate-700"
          :title="t('upload.clear_done')"
          @click.stop="queue.clearDone()"
        >
          <Trash2 :size="14" />
        </button>
        <ChevronDown v-if="collapsed" :size="18" class="text-slate-400" />
        <ChevronUp v-else :size="18" class="text-slate-400" />
      </div>
    </button>

    <!-- Task list (when expanded) -->
    <div
      v-if="!collapsed"
      class="overflow-y-auto border-t border-slate-200 dark:border-slate-700"
      style="max-height: calc(60vh - 3.5rem)"
    >
      <div v-if="queue.taskList.value.length === 0" class="p-6 text-center">
        <p class="text-sm text-slate-400">{{ t('upload.no_uploads') }}</p>
      </div>
      <div v-else class="divide-y divide-slate-100 dark:divide-slate-700/50">
        <UploadTaskRow
          v-for="task in queue.taskList.value"
          :key="task.taskId"
          :task="task"
          @cancel="handleCancel(task.taskId)"
          @retry="handleRetry(task.taskId)"
        />
      </div>
    </div>
  </div>
</template>
