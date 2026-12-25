<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Activity, ArrowDownToLine, FolderPlus, Pencil, RotateCcw, Trash2, Upload } from '@lucide/vue'
import { ACTIVITY_ACTIONS, type ActivityEvent } from '../api/homeApi'
import { formatHomeBytes, formatHomeDate } from '../utils/homeFormat'

defineProps<{ events: ActivityEvent[]; compact?: boolean }>()
const { t, locale } = useI18n()
const styles = {
  upload: { icon: Upload, color: 'bg-primary-50 text-primary-700 dark:bg-primary-500/15 dark:text-primary-200' },
  file_received: { icon: ArrowDownToLine, color: 'bg-teal-50 text-teal-700 dark:bg-teal-500/15 dark:text-teal-200' },
  folder_created: { icon: FolderPlus, color: 'bg-primary-50 text-primary-700 dark:bg-primary-500/15 dark:text-primary-200' },
  rename: { icon: Pencil, color: 'bg-violet-50 text-violet-700 dark:bg-violet-500/15 dark:text-violet-200' },
  trash: { icon: Trash2, color: 'bg-amber-50 text-amber-800 dark:bg-amber-500/15 dark:text-amber-200' },
  restore: { icon: RotateCcw, color: 'bg-teal-50 text-teal-700 dark:bg-teal-500/15 dark:text-teal-200' },
}
const generic = { icon: Activity, color: 'bg-slate-100 text-slate-700 dark:bg-slate-800 dark:text-slate-200' }
function eventStyle(action: string) { return styles[action as keyof typeof styles] || generic }
function eventLabel(action: string) {
  return t('smart.actions.' + (ACTIVITY_ACTIONS.some((entry) => entry === action) ? action : 'other'))
}
</script>

<template>
  <ul class="divide-y divide-slate-100 dark:divide-slate-800">
    <li v-for="event in events" :key="event.id" class="flex min-w-0 items-start gap-3 py-3">
      <span :class="eventStyle(event.action).color" class="grid size-10 shrink-0 place-items-center rounded-xl">
        <component :is="eventStyle(event.action).icon" :size="18" aria-hidden="true" />
      </span>
      <div class="min-w-0 flex-1">
        <p class="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 text-sm">
          <span class="font-medium text-slate-900 dark:text-slate-100">{{ eventLabel(event.action) }}</span>
          <span v-if="event.filename" class="max-w-full break-all text-slate-600 dark:text-slate-300">
            <bdi>{{ event.filename }}</bdi>
          </span>
        </p>
        <p v-if="event.path && !compact" class="mt-0.5 break-all text-xs text-slate-500 dark:text-slate-400"><bdi>{{ event.path }}</bdi></p>
        <p class="mt-1 flex flex-wrap gap-x-2 text-xs text-slate-500 dark:text-slate-400">
          <time :datetime="event.occurred_at">{{ formatHomeDate(event.occurred_at, locale) }}</time>
          <span v-if="event.size != null">{{ formatHomeBytes(event.size, locale) }}</span>
        </p>
      </div>
    </li>
  </ul>
</template>
