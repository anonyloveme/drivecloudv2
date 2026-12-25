<script setup lang="ts">
/**
 * UploadPanel — bottom sheet hiển thị hàng đợi upload.
 *
 * Neo ở đáy màn hình và chiếm toàn bộ chiều ngang, cùng một hệ trục dọc với
 * nội dung trang. Nhờ vậy nó không bao giờ chồng lên nút Upload nổi (FAB):
 * khi panel mở, FAB được ẩn đi và nút "Thêm tệp" nằm ngay trong panel, nên
 * người dùng vẫn thêm tệp được trong lúc đang tải.
 */
import { useI18n } from 'vue-i18n'
import { ChevronUp, ChevronDown, Trash2, Upload, Plus } from '@lucide/vue'
import { useUploadQueue } from '../composables/useUploadQueue'
import UploadTaskRow from './UploadTaskRow.vue'

defineProps<{ collapsed: boolean }>()
const emit = defineEmits<{
  'update:collapsed': [value: boolean]
  'add-files': []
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
    class="fixed inset-x-0 bottom-0 z-40 mx-auto w-full rounded-t-2xl border-t border-slate-200 bg-white shadow-[0_-6px_24px_rgba(15,23,42,0.12)] transition-[height] duration-200 dark:border-slate-700 dark:bg-slate-800 sm:inset-x-auto sm:right-4 sm:bottom-4 sm:max-w-md sm:rounded-2xl sm:border"
    :class="collapsed ? 'h-14' : ''"
  >
    <!-- Header: luôn hiển thị -->
    <div class="flex h-14 items-center justify-between gap-1.5 px-2 sm:px-3">
      <button
        type="button"
        class="flex min-h-11 min-w-0 flex-1 items-center gap-1.5 rounded-lg px-1 py-1 text-start transition-colors hover:bg-slate-50 sm:gap-2 dark:hover:bg-slate-700/50"
        :aria-expanded="!collapsed"
        aria-controls="upload-panel-tasks"
        @click="emit('update:collapsed', !collapsed)"
      >
        <Upload :size="18" class="shrink-0 text-primary-500" />
        <span class="min-w-0 truncate text-sm font-semibold" :title="t('upload.title')">{{ t('upload.title') }}</span>
        <span
          v-if="queue.uploadingCount.value > 0"
          class="shrink-0 rounded-full bg-primary-100 px-2 py-0.5 text-xs font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300"
        >
          <span class="sr-only">{{ t('upload.phase_uploading') }}: </span>{{ queue.uploadingCount.value }}
        </span>
        <span
          v-if="queue.doneCount.value > 0"
          class="shrink-0 rounded-full bg-green-100 px-1.5 py-0.5 text-xs font-medium text-green-700 sm:px-2 dark:bg-green-900/30 dark:text-green-300"
          :title="t('upload.done_short')"
        >
          <span class="sr-only sm:not-sr-only">{{ t('upload.done_short') }}: </span>{{ queue.doneCount.value }}
        </span>
        <span
          v-if="queue.errorCount.value > 0"
          class="shrink-0 rounded-full bg-red-100 px-2 py-0.5 text-xs font-medium text-red-700 dark:bg-red-900/30 dark:text-red-300"
        >
          <span class="sr-only sm:not-sr-only">{{ t('upload.error_short') }}: </span>{{ queue.errorCount.value }}
        </span>
        <ChevronDown v-if="collapsed" :size="18" class="ml-auto shrink-0 text-slate-400" />
        <ChevronUp v-else :size="18" class="ml-auto shrink-0 text-slate-400" />
      </button>

      <!-- Cụm tác vụ: "Thêm tệp" là hành động chính. Dọn tệp đã xong là phụ
           nên chỉ hiện khi thật sự có tệp xong, và nhỏ hơn để không tranh
           sự chú ý với nút thêm. -->
      <div class="flex shrink-0 items-center gap-1">
        <button
          v-if="queue.doneCount.value > 0"
          type="button"
          class="flex size-11 items-center justify-center rounded-full text-slate-500 transition-colors hover:bg-slate-100 hover:text-slate-700 dark:text-slate-300 dark:hover:bg-slate-700"
          :title="t('upload.clear_done')"
          :aria-label="t('upload.clear_done')"
          @click.stop="queue.clearDone()"
        >
          <Trash2 :size="15" />
        </button>
        <button
          type="button"
          class="flex size-11 items-center justify-center rounded-full bg-primary-600 text-white shadow-sm transition hover:bg-primary-700 active:scale-95"
          :title="t('upload.action')"
          :aria-label="t('upload.action')"
          @click="emit('add-files')"
        >
          <Plus :size="20" />
        </button>
      </div>
    </div>

    <!-- Danh sách task (khi mở rộng) -->
    <div
      id="upload-panel-tasks"
      v-show="!collapsed"
      class="overflow-y-auto overscroll-contain border-t border-slate-200 dark:border-slate-700"
      style="max-height: min(45vh, 380px)"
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
          @dismiss="queue.dismissUnknown(task.taskId)"
        />
      </div>
    </div>
  </div>
</template>
