<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Download, Share2 } from '@lucide/vue'
import type { FileItem } from '@/shared/types'
import { thumbUrl } from '../api/filesApi'
import FileIcon from '@/shared/components/FileIcon.vue'

defineProps<{
  files: FileItem[]
  selectedIds: Set<number>
  isLoading: boolean
}>()

const emit = defineEmits<{
  click: [file: FileItem, event: MouseEvent]
  dblclick: [file: FileItem, event?: MouseEvent]
  /** Click vào tên/icon/thumbnail -> mở file (giống Google Drive). */
  open: [file: FileItem, event?: MouseEvent]
  /** Tích/bỏ tích checkbox — chọn nhiều không cần giữ Ctrl. */
  toggle: [file: FileItem]
  contextMenu: [file: FileItem, event: MouseEvent]
  download: [file: FileItem]
  share: [file: FileItem]
}>()

const { t } = useI18n()

// Tap tren mobile = mo (giong v1). Desktop dung double-click.
const openTile = (file: FileItem, e?: MouseEvent) => emit('open', file, e)

/**
 * Vùng chọn của tile (viền/khung, không phải thumbnail hay tên) -> chọn.
 * Ctrl/Shift được chuyển tiếp để view xử lý gộp vùng chọn.
 */
function onTileClick(file: FileItem, e: MouseEvent) {
  emit('click', file, e)
}

/** Thumbnail -> MỞ (giống Google Drive grid view). */
function onThumbClick(file: FileItem, e: MouseEvent) {
  if (e.ctrlKey || e.metaKey || e.shiftKey) {
    emit('click', file, e)
    return
  }
  e.stopPropagation()
  openTile(file, e)
}

function formatBytes(bytes: number): string {
  if (bytes === 0) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.min(sizes.length - 1, Math.floor(Math.log(bytes) / Math.log(k)))
  return `${parseFloat((bytes / Math.pow(k, i)).toFixed(1))} ${sizes[i]}`
}
</script>

<template>
  <!-- Loading skeleton -->
  <div v-if="isLoading" class="workspace-file-grid min-w-0">
    <div
      v-for="n in 10"
      :key="n"
      class="h-44 animate-pulse rounded-2xl bg-slate-100 dark:bg-white/5"
    />
  </div>

  <!-- Grid -->
  <div v-else class="workspace-file-grid min-w-0">
    <div
      v-for="file in files"
      :key="file.id"
      class="group relative cursor-pointer overflow-hidden rounded-2xl border bg-white transition-all duration-200 hover:-translate-y-0.5 hover:shadow-lg dark:bg-slate-900/60"
      :class="
        selectedIds.has(file.id)
          ? 'border-primary-400 ring-2 ring-primary-200 dark:border-primary-400/60 dark:ring-primary-400/20'
          : 'border-slate-200/80 hover:border-primary-200 dark:border-white/10 dark:hover:border-primary-400/30'
      "
      @click="onTileClick(file, $event)"
      @dblclick="emit('dblclick', file, $event)"
      @contextmenu.prevent="emit('contextMenu', file, $event)"
    >
      <!-- Checkbox chọn: luôn hiện để biết đã chọn gì (giống v1) -->
      <label
        class="absolute left-2 top-2 z-10 flex h-7 w-7 cursor-pointer items-center justify-center rounded-lg bg-white/90 shadow-sm backdrop-blur max-sm:h-11 max-sm:w-11 dark:bg-slate-800/90"
        @click.stop
        @dblclick.stop
      >
        <input
          type="checkbox"
          class="h-4 w-4 cursor-pointer accent-primary-600 max-sm:h-5 max-sm:w-5"
          :checked="selectedIds.has(file.id)"
          :aria-label="file.filename"
          @change="emit('toggle', file)"
        />
      </label>

      <!-- Hover actions -->
      <div
        class="absolute right-2 top-2 z-10 flex items-center gap-0.5 opacity-0 transition-opacity group-hover:opacity-100 focus-within:opacity-100 max-lg:opacity-100"
      >
        <button
          class="flex h-7 w-7 items-center justify-center rounded-lg bg-white/90 text-slate-500 shadow-sm backdrop-blur hover:text-primary-600 max-sm:h-11 max-sm:w-11 dark:bg-slate-800/90 dark:text-slate-300 dark:hover:text-primary-300"
          :title="file.is_folder ? t('download_folder') : t('download')"
          :aria-label="file.is_folder ? t('download_folder') : t('download')"
          @click.stop="emit('download', file)"
        >
          <Download :size="13" />
        </button>
        <button
          class="flex h-7 w-7 items-center justify-center rounded-lg bg-white/90 text-slate-500 shadow-sm backdrop-blur hover:text-primary-600 max-sm:h-11 max-sm:w-11 dark:bg-slate-800/90 dark:text-slate-300 dark:hover:text-primary-300"
          :title="t('share_link')"
          :aria-label="t('share_link')"
          @click.stop="emit('share', file)"
        >
          <Share2 :size="13" />
        </button>
      </div>

      <!-- Preview: click vào thumbnail = MỞ (giống Google Drive grid) -->
      <div
        class="relative flex h-28 items-center justify-center overflow-hidden"
        :class="
          file.is_folder
            ? 'bg-linear-to-br from-amber-50 to-orange-50 dark:from-amber-400/10 dark:to-orange-400/5'
            : 'bg-linear-to-br from-slate-50 to-slate-100/70 dark:from-white/5 dark:to-white/[0.02]'
        "
        @click="onThumbClick(file, $event)"
      >
        <img
          v-if="file.has_thumb && !file.is_folder"
          :src="thumbUrl(file.id)"
          :alt="file.filename"
          class="h-full w-full object-cover transition-transform duration-500 group-hover:scale-[1.04]"
          loading="lazy"
        />
        <FileIcon v-else :folder="file.is_folder" :mime="file.mime_type" :filename="file.filename" size="xl" />
      </div>

      <!-- Meta: click vào TÊN cũng MỞ -->
      <button type="button" :aria-label="file.filename" class="flex min-h-11 w-full text-start items-start gap-2 px-3 pb-3 pt-2.5 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-primary-500" @click.stop="onThumbClick(file, $event)">
        <div class="min-w-0 flex-1">
          <p class="break-words text-[13px] font-bold text-slate-800 line-clamp-2 [overflow-wrap:anywhere] dark:text-slate-100">
            {{ file.filename }}
          </p>
          <p class="mt-0.5 text-[11px] font-bold text-slate-400">
            {{ file.is_folder ? t('files.folder') : formatBytes(file.size) }}
          </p>
        </div>
        <Share2 v-if="file.share_token" :size="12" class="mt-0.5 shrink-0 text-primary-400" />
      </button>
    </div>
  </div>
</template>
