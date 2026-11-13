<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Check, Download, Share2 } from '@lucide/vue'
import type { FileItem } from '@/shared/types'
import { thumbUrl } from '../api/filesApi'
import FileIcon from '@/shared/components/FileIcon.vue'
import { useIsTouch } from '../composables/useTouchGestures'

defineProps<{
  files: FileItem[]
  selectedIds: Set<number>
  isLoading: boolean
}>()

const emit = defineEmits<{
  click: [file: FileItem, event: MouseEvent]
  dblclick: [file: FileItem]
  contextMenu: [file: FileItem, event: MouseEvent]
  download: [file: FileItem]
  share: [file: FileItem]
}>()

const { t } = useI18n()

// Tap tren mobile = mo (giong v1). Desktop dung double-click.
const isTouch = useIsTouch()

function openTile(file: FileItem) {
  emit('dblclick', file)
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
  <div v-if="isLoading" class="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-4 xl:grid-cols-5">
    <div
      v-for="n in 10"
      :key="n"
      class="h-44 animate-pulse rounded-2xl bg-slate-100 dark:bg-white/5"
    />
  </div>

  <!-- Grid -->
  <div v-else class="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-4 xl:grid-cols-5">
    <div
      v-for="file in files"
      :key="file.id"
      class="group relative cursor-pointer overflow-hidden rounded-2xl border bg-white transition-all duration-200 hover:-translate-y-0.5 hover:shadow-lg dark:bg-slate-900/60"
      :class="
        selectedIds.has(file.id)
          ? 'border-indigo-400 ring-2 ring-indigo-200 dark:border-indigo-400/60 dark:ring-indigo-400/20'
          : 'border-slate-200/80 hover:border-indigo-200 dark:border-white/10 dark:hover:border-indigo-400/30'
      "
      @click="isTouch ? openTile(file) : emit('click', file, $event)"
      @dblclick="emit('dblclick', file)"
      @contextmenu.prevent="emit('contextMenu', file, $event)"
    >
      <!-- Selection check -->
      <span
        v-if="selectedIds.has(file.id)"
        class="absolute left-2.5 top-2.5 z-10 flex h-5 w-5 items-center justify-center rounded-full bg-indigo-600 text-white shadow-md"
      >
        <Check :size="11" :stroke-width="3" />
      </span>

      <!-- Hover actions -->
      <div
        class="absolute right-2 top-2 z-10 flex items-center gap-0.5 opacity-0 transition-opacity group-hover:opacity-100 focus-within:opacity-100 max-lg:opacity-100"
      >
        <button
          class="flex h-7 w-7 items-center justify-center rounded-lg bg-white/90 text-slate-500 shadow-sm backdrop-blur hover:text-indigo-600 max-sm:h-11 max-sm:w-11 dark:bg-slate-800/90 dark:text-slate-300 dark:hover:text-indigo-300"
          :title="file.is_folder ? t('download_folder') : t('download')"
          :aria-label="file.is_folder ? t('download_folder') : t('download')"
          @click.stop="emit('download', file)"
        >
          <Download :size="13" />
        </button>
        <button
          class="flex h-7 w-7 items-center justify-center rounded-lg bg-white/90 text-slate-500 shadow-sm backdrop-blur hover:text-indigo-600 max-sm:h-11 max-sm:w-11 dark:bg-slate-800/90 dark:text-slate-300 dark:hover:text-indigo-300"
          :title="t('share_link')"
          :aria-label="t('share_link')"
          @click.stop="emit('share', file)"
        >
          <Share2 :size="13" />
        </button>
      </div>

      <!-- Preview -->
      <div
        class="relative flex h-28 items-center justify-center overflow-hidden"
        :class="
          file.is_folder
            ? 'bg-linear-to-br from-amber-50 to-orange-50 dark:from-amber-400/10 dark:to-orange-400/5'
            : 'bg-linear-to-br from-slate-50 to-slate-100/70 dark:from-white/5 dark:to-white/[0.02]'
        "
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

      <!-- Meta -->
      <div class="flex items-start gap-2 px-3 pb-3 pt-2.5">
        <div class="min-w-0 flex-1">
          <p class="text-[13px] font-bold text-slate-800 line-clamp-2 dark:text-slate-100">
            {{ file.filename }}
          </p>
          <p class="mt-0.5 text-[11px] font-bold text-slate-400">
            {{ file.is_folder ? t('files.folder') : formatBytes(file.size) }}
          </p>
        </div>
        <Share2 v-if="file.share_token" :size="12" class="mt-0.5 shrink-0 text-indigo-400" />
      </div>
    </div>
  </div>
</template>
