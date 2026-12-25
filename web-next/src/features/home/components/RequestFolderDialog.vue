<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronLeft, ChevronRight, FolderOpen, X } from '@lucide/vue'
import { useFilesQuery } from '@/features/files/composables/useFilesQuery'
import FileRequestPanel from '@/features/share/components/FileRequestPanel.vue'
import type { FileItem } from '@/shared/types'

const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const dialog = ref<HTMLDialogElement | null>(null)
const requestPanel = ref<InstanceType<typeof FileRequestPanel> | null>(null)
const stack = ref<{ path: string; folder?: FileItem }[]>([{ path: '/' }])
const current = computed(() => stack.value[stack.value.length - 1]!)
const path = computed(() => current.value.path)
const { files, isLoading, isError, refetch } = useFilesQuery(path)
const folders = computed(() => files.value.filter((file) => file.is_folder))
const selected = ref<FileItem | null>(null)
const header = computed(() => selected.value?.filename || path.value)

function browse(folder: FileItem) {
  const next = path.value === '/' ? '/' + folder.filename : path.value + '/' + folder.filename
  stack.value.push({ path: next, folder })
}
function back() { if (stack.value.length > 1) stack.value.pop() }
function close() { dialog.value?.close(); emit('close') }
onMounted(() => dialog.value?.showModal())
</script>

<template>
  <Teleport to="body">
    <dialog ref="dialog" aria-labelledby="request-picker-title"
      class="m-auto w-[calc(100%_-_1.5rem)] max-w-lg overflow-visible rounded-2xl bg-transparent p-0 text-slate-900 backdrop:bg-slate-950/55 dark:text-slate-100"
      @cancel.prevent="close"
      @click.self="close"
    >
      <div class="flex max-h-[calc(100dvh_-_1.5rem)] min-w-0 flex-col overflow-hidden rounded-2xl bg-white shadow-2xl dark:bg-slate-900">
        <header class="flex min-w-0 items-start gap-3 border-b border-slate-200 px-4 py-4 sm:px-6 dark:border-slate-800">
          <span class="grid size-11 shrink-0 place-items-center rounded-xl bg-primary-50 text-primary-700 dark:bg-primary-500/15 dark:text-primary-200">
            <FolderOpen :size="21" aria-hidden="true" />
          </span>
          <div class="min-w-0 flex-1">
            <h2 id="request-picker-title" class="font-semibold">{{ t('smart.quick.request') }}</h2>
            <p class="truncate text-sm text-slate-500 dark:text-slate-400" :title="header">{{ header }}</p>
          </div>
          <button type="button" class="btn-ghost grid size-11 shrink-0 place-items-center !p-0" :aria-label="t('close')" @click="close">
            <X :size="19" aria-hidden="true" />
          </button>
        </header>

        <div class="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 py-4 sm:px-6">
          <FileRequestPanel v-if="selected" ref="requestPanel" :key="selected.id" :folder-id="selected.id" />
          <div v-else class="space-y-3">
            <p class="text-sm text-slate-600 dark:text-slate-300">{{ t('smart.request_picker.hint') }}</p>
            <div v-if="current.folder" class="flex flex-wrap items-center justify-between gap-2">
              <button type="button" class="btn-outline min-h-11" @click="back"><ChevronLeft :size="17" aria-hidden="true" />{{ t('smart.request_picker.up') }}</button>
              <button type="button" class="btn-primary min-h-11" @click="selected = current.folder || null">{{ t('smart.request_picker.choose_here') }}</button>
            </div>
            <p v-if="isLoading" role="status" class="py-5 text-center text-sm text-slate-600 dark:text-slate-300">{{ t('loading') }}</p>
            <div v-else-if="isError" role="alert" class="space-y-2 rounded-xl bg-red-50 p-3 text-sm text-red-800 dark:bg-red-500/15 dark:text-red-200">
              <p>{{ t('smart.request_picker.load_failed') }}</p>
              <button type="button" class="btn-outline min-h-11" @click="refetch()">{{ t('retry') }}</button>
            </div>
            <p v-else-if="!folders.length" class="rounded-xl bg-slate-100 p-4 text-sm text-slate-600 dark:bg-slate-800 dark:text-slate-300">{{ t('smart.request_picker.empty') }}</p>
            <ul v-else class="divide-y divide-slate-100 dark:divide-slate-800">
              <li v-for="folder in folders" :key="folder.id" class="flex min-w-0 items-center gap-2 py-1">
                <button type="button" :title="folder.filename" class="flex min-h-11 min-w-0 flex-1 items-center gap-2 rounded-lg px-1.5 text-start text-sm font-medium hover:bg-slate-100 dark:hover:bg-slate-800" @click="browse(folder)">
                  <FolderOpen :size="18" class="shrink-0 text-primary-600 dark:text-primary-300" aria-hidden="true" />
                  <span class="min-w-0 flex-1 truncate"><bdi>{{ folder.filename }}</bdi></span>
                  <ChevronRight :size="15" aria-hidden="true" class="shrink-0 text-slate-400" />
                </button>
                <button type="button" class="btn-outline min-h-11 shrink-0 !px-2" :aria-label="t('smart.request_picker.choose_named', { name: folder.filename })" @click="selected = folder">{{ t('smart.request_picker.choose') }}</button>
              </li>
            </ul>
          </div>
        </div>

        <footer class="flex shrink-0 flex-wrap justify-end gap-2 border-t border-slate-200 px-4 py-3 sm:px-6 dark:border-slate-800">
          <button type="button" class="btn-outline min-h-11" @click="selected ? selected = null : close()">{{ t(selected ? 'smart.request_picker.change' : 'close') }}</button>
          <button v-if="selected" type="submit" form="file-request-form" class="btn-primary min-h-11" :disabled="!requestPanel || requestPanel.busy || requestPanel.loading">
            {{ t(requestPanel?.busy || requestPanel?.loading ? 'loading' : 'file_request.owner.create') }}
          </button>
        </footer>
      </div>
    </dialog>
  </Teleport>
</template>
