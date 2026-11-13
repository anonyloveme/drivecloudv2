/**
 * useFilesQuery — composable quản lý file list data với TanStack Query.
 * Cung cấp query + mutations cho file operations.
 */
import { useQuery, useMutation, useQueryClient } from '@tanstack/vue-query'
import { computed, type Ref } from 'vue'
import { fetchFiles, createFolder, renameFile, deleteFile } from '../api/filesApi'

/** Query key cho file list — bao gồm path để cache riêng từng folder */
export function filesQueryKey(path: string) {
  return ['files', path] as const
}

/** Hook lấy danh sách files theo path */
export function useFilesQuery(path: Ref<string>) {
  const query = useQuery({
    queryKey: computed(() => filesQueryKey(path.value)),
    queryFn: () => fetchFiles(path.value),
    // refetchOnWindowFocus để đồng bộ khi user quay lại tab
    refetchOnWindowFocus: true,
  })

  const files = computed(() => query.data.value?.files ?? [])
  const storageUsed = computed(() => query.data.value?.storage_used ?? 0)

  return {
    ...query,
    files,
    storageUsed,
  }
}

/** Hook tạo folder mới */
export function useCreateFolder(path: Ref<string>) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ name }: { name: string }) => createFolder(name, path.value),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: filesQueryKey(path.value) })
    },
  })
}

/** Hook rename file/folder */
export function useRenameFile(path: Ref<string>) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, newName }: { id: number; newName: string }) => renameFile(id, newName),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: filesQueryKey(path.value) })
    },
  })
}

/** Hook xóa file → trash */
export function useDeleteFile(path: Ref<string>) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => deleteFile(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: filesQueryKey(path.value) })
    },
  })
}

/** Hook xóa nhiều files */
export function useDeleteFiles(path: Ref<string>) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: async (ids: number[]) => {
      // Xóa tuần tự để backend không bị overload
      for (const id of ids) {
        await deleteFile(id)
      }
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: filesQueryKey(path.value) })
    },
  })
}
