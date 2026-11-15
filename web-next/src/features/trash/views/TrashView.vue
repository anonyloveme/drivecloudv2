<script setup lang="ts">
/**
 * TrashView — quản lý thùng rác.
 * Hiển thị danh sách items đã xóa, cho phép restore hoặc xóa vĩnh viễn.
 */
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Trash2, RotateCcw, RefreshCw, Trash } from '@lucide/vue'
import {
  useTrashQuery,
  useRestoreFile,
  usePermanentDeleteFiles,
  useEmptyTrash,
} from '../composables/useTrashQuery'
import { useFileSelection } from '@/features/files/composables/useFileSelection'
import ConfirmActionDialog from '@/shared/components/ConfirmActionDialog.vue'
import PageHero from '@/shared/components/PageHero.vue'
import FileIcon from '@/shared/components/FileIcon.vue'
import type { FileItem } from '@/shared/types'

const { t } = useI18n()
const { files, isLoading, error, refetch } = useTrashQuery()

const restoreMut = useRestoreFile()
const permanentDeleteMut = usePermanentDeleteFiles()
const emptyTrashMut = useEmptyTrash()

// ──────────────────────────────────────────────
// Selection
// ──────────────────────────────────────────────
const selection = useFileSelection(() => files.value)

// ──────────────────────────────────────────────
// Dialogs
// ──────────────────────────────────────────────
const showPermanentDelete = ref(false)
const deleteTarget = ref<FileItem[]>([])
const showEmptyTrash = ref(false)

function handlePermanentDeleteSingle(file: FileItem) {
  deleteTarget.value = [file]
  showPermanentDelete.value = true
}

function handlePermanentDeleteSelected() {
  deleteTarget.value = selection.getSelectedFiles()
  showPermanentDelete.value = true
}

function confirmPermanentDelete() {
  const ids = deleteTarget.value.map((f) => f.id)
  permanentDeleteMut.mutate(ids, {
    onSuccess: () => {
      showPermanentDelete.value = false
      deleteTarget.value = []
      selection.clearSelection()
    },
  })
}

function confirmEmptyTrash() {
  emptyTrashMut.mutate(undefined, {
    onSuccess: () => {
      showEmptyTrash.value = false
    },
  })
}

function handleRestore(file: FileItem) {
  restoreMut.mutate(file.id)
}

function handleRestoreSelected() {
  const selected = selection.getSelectedFiles()
  for (const f of selected) {
    restoreMut.mutate(f.id)
  }
  selection.clearSelection()
}

// ──────────────────────────────────────────────
// Helpers
// ──────────────────────────────────────────────
function formatBytes(bytes: number): string {
  if (bytes === 0) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  return `${parseFloat((bytes / Math.pow(k, i)).toFixed(1))} ${sizes[i]}`
}

function formatDate(dateStr: string | null | undefined): string {
  if (!dateStr) return '—'
  return new Date(dateStr).toLocaleDateString(undefined, {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
  })
}
</script>

