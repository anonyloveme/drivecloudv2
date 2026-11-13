<script setup lang="ts">
/**
 * FormatFilter — bộ lọc cho danh sách yt-dlp formats.
 * Filter theo type (All/Video/Audio) và resolution.
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { YTDLPFormat } from '../api/remoteApi'

const props = defineProps<{
  formats: YTDLPFormat[]
  modelType: 'all' | 'video' | 'audio'
  modelRes: string
}>()

const emit = defineEmits<{
  'update:modelType': [value: 'all' | 'video' | 'audio']
  'update:modelRes': [value: string]
}>()

const { t } = useI18n()

// Derive unique resolutions from formats
const resolutions = computed(() => {
  const resSet = new Set<string>()
  for (const fmt of props.formats) {
    if (fmt.resolution && fmt.resolution !== 'audio only') {
      resSet.add(fmt.resolution)
    }
  }
  return Array.from(resSet).sort((a, b) => {
    const ha = parseInt(a) || 0
    const hb = parseInt(b) || 0
    return hb - ha
  })
})

const filterTypes = [
  { key: 'all' as const, label: 'remote.ytdlp_filter_all' },
  { key: 'video' as const, label: 'remote.ytdlp_filter_video' },
  { key: 'audio' as const, label: 'remote.ytdlp_filter_audio' },
]
</script>

<template>
  <div class="flex flex-wrap items-center gap-2">
    <!-- Type filter -->
    <div class="flex rounded-lg border border-slate-200 p-0.5 dark:border-slate-700">
      <button
        v-for="ft in filterTypes"
        :key="ft.key"
        class="rounded-md px-2.5 py-1 text-xs font-medium transition-colors"
        :class="
          modelType === ft.key
            ? 'bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
            : 'text-slate-500 hover:text-slate-700 dark:hover:text-slate-300'
        "
        @click="emit('update:modelType', ft.key)"
      >
        {{ t(ft.label) }}
      </button>
    </div>

    <!-- Resolution filter (only when video type) -->
    <select
      v-if="modelType !== 'audio' && resolutions.length > 1"
      :value="modelRes"
      class="rounded-lg border border-slate-200 px-2 py-1 text-xs dark:border-slate-700 dark:bg-slate-800"
      @change="emit('update:modelRes', ($event.target as HTMLSelectElement).value)"
    >
      <option value="">
        {{ t('remote.ytdlp_resolution') }}: {{ t('remote.ytdlp_filter_all') }}
      </option>
      <option v-for="res in resolutions" :key="res" :value="res">
        {{ res }}
      </option>
    </select>
  </div>
</template>
