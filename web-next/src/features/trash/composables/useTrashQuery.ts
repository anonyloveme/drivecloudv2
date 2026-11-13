/**
 * useTrashQuery — composable quản lý trash data.
 */
import { useQuery, useMutation, useQueryClient } from '@tanstack/vue-query'
import { computed } from 'vue'
import { fetchTrash, restoreFile, permanentDeleteFile, emptyTrash } from '../api/trashApi'

export const TRASH_QUERY_KEY = ['trash'] as const

/** Hook lấy danh sách trash */
export function useTrashQuery() {
  const query = useQuery({
    queryKey: TRASH_QUERY_KEY,
    queryFn: fetchTrash,
    refetchOnWindowFocus: true,
  })

  const files = computed(() => query.data.value?.files ?? [])

  return { ...query, files }
}

/** Hook khôi phục 1 file */
export function useRestoreFile() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => restoreFile(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: TRASH_QUERY_KEY })
      // Invalidate files list để file khôi phục xuất hiện
      qc.invalidateQueries({ queryKey: ['files'] })
    },
  })
}

/** Hook xóa vĩnh viễn 1 file */
export function usePermanentDeleteFile() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => permanentDeleteFile(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: TRASH_QUERY_KEY })
    },
  })
}

/** Hook xóa vĩnh viễn nhiều files */
export function usePermanentDeleteFiles() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: async (ids: number[]) => {
      for (const id of ids) {
        await permanentDeleteFile(id)
      }
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: TRASH_QUERY_KEY })
    },
  })
}

/** Hook empty trash */
export function useEmptyTrash() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: emptyTrash,
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: TRASH_QUERY_KEY })
    },
  })
}
