<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { StoragePoint } from '../api/homeApi'
import { formatDay, formatHomeBytes, formatHomeDate } from '../utils/homeFormat'

const props = defineProps<{ points: StoragePoint[] }>()
const { t, locale, n } = useI18n()
const ordered = computed(() => [...props.points].sort((a, b) => a.date.localeCompare(b.date)))
const peak = computed(() => Math.max(0, ...ordered.value.map((p) => p.active_bytes + p.trashed_bytes)))
function height(value: number) {
  return 100 * Math.max(0, value) / Math.max(1, peak.value) + '%'
}
</script>

<template>
  <div class="space-y-4">
    <div class="flex flex-wrap gap-x-4 gap-y-2 text-xs text-slate-600 dark:text-slate-300">
      <span class="inline-flex items-center gap-2"><span aria-hidden="true" class="size-2.5 rounded-sm bg-primary-600"></span>{{ t('smart.storage.active') }}</span>
      <span class="inline-flex items-center gap-2"><span aria-hidden="true" class="size-2.5 rounded-sm bg-amber-500"></span>{{ t('smart.storage.trash') }}</span>
      <span>{{ t('smart.storage.peak', { value: formatHomeBytes(peak, locale) }) }}</span>
    </div>
    <div class="min-w-0 overflow-x-auto pb-2">
      <div :style="{ gridTemplateColumns: 'repeat(' + ordered.length + ', minmax(2.75rem, 1fr))' }" class="grid min-w-full gap-2">
        <div v-for="point in ordered" :key="point.date" class="min-w-0 text-center">
          <div class="mx-auto flex h-24 max-w-12 flex-col-reverse justify-start overflow-hidden rounded-t-lg bg-slate-100 dark:bg-slate-800"
            :aria-label="t('smart.storage.chart_point', { day: formatDay(point.date, locale), active: formatHomeBytes(point.active_bytes, locale), trash: formatHomeBytes(point.trashed_bytes, locale) })"
            role="img"
          >
            <span :style="{ height: height(point.active_bytes) }" class="block shrink-0 bg-primary-600"></span>
            <span :style="{ height: height(point.trashed_bytes) }" class="block shrink-0 bg-amber-500"></span>
          </div>
          <p class="mt-1 text-[11px] leading-4 text-slate-600 dark:text-slate-300">{{ formatDay(point.date, locale) }}</p>
        </div>
      </div>
    </div>
    <details class="rounded-xl border border-slate-200 px-3 dark:border-slate-700">
      <summary class="flex min-h-11 cursor-pointer list-none items-center justify-between text-sm font-medium">{{ t('smart.storage.exact_values') }} <span aria-hidden="true">⌄</span></summary>
      <ul class="divide-y divide-slate-100 pb-2 dark:divide-slate-800">
        <li v-for="point in [...ordered].reverse()" :key="point.date" class="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)] gap-2 py-2 text-sm">
          <div>
            <p class="font-medium">{{ formatDay(point.date, locale) }}</p>
            <p class="break-words text-xs text-slate-500">{{ formatHomeDate(point.observed_at, locale) }}</p>
          </div>
          <div class="space-y-0.5 text-end">
            <p>{{ t('smart.storage.active') }}: <strong>{{ formatHomeBytes(point.active_bytes, locale) }}</strong></p>
            <p class="text-xs">{{ t('smart.storage.trash') }}: {{ formatHomeBytes(point.trashed_bytes, locale) }}</p>
            <p class="text-xs text-slate-500">{{ t('smart.storage.file_count', { count: n(point.file_count) }) }}</p>
          </div>
        </li>
      </ul>
    </details>
  </div>
</template>
