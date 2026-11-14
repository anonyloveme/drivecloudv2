<script setup lang="ts">
/**
 * StoragePanel — right rail: storage ring, categories and recent uploads.
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Clock3, FileQuestion, HardDrive, Layers } from '@lucide/vue'
import { STORAGE_TOTAL_BYTES } from '@/shared/config'
import type { FileItem } from '@/shared/types'
import { thumbUrl } from '../api/filesApi'
import FileIcon from '@/shared/components/FileIcon.vue'
import { kindOf } from '@/shared/utils/fileKind'

const props = defineProps<{
  storageUsed: number
  files: FileItem[]
}>()

const { t } = useI18n()

const usedBytes = computed(() => props.storageUsed ?? 0)

const storagePercent = computed(() => {
  if (!STORAGE_TOTAL_BYTES) return null
  return Math.min(100, Math.round((usedBytes.value / STORAGE_TOTAL_BYTES) * 100))
})

// Only draw the arc from real data. When no total quota is configured the
// percentage is unknown, so the ring renders empty instead of inventing one.
const ringPercent = computed(() => storagePercent.value ?? 0)

const dash = computed(() => {
  const circumference = 2 * Math.PI * 46
  return `${(ringPercent.value / 100) * circumference} ${circumference}`
})

function formatBytes(bytes: number): string {
  if (!bytes) return '0 B'
  const k = 1024
  const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.min(sizes.length - 1, Math.floor(Math.log(bytes) / Math.log(k)))
  return `${parseFloat((bytes / Math.pow(k, i)).toFixed(1))} ${sizes[i]}`
}

interface Category {
  key: string
  label: string
  tone: string
  count: number
}

const categories = computed<Category[]>(() => {
  const counts: Record<string, number> = {}
  for (const f of props.files) {
    if (f.is_folder) continue
    const kind = kindOf(f.mime_type, f.filename)
    const group =
      kind === 'image'
        ? 'images'
        : kind === 'video'
          ? 'videos'
          : kind === 'audio'
            ? 'music'
            : ['pdf', 'doc', 'sheet', 'text', 'epub', 'comic'].includes(kind)
              ? 'docs'
              : 'other'
    counts[group] = (counts[group] ?? 0) + 1
  }

  return [
    { key: 'docs', label: t('type_doc'), tone: 'bg-sky-400', count: counts.docs ?? 0 },
    { key: 'images', label: t('type_image'), tone: 'bg-emerald-400', count: counts.images ?? 0 },
    { key: 'videos', label: t('type_video'), tone: 'bg-rose-400', count: counts.videos ?? 0 },
    { key: 'music', label: t('type_audio'), tone: 'bg-primary-400', count: counts.music ?? 0 },
    { key: 'other', label: t('type_unknown'), tone: 'bg-slate-400', count: counts.other ?? 0 },
  ].filter((c) => c.count > 0)
})

const recentFiles = computed(() =>
  [...props.files]
    .filter((f) => !f.is_folder)
    .sort((a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime())
    .slice(0, 4),
)

const totalFolders = computed(() => props.files.filter((f) => f.is_folder).length)
</script>

<template>
  <aside class="hidden w-[300px] shrink-0 flex-col gap-4 overflow-y-auto xl:flex no-scrollbar">
    <!-- Storage ring -->
    <section class="app-card p-5">
      <div class="mb-4 flex items-center gap-2">
        <span class="flex h-8 w-8 items-center justify-center rounded-xl bg-primary-50 text-primary-600 dark:bg-primary-500/15 dark:text-primary-300">
          <HardDrive :size="15" />
        </span>
        <h3 class="text-sm font-extrabold text-slate-700 dark:text-slate-200">{{ t('storage.title') }}</h3>
      </div>

      <div class="relative mx-auto flex h-36 w-36 items-center justify-center">
        <svg viewBox="0 0 120 120" class="h-full w-full -rotate-90">
          <circle
            cx="60"
            cy="60"
            r="46"
            fill="none"
            stroke="currentColor"
            class="text-slate-100 dark:text-white/10"
            stroke-width="11"
          />
          <circle
            cx="60"
            cy="60"
            r="46"
            fill="none"
            stroke="url(#storageGradient)"
            stroke-width="11"
            stroke-linecap="round"
            :stroke-dasharray="dash"
            class="transition-all duration-700"
          />
          <defs>
            <linearGradient id="storageGradient" x1="0" y1="0" x2="1" y2="1">
              <stop offset="0%" stop-color="#6366f1" />
              <stop offset="55%" stop-color="#8b5cf6" />
              <stop offset="100%" stop-color="#06b6d4" />
            </linearGradient>
          </defs>
        </svg>
        <div class="absolute inset-0 flex flex-col items-center justify-center text-center">
          <span class="text-xl font-extrabold text-slate-800 dark:text-white">
            {{ storagePercent !== null ? `${storagePercent}%` : formatBytes(usedBytes) }}
          </span>
          <span class="mt-0.5 text-[10px] font-extrabold uppercase tracking-[0.14em] text-slate-400">
            {{ t('storage.used') }}
          </span>
        </div>
      </div>

      <p class="mt-3 text-center text-[11px] font-bold text-slate-400">
        {{ formatBytes(usedBytes) }}
        <span v-if="STORAGE_TOTAL_BYTES"> / {{ formatBytes(STORAGE_TOTAL_BYTES) }}</span>
      </p>
    </section>

    <!-- Categories -->
    <section v-if="categories.length > 0" class="app-card p-5">
      <div class="mb-3 flex items-center gap-2">
        <span class="flex h-8 w-8 items-center justify-center rounded-xl bg-primary-50 text-primary-600 dark:bg-primary-500/15 dark:text-primary-300">
          <Layers :size="15" />
        </span>
        <h3 class="text-sm font-extrabold text-slate-700 dark:text-slate-200">
          {{ t('storage.categories') }}
        </h3>
      </div>
      <div class="space-y-1">
        <div
          v-for="cat in categories"
          :key="cat.key"
          class="flex items-center justify-between rounded-xl px-2 py-1.5 transition-colors hover:bg-slate-50 dark:hover:bg-white/5"
        >
          <span class="flex items-center gap-2 text-xs font-bold text-slate-600 dark:text-slate-300">
            <span class="h-2 w-2 rounded-full" :class="cat.tone" />
            {{ cat.label }}
          </span>
          <span class="chip-neutral !px-2 !py-0.5">{{ cat.count }}</span>
        </div>
      </div>
      <p class="mt-3 text-[11px] font-bold text-slate-400">
        {{ totalFolders }} {{ t('files.folder').toLowerCase() }}
      </p>
    </section>

    <!-- Recent -->
    <section v-if="recentFiles.length > 0" class="app-card p-5">
      <div class="mb-3 flex items-center gap-2">
        <span class="flex h-8 w-8 items-center justify-center rounded-xl bg-amber-50 text-amber-600 dark:bg-amber-500/15 dark:text-amber-300">
          <Clock3 :size="15" />
        </span>
        <h3 class="text-sm font-extrabold text-slate-700 dark:text-slate-200">
          {{ t('storage.recent') }}
        </h3>
      </div>
      <div class="space-y-1">
        <div
          v-for="file in recentFiles"
          :key="file.id"
          class="flex items-center gap-2.5 rounded-xl px-2 py-1.5 transition-colors hover:bg-slate-50 dark:hover:bg-white/5"
        >
          <img
            v-if="file.has_thumb"
            :src="thumbUrl(file.id)"
            :alt="file.filename"
            class="h-8 w-8 rounded-lg object-cover ring-1 ring-black/5 dark:ring-white/10"
            loading="lazy"
          />
          <FileIcon v-else :mime="file.mime_type" :filename="file.filename" size="xs" />
          <div class="min-w-0 flex-1">
            <p class="truncate text-xs font-bold text-slate-700 dark:text-slate-200">
              {{ file.filename }}
            </p>
            <p class="text-[10px] font-bold text-slate-400">{{ formatBytes(file.size) }}</p>
          </div>
        </div>
      </div>
      <div v-if="recentFiles.length === 0" class="flex flex-col items-center py-4 text-slate-400">
        <FileQuestion :size="22" />
      </div>
    </section>
  </aside>
</template>
