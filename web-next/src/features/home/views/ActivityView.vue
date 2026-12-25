<script setup lang="ts">
import { computed, inject, ref, watch, type Ref } from 'vue'
import { RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Activity, ChartNoAxesCombined, ChevronLeft, ChevronRight, History, RefreshCw } from '@lucide/vue'
import { useUploadQueue } from '@/features/upload/composables/useUploadQueue'
import { ACTIVITY_ACTIONS, type ActivityFilter, type HistoryDays } from '../api/homeApi'
import { useActivityQuery, useStorageHistoryQuery } from '../composables/useHomeQuery'
import { formatHomeDate } from '../utils/homeFormat'
import ActivityItems from '../components/ActivityItems.vue'
import StorageTrend from '../components/StorageTrend.vue'

const { t, n, locale } = useI18n()
const days = ref<HistoryDays>(30)
const action = ref<ActivityFilter>('all')
const cursor = ref('')
const backStack = ref<string[]>([])
watch([days, action], () => {
  cursor.value = ''
  backStack.value = []
}, { flush: 'sync' })
const result = useActivityQuery(days, action, cursor)
const storage = useStorageHistoryQuery(days)
const page = computed(() => backStack.value.length + 1)
const queue = useUploadQueue()
const panelCollapsed = inject<Ref<boolean>>('uploadPanelCollapsed')
const panelOpen = computed(() => queue.taskList.value.length > 0 && panelCollapsed?.value === false)
const latest = computed(() => {
  const points = storage.data.value?.points || []
  return [...points].sort((a, b) => b.observed_at.localeCompare(a.observed_at))[0]
})
function nextPage() {
  const token = result.data.value?.next_cursor
  if (!token || result.isFetching.value) return
  backStack.value.push(cursor.value)
  cursor.value = token
}
function previousPage() {
  if (!backStack.value.length || result.isFetching.value) return
  cursor.value = backStack.value.pop() || ''
}
async function refresh() {
  await Promise.all([result.refetch(), storage.refetch()])
}
</script>

