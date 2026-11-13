/**
 * trashApi — API module cho trash operations.
 */
import { api } from '@/shared/api/apiClient'
import type { TrashResponse } from '@/shared/types'

/** GET /api/trash — danh sách items trong thùng rác */
export function fetchTrash(): Promise<TrashResponse> {
  return api.get<TrashResponse>('/api/trash')
}

/** POST /api/files/:id/restore — khôi phục 1 item */
export function restoreFile(id: number): Promise<{ status: string; new_filename: string }> {
  return api.post<{ status: string; new_filename: string }>(`/api/files/${id}/restore`)
}

/** DELETE /api/files/:id/permanent — xóa vĩnh viễn 1 item */
export function permanentDeleteFile(id: number): Promise<{ status: string }> {
  return api.del<{ status: string }>(`/api/files/${id}/permanent`)
}

/** DELETE /api/trash — xóa hết thùng rác */
export function emptyTrash(): Promise<{ status: string }> {
  return api.del<{ status: string }>('/api/trash')
}
