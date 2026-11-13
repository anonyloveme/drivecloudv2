<script setup lang="ts">
/**
 * ConflictDialog — modal xử lý file trùng khi upload.
 * Hiển thị danh sách file trùng và cho phép chọn Overwrite/Skip cho từng file.
 */
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { AlertTriangle, X } from '@lucide/vue'
import type { UploadTask } from '../composables/useUploadQueue'

const props = defineProps<{
  open: boolean
  conflicts: UploadTask[]
}>()

const emit = defineEmits<{
  close: []
  resolve: [resolutions: Array<{ taskId: string; action: 'overwrite' | 'skip' }>]
}>()

const { t } = useI18n()

// Map taskId → action
const resolutions = ref<Map<string, 'overwrite' | 'skip'>>(new Map())

// Init defaults khi dialog mở
watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      const map = new Map<string, 'overwrite' | 'skip'>()
      for (const c of props.conflicts) {
        map.set(c.taskId, 'skip')
      }
      resolutions.value = map
    }
  },
)

function setAction(taskId: string, action: 'overwrite' | 'skip') {
  resolutions.value.set(taskId, action)
}

function submit() {
  const result = Array.from(resolutions.value.entries()).map(([taskId, action]) => ({
    taskId,
    action,
  }))
  emit('resolve', result)
}

function setAll(action: 'overwrite' | 'skip') {
  const map = new Map<string, 'overwrite' | 'skip'>()
  for (const c of props.conflicts) {
    map.set(c.taskId, action)
  }
  resolutions.value = map
}
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/40"
      @click.self="emit('close')"
    >
      <div class="w-full max-w-md rounded-2xl bg-white p-6 shadow-xl dark:bg-slate-800">
        <!-- Header -->
        <div class="mb-4 flex items-center justify-between">
          <div class="flex items-center gap-2">
            <AlertTriangle :size="20" class="text-amber-500" />
            <h2 class="text-lg font-semibold">{{ t('upload.conflict_title') }}</h2>
          </div>
          <button
            class="rounded-lg p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-700"
            @click="emit('close')"
          >
            <X :size="18" />
          </button>
        </div>

        <p class="mb-4 text-sm text-slate-600 dark:text-slate-300">
          {{ t('upload.conflict_desc') }}
        </p>

        <!-- Bulk actions -->
        <div class="mb-3 flex gap-2">
          <button
            class="rounded-lg px-3 py-1.5 text-xs font-medium text-slate-600 transition-colors hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
            @click="setAll('overwrite')"
          >
            {{ t('upload.overwrite_all') }}
          </button>
          <button
            class="rounded-lg px-3 py-1.5 text-xs font-medium text-slate-600 transition-colors hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
            @click="setAll('skip')"
          >
            {{ t('upload.skip_all') }}
          </button>
        </div>

        <!-- File list -->
        <div class="mb-4 max-h-48 space-y-2 overflow-y-auto">
          <div
            v-for="conflict in conflicts"
            :key="conflict.taskId"
            class="flex items-center justify-between rounded-lg border border-slate-200 px-3 py-2 dark:border-slate-700"
          >
            <span class="truncate text-sm font-medium">{{ conflict.filename }}</span>
            <div class="flex shrink-0 gap-1">
              <button
                class="rounded-md px-2 py-1 text-xs font-medium transition-colors"
                :class="
                  resolutions.get(conflict.taskId) === 'overwrite'
                    ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
                    : 'text-slate-500 hover:bg-slate-100 dark:hover:bg-slate-700'
                "
                @click="setAction(conflict.taskId, 'overwrite')"
              >
                {{ t('overwrite') }}
              </button>
              <button
                class="rounded-md px-2 py-1 text-xs font-medium transition-colors"
                :class="
                  resolutions.get(conflict.taskId) === 'skip'
                    ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
                    : 'text-slate-500 hover:bg-slate-100 dark:hover:bg-slate-700'
                "
                @click="setAction(conflict.taskId, 'skip')"
              >
                {{ t('upload.skip') }}
              </button>
            </div>
          </div>
        </div>

        <!-- Actions -->
        <div class="flex justify-end gap-2">
          <button
            class="rounded-lg px-4 py-2 text-sm font-medium text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-700"
            @click="emit('close')"
          >
            {{ t('cancel') }}
          </button>
          <button
            class="rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700"
            @click="submit"
          >
            {{ t('upload.start_upload') }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>
