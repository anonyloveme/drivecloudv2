/**
 * uploadApi — API module cho upload operations.
 */
import { api } from '@/shared/api/apiClient'
import type { TasksResponse } from '@/shared/types'

/** POST /api/upload — gửi 1 chunk (multipart/form-data) */
export function uploadChunk(params: {
  file: Blob
  filename: string
  path: string
  taskId: string
  chunkIndex: number
  totalChunks: number
  chunkSize: number
  totalSize: number
  overwrite: boolean
}): Promise<{ status: string; chunk?: number; message?: string }> {
  const fd = new FormData()
  fd.set('file', params.file, params.filename)
  fd.set('filename', params.filename)
  fd.set('path', params.path)
  fd.set('task_id', params.taskId)
  fd.set('chunk_index', String(params.chunkIndex))
  fd.set('total_chunks', String(params.totalChunks))
  fd.set('chunk_size', String(params.chunkSize))
  fd.set('total_size', String(params.totalSize))
  fd.set('overwrite', params.overwrite ? 'true' : 'false')
  return api.postMultipart('/api/upload', fd)
}

/** POST /api/upload/check-exists — kiểm tra file trùng */
export function checkExists(path: string, filenames: string[]): Promise<{ existing: string[] }> {
  return api.postForm<{ existing: string[] }>('/api/upload/check-exists', {
    path,
    filenames: filenames.join('|'),
  })
}

/** POST /api/cancel_upload — hủy upload */
export function cancelUpload(taskId: string): Promise<{ status: string }> {
  return api.postForm<{ status: string }>('/api/cancel_upload', { task_id: taskId })
}

/** GET /api/tasks — lấy danh sách tasks đang chạy */
export function fetchTasks(): Promise<TasksResponse> {
  return api.get<TasksResponse>('/api/tasks')
}
