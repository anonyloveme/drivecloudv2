/**
 * filesApi — API module cho file browser.
 * Tất cả call đi qua shared/api/apiClient.
 */
import { api } from '@/shared/api/apiClient'
import type { FilesResponse, PasteRequest } from '@/shared/types'

/** GET /api/files?path= — danh sách files trong folder */
export function fetchFiles(path: string): Promise<FilesResponse> {
  return api.get<FilesResponse>('/api/files', { path })
}

/** POST /api/folders — tạo folder mới (form data) */
export function createFolder(name: string, path: string): Promise<{ status: string }> {
  return api.postForm<{ status: string }>('/api/folders', { name, path })
}

/** PUT /api/files/:id/rename — đổi tên (form data) */
export function renameFile(
  id: number,
  newName: string,
): Promise<{ status: string; new_name: string }> {
  return api.putForm<{ status: string; new_name: string }>(`/api/files/${id}/rename`, {
    new_name: newName,
  })
}

/** DELETE /api/files/:id — xóa → trash */
export function deleteFile(id: number): Promise<{ status: string }> {
  return api.del<{ status: string }>(`/api/files/${id}`)
}

/** POST /api/actions/paste — copy/move */
export function pasteFiles(req: PasteRequest): Promise<{ status: string }> {
  return api.post<{ status: string }>('/api/actions/paste', req)
}

/** URL cho thumbnail */
export function thumbUrl(id: number): string {
  return `/api/files/${id}/thumb`
}

/** URL cho download */
export function downloadUrl(id: number): string {
  return `/download/${id}`
}

/** URL cho media stream (video/audio, hỗ trợ range requests) */
export function streamUrl(id: number): string {
  return `/api/files/${id}/stream`
}

/** URL cho CBZ page */
export function cbzPageUrl(id: number, pagePath: string): string {
  return `/api/files/${id}/cbz/page?path=${encodeURIComponent(pagePath)}`
}

/** URL cho EPUB resource */
export function epubResourceUrl(id: number, resourcePath: string): string {
  return `/api/files/${id}/epub/resource/${resourcePath}`
}