<template>
  <div class="h-full min-w-0 overflow-y-auto px-3 py-4 sm:px-6 sm:py-6" :class="panelOpen ? 'pb-[calc(5rem_+_min(45vh,380px))] sm:pb-24' : 'pb-24'">
    <div class="workspace-fluid space-y-4 sm:space-y-5">
      <header class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex min-w-0 items-start gap-3">
          <span class="grid size-11 shrink-0 place-items-center rounded-xl bg-primary-50 text-primary-700 dark:bg-primary-500/15 dark:text-primary-200"><History :size="22" aria-hidden="true" /></span>
          <div class="min-w-0">
            <h1 class="text-2xl font-semibold tracking-tight text-slate-900 dark:text-white">{{ t('smart.activity.title') }}</h1>
            <p class="mt-0.5 text-sm text-slate-500 dark:text-slate-400">{{ t('smart.activity.subtitle') }}</p>
          </div>
        </div>
        <button type="button" class="btn-outline min-h-11" :disabled="result.isFetching.value || storage.isFetching.value" @click="refresh">
          <RefreshCw :size="15" :class="result.isFetching.value || storage.isFetching.value ? 'animate-spin' : ''" aria-hidden="true" />
          {{ t('smart.refresh') }}
        </button>
      </header>

      <div role="group" :aria-label="t('smart.activity.period')" class="grid max-w-sm grid-cols-3 gap-1 rounded-xl bg-slate-100 p-1 dark:bg-slate-800">
        <button v-for="range in ([7, 30, 90] as const)" :key="range" type="button" class="min-h-11 rounded-lg px-1.5 text-sm font-semibold"
          :aria-pressed="days === range"
          :class="days === range ? 'bg-white text-primary-700 shadow-sm dark:bg-slate-700 dark:text-primary-200' : 'text-slate-600 hover:bg-slate-200 dark:text-slate-300 dark:hover:bg-slate-700'"
          @click="days = range"
        >{{ t('smart.activity.days', { count: n(range) }) }}</button>
      </div>

      <div class="workspace-history-pair min-w-0">
      <section class="app-card min-w-0 p-4 sm:p-5" aria-labelledby="history-storage-title">
        <h2 id="history-storage-title" class="flex items-center gap-2 font-semibold"><ChartNoAxesCombined :size="19" class="text-primary-600 dark:text-primary-300" aria-hidden="true" />{{ t('smart.storage.history_title') }}</h2>
        <p class="mb-4 mt-1 text-sm text-slate-500 dark:text-slate-400">{{ t('smart.storage.history_scope') }}</p>
        <p v-if="storage.isPending.value" class="py-5 text-sm" role="status">{{ t('loading') }}</p>
        <div v-else-if="storage.isError.value" class="space-y-2 text-sm" role="alert">
          <p>{{ t('smart.storage.history_failed') }}</p>
          <button type="button" class="btn-outline min-h-11" @click="storage.refetch()">{{ t('retry') }}</button>
        </div>
        <div v-else-if="latest && storage.data.value?.points?.length" class="space-y-3">
          <p class="text-xs text-slate-500 dark:text-slate-400">{{ t('smart.storage.last_recorded', { time: formatHomeDate(latest.observed_at, locale) }) }}</p>
          <StorageTrend :points="storage.data.value.points" />
        </div>
        <div v-else class="rounded-xl bg-slate-100 px-4 py-8 text-center dark:bg-slate-800">
          <ChartNoAxesCombined :size="26" class="mx-auto mb-2 text-slate-500" aria-hidden="true" />
          <p class="font-medium">{{ t('smart.storage.history_empty') }}</p>
          <p class="mt-1 text-sm text-slate-500 dark:text-slate-400">{{ t('smart.storage.history_scope') }}</p>
        </div>
      </section>

      <section class="app-card min-w-0 p-4 sm:p-5" aria-labelledby="history-activity-title">
        <header class="mb-4 flex flex-wrap items-start justify-between gap-3">
          <div class="min-w-0">
            <h2 id="history-activity-title" class="flex items-center gap-2 font-semibold"><Activity :size="19" class="text-primary-600 dark:text-primary-300" aria-hidden="true" />{{ t('smart.activity.log_title') }}</h2>
            <p class="mt-1 text-sm text-slate-500 dark:text-slate-400">{{ t('smart.activity.scope') }}</p>
            <p v-if="result.data.value" class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ t('smart.activity.retention', { count: n(result.data.value.history_days) }) }}</p>
          </div>
          <label class="flex min-w-0 w-full flex-col gap-1 text-sm font-medium sm:w-auto">{{ t('smart.activity.filter') }}
            <select v-model="action" class="min-h-11 w-full min-w-0 rounded-lg border border-slate-300 bg-white px-3 py-2 sm:min-w-40 dark:border-slate-600 dark:bg-slate-950">
              <option value="all">{{ t('smart.actions.all') }}</option>
              <option v-for="entry in ACTIVITY_ACTIONS" :key="entry" :value="entry">{{ t('smart.actions.' + entry) }}</option>
            </select>
          </label>
        </header>
        <p v-if="result.isPending.value" class="py-5 text-sm" role="status">{{ t('loading') }}</p>
        <div v-else-if="result.isError.value" class="space-y-2 text-sm" role="alert">
          <p>{{ t('smart.activity.load_failed') }}</p>
          <button type="button" class="btn-outline min-h-11" @click="result.refetch()">{{ t('retry') }}</button>
        </div>
        <template v-else>
          <ActivityItems v-if="result.data.value?.events?.length" :events="result.data.value.events" />
          <div v-else class="rounded-xl bg-slate-100 px-4 py-8 text-center dark:bg-slate-800">
            <Activity :size="26" class="mx-auto mb-2 text-slate-500" aria-hidden="true" />
            <p class="font-medium">{{ t('smart.activity.empty') }}</p>
            <p class="mt-1 text-sm text-slate-500 dark:text-slate-400">{{ t('smart.activity.scope') }}</p>
          </div>
          <footer class="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-slate-200 pt-3 dark:border-slate-800">
            <p role="status" class="text-sm text-slate-500 dark:text-slate-400">{{ t('smart.activity.page', { page: n(page) }) }}</p>
            <div class="flex flex-wrap items-center gap-2">
              <button type="button" class="btn-outline min-h-11" :disabled="!backStack.length || result.isFetching.value" @click="previousPage"><ChevronLeft :size="16" aria-hidden="true" />{{ t('smart.activity.previous') }}</button>
              <button type="button" class="btn-outline min-h-11" :disabled="!result.data.value?.next_cursor || result.isFetching.value" @click="nextPage">{{ t('smart.activity.next') }}<ChevronRight :size="16" aria-hidden="true" /></button>
            </div>
          </footer>
        </template>
      </section>

      </div>

      <RouterLink to="/home" class="inline-flex min-h-11 items-center gap-2 text-sm font-medium text-primary-700 dark:text-primary-300"><ChevronLeft :size="15" aria-hidden="true" />{{ t('smart.home.title') }}</RouterLink>
    </div>
  </div>
</template>
