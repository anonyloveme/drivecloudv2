<script setup lang="ts">
/**
 * MediaView — gallery/list of playable media files.
 * Filter current files to video/audio/image, open preview modal.
 */
import { ref, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Play, RefreshCw } from '@lucide/vue'
import { useQuery } from '@tanstack/vue-query'
import { api } from '@/shared/api/apiClient'
import { thumbUrl } from '@/features/files/api/filesApi'
import { detectFileType } from '../utils/fileType'
import FilePreviewModal from '../components/FilePreviewModal.vue'
import PageHero from '@/shared/components/PageHero.vue'
import FileIcon from '@/shared/components/FileIcon.vue'
import type { FileItem, FilesResponse } from '@/shared/types'

const { t } = useI18n()

const { data, isLoading, error, refetch } = useQuery({
  queryKey: ['files', '/'],
  queryFn: () => api.get<FilesResponse>('/api/files', { path: '/' }),
})

const mediaFiles = computed(() => {
  const allFiles = data.value?.files ?? []
  return allFiles.filter((f) => {
    if (f.is_folder) return false
    const type = detectFileType(f.mime_type, f.filename)
    return type === 'video' || type === 'audio' || type === 'image'
  })
})

const showPreview = ref(false)
const previewFile = ref<FileItem | null>(null)

function openPreview(file: FileItem) {
  previewFile.value = file
  showPreview.value = true
}

function formatBytes(bytes: number): string {
  if (bytes === 0) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  return `${parseFloat((bytes / Math.pow(k, i)).toFixed(1))} ${sizes[i]}`
}
</script>

<template>
  <div class="flex h-full min-w-0 w-full flex-col overflow-hidden">
    <!-- Header -->
    <div class="shrink-0 px-4 pt-4 md:px-6 md:pt-6">
      <PageHero
        :title="t('media.title')"
        :subtitle="t('media.desc')"
        :icon="Play"
        tone="rose"
        compact
      >
        <template #stats>
          <span class="chip-glass">
            <Play :size="12" />
            {{ mediaFiles.length }} {{ t('items_suffix') }}
          </span>
        </template>
        <template #actions>
          <button class="btn-glass !py-2 max-sm:min-h-11 max-sm:min-w-11" :aria-label="t('refresh')" :title="t('refresh')" @click="refetch()">
            <RefreshCw :size="16" :class="isLoading ? 'animate-spin' : ''" />
            <span class="hidden sm:inline">{{ t('refresh') }}</span>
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

    <!-- Loading -->
    <div v-else-if="isLoading" class="flex-1 p-6">
      <div class="workspace-media-grid min-w-0">
        <div
          v-for="n in 8"
          :key="n"
          class="h-40 animate-pulse rounded-xl bg-slate-100 dark:bg-slate-800"
        />
      </div>
    </div>

    <!-- Empty -->
    <div
      v-else-if="mediaFiles.length === 0"
      class="flex flex-1 flex-col items-center justify-center gap-3 p-6"
    >
      <Play :size="48" class="text-slate-300 dark:text-slate-600" />
      <p class="text-lg font-medium text-slate-400">{{ t('media.empty') }}</p>
    </div>

    <!-- Media grid -->
    <div class="no-scrollbar m-4 min-h-0 flex-1 overflow-auto rounded-2xl border border-slate-200/80 bg-white p-4 dark:border-white/10 dark:bg-slate-900/60 md:m-6 md:mt-4">
      <div class="workspace-media-grid min-w-0">
        <div
          v-for="file in mediaFiles"
          :key="file.id"
          class="group cursor-pointer overflow-hidden rounded-xl border border-slate-200 bg-white transition-all hover:border-primary-300 hover:shadow-md dark:border-slate-700 dark:bg-slate-800"
          @click="openPreview(file)"
        >
          <!-- Thumbnail -->
          <div
            class="relative flex h-32 items-center justify-center overflow-hidden bg-slate-50 dark:bg-slate-900"
          >
            <img
              v-if="file.has_thumb"
              :src="thumbUrl(file.id)"
              :alt="file.filename"
              class="h-full w-full object-cover"
              loading="lazy"
            />
            <FileIcon v-else :mime="file.mime_type" :filename="file.filename" size="lg" />
            <!-- Play overlay for video/audio -->
            <div
              v-if="detectFileType(file.mime_type, file.filename) !== 'image'"
              class="absolute inset-0 flex items-center justify-center bg-black/30 opacity-0 transition-opacity group-hover:opacity-100"
            >
              <Play :size="32" class="text-white" />
            </div>
          </div>
          <!-- Info -->
          <div class="p-2">
            <p class="truncate text-sm font-medium">{{ file.filename }}</p>
            <p class="text-xs text-slate-400">{{ formatBytes(file.size) }}</p>
          </div>
        </div>
      </div>
    </div>

    <!-- Preview modal -->
    <FilePreviewModal
      :open="showPreview"
      :file="previewFile"
      :file-list="mediaFiles"
      @close="showPreview = false"
      @navigate="previewFile = $event"
    />
  </div>
</template>
