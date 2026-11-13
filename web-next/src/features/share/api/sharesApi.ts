/**
 * sharesApi — API module cho share operations.
 */
import { api } from '@/shared/api/apiClient'
import type { SharesResponse } from '@/shared/types'

/** GET /api/shares — danh sách share links */
export function fetchShares(): Promise<SharesResponse> {
  return api.get<SharesResponse>('/api/shares')
}

/** POST /api/files/:id/share — tạo share link (optional password) */
export function createShare(
  id: number,
  password?: string,
): Promise<{ share_token: string; direct_token?: string }> {
  const data: Record<string, string> = {}
  if (password) data.password = password
  return api.postForm<{ share_token: string; direct_token?: string }>(
    `/api/files/${id}/share`,
    data,
  )
}

/** DELETE /api/files/:id/share — thu hồi share link */
export function revokeShare(id: number): Promise<{ status: string }> {
  return api.del<{ status: string }>(`/api/files/${id}/share`)
}