<template>
  <div class="flex h-full flex-col overflow-hidden">
    <!-- Header -->
    <div class="shrink-0 px-4 pt-4 md:px-6 md:pt-6">
      <PageHero
        :title="t('trash')"
        :subtitle="t('trash_desc')"
        :icon="Trash2"
        tone="amber"
        compact
      >
        <template #stats>
          <span class="chip-glass">
            <Trash2 :size="12" />
            {{ files.length }} {{ t('items_suffix') }}
          </span>
        </template>
        <template #actions>
          <button
            v-if="selection.hasSelection.value"
            class="btn-glass !py-2"
            @click="handleRestoreSelected"
          >
            <RotateCcw :size="15" />
            {{ t('restore') }}
          </button>
          <button
            v-if="selection.hasSelection.value"
            class="btn !bg-white/95 !py-2 !text-rose-600 hover:!bg-white"
            @click="handlePermanentDeleteSelected"
          >
            <Trash :size="15" />
            {{ t('delete_permanently') }}
          </button>

          <!-- Empty Trash destroys everything, so it is kept apart from the
               per-item actions behind its own menu entry and never shares
               the primary row with Restore. -->
          <button
            v-if="files.length > 0 && !selection.hasSelection.value"
            class="btn !bg-white/95 !py-2 !text-rose-600 hover:!bg-white"
            @click="showEmptyTrash = true"
          >
            <Trash2 :size="15" />
            {{ t('empty_trash') }}
          </button>
        </template>
      </PageHero>
    </div>

    <!-- Error -->
    <div v-if="error" class="flex flex-1 flex-col items-center justify-center gap-3 p-6">
      <p class="text-sm text-red-500">{{ t('error.load_failed') }}</p>
      <button
        class="flex items-center gap-2 rounded-lg bg-primary-600 px-4 py-2 text-sm font-semibold text-white hover:bg-primary-700"
        @click="refetch()"
      >
        <RefreshCw :size="16" />
        {{ t('error.retry') }}
      </button>
    </div>

    <!-- Empty -->
    <div
      v-else-if="!isLoading && files.length === 0"
      class="flex flex-1 flex-col items-center justify-center gap-3 p-6"
    >
      <Trash2 :size="48" class="text-slate-300 dark:text-slate-600" />
      <p class="text-lg font-medium text-slate-400 dark:text-slate-500">
        {{ t('trash_empty') }}
      </p>
    </div>

    <!-- Table -->
    <div
      v-else
      class="no-scrollbar m-4 min-h-0 flex-1 overflow-auto rounded-2xl border border-slate-200/80 bg-white p-4 dark:border-white/10 dark:bg-slate-900/60 md:m-6 md:mt-4"
    >
      <!-- Header row -->
      <div
        class="mb-1 grid items-center gap-2 border-b border-slate-200 px-3 py-2 text-xs font-semibold uppercase tracking-wider text-slate-400 dark:border-slate-700"
        style="grid-template-columns: 28px 1fr 100px 120px 140px 80px"
      >
        <span></span>
        <span>{{ t('files.name') }}</span>
        <span>{{ t('files.size') }}</span>
        <span class="hidden sm:block">{{ t('files.type') }}</span>
        <span class="hidden md:block">{{ t('deleted_at') }}</span>
        <span></span>
      </div>

      <!-- Loading skeleton -->
      <div v-if="isLoading" class="space-y-1">
        <div
          v-for="n in 6"
          :key="n"
          class="h-12 animate-pulse rounded-lg bg-slate-100 dark:bg-slate-800"
        />
      </div>

      <!-- Rows -->
      <div
        v-for="file in files"
        :key="file.id"
        class="group grid cursor-pointer items-center gap-2 rounded-lg px-3 py-2.5 transition-colors"
        style="grid-template-columns: 28px 1fr 100px 120px 140px 80px"
        :class="
          selection.isSelected(file.id)
            ? 'bg-primary-50 dark:bg-primary-900/20'
            : 'hover:bg-slate-50 dark:hover:bg-slate-800/50'
        "
        @click="(e: MouseEvent) => selection.handleClick(file, e)"
      >
        <!-- Icon -->
        <div class="flex items-center justify-center">
          <FileIcon
            :folder="file.is_folder"
            :mime="file.mime_type"
            :filename="file.filename"
            size="sm"
          />
        </div>

        <!-- Name -->
        <span class="truncate text-sm font-medium">{{ file.filename }}</span>

        <!-- Size -->
        <span class="text-sm text-slate-500">
          {{ file.is_folder ? '—' : formatBytes(file.size) }}
        </span>

        <!-- Type -->
        <span class="hidden truncate text-sm text-slate-500 sm:block">
          {{ file.is_folder ? t('files.folder') : (file.mime_type ?? '—') }}
        </span>

        <!-- Deleted at -->
        <span class="hidden text-sm text-slate-500 md:block">
          {{ formatDate(file.deleted_at) }}
        </span>

        <!-- Actions. Reveal on hover for pointer devices, but always visible on
             touch/tablet: there is no hover to trigger it otherwise. -->
        <div
          class="flex items-center gap-1 opacity-0 transition-opacity group-hover:opacity-100 focus-within:opacity-100 max-lg:opacity-100"
        >
          <button
            class="rounded-md p-1 text-slate-400 transition-colors hover:bg-slate-100 hover:text-primary-500 max-sm:p-2 dark:hover:bg-slate-700"
            :title="t('restore')"
            @click.stop="handleRestore(file)"
          >
            <RotateCcw :size="16" />
          </button>
          <button
            class="rounded-md p-1 text-slate-400 transition-colors hover:bg-slate-100 hover:text-red-500 max-sm:p-2 dark:hover:bg-slate-700"
            :title="t('delete_permanently')"
            @click.stop="handlePermanentDeleteSingle(file)"
          >
            <Trash :size="16" />
          </button>
        </div>
      </div>
    </div>

    <!-- Note -->
    <div class="shrink-0 border-t border-slate-200 px-6 py-2 dark:border-slate-700">
      <p class="text-xs text-slate-400">{{ t('trash_note') }}</p>
    </div>

    <!-- Confirm dialogs -->
    <ConfirmActionDialog
      :open="showPermanentDelete"
      :title="t('delete_permanent_title')"
      :message="
        deleteTarget.length === 1
          ? t('delete_permanent_msg')
          : t('delete_batch_msg', { n: deleteTarget.length })
      "
      :confirm-label="t('delete_permanently')"
      variant="danger"
      @close="showPermanentDelete = false"
      @confirm="confirmPermanentDelete"
    />
    <ConfirmActionDialog
      :open="showEmptyTrash"
      :title="t('empty_trash')"
      :message="t('empty_trash_confirm_msg')"
      :confirm-label="t('empty_trash')"
      variant="danger"
      @close="showEmptyTrash = false"
      @confirm="confirmEmptyTrash"
    />
  </div>
</template>
