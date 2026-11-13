/**
 * useSharesQuery — composable quản lý shares data.
 */
import { useQuery, useMutation, useQueryClient } from '@tanstack/vue-query'
import { computed } from 'vue'
import { fetchShares, createShare, revokeShare } from '../api/sharesApi'

export const SHARES_QUERY_KEY = ['shares'] as const

/** Hook lấy danh sách shares */
export function useSharesQuery() {
  const query = useQuery({
    queryKey: SHARES_QUERY_KEY,
    queryFn: fetchShares,
    refetchOnWindowFocus: true,
  })

  const files = computed(() => query.data.value?.files ?? [])

  return { ...query, files }
}

/** Hook tạo share link */
export function useCreateShare() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, password }: { id: number; password?: string }) => createShare(id, password),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: SHARES_QUERY_KEY })
      qc.invalidateQueries({ queryKey: ['files'] })
    },
  })
}

/** Hook revoke share */
export function useRevokeShare() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => revokeShare(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: SHARES_QUERY_KEY })
      qc.invalidateQueries({ queryKey: ['files'] })
    },
  })
}
