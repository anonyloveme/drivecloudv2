import { useQuery } from '@tanstack/vue-query'
import { computed, type Ref } from 'vue'
import { fetchActivity, fetchHome, fetchStorageHistory, type ActivityFilter, type HistoryDays } from '../api/homeApi'

export const SMART_QUERY_KEY = ['smart'] as const
export const HOME_QUERY_KEY = ['smart', 'home'] as const

export function useHomeQuery(live = false) {
  return useQuery({
    queryKey: HOME_QUERY_KEY,
    queryFn: fetchHome,
    refetchOnWindowFocus: true,
    staleTime: 5000,
    refetchInterval: live ? 30000 : false,
    refetchIntervalInBackground: false,
  })
}

export function useActivityPreview() {
  return useQuery({
    queryKey: ['smart', 'activity', 'preview'],
    queryFn: () => fetchActivity(30, 'all', 5),
    refetchInterval: 30000,
  })
}

export function useActivityQuery(days: Ref<HistoryDays>, action: Ref<ActivityFilter>, cursor: Ref<string>) {
  return useQuery({
    queryKey: computed(() => ['smart', 'activity', days.value, action.value, cursor.value] as const),
    queryFn: ({ queryKey: [, , range, filter, token] }) => fetchActivity(range, filter, 20, token || undefined),
    refetchInterval: computed(() => cursor.value ? false : 30000),
  })
}

export function useStorageHistoryQuery(days: Ref<HistoryDays>) {
  return useQuery({
    queryKey: computed(() => ['smart', 'storage-history', days.value] as const),
    queryFn: ({ queryKey: [, , range] }) => fetchStorageHistory(range),
  })
}
