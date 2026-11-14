/**
 * File object — khớp với struct database.File trên backend.
 * Các field nullable được đánh dấu optional.
 */
export interface FileItem {
  id: number
  message_id?: number | null
  filename: string
  path: string
  size: number
  mime_type?: string | null
  share_token?: string | null
  is_folder: boolean
  thumb_path?: string | null
  owner: string
  created_at: string
  deleted_at?: string | null
  share_views: number
  share_downloads: number
  status?: string | null

  // Virtual fields (do backend thêm khi trả JSON)
  direct_token?: string
  has_thumb?: boolean
  has_share_password?: boolean
}

/** Response của GET /api/files */
export interface FilesResponse {
  files: FileItem[]
  storage_used: number
}

/** Response của GET /api/search?q= */
export interface SearchResponse {
  files: FileItem[]
  /** Tổng số kết quả khớp (trước khi phân trang) */
  total: number
  /** true khi backend phải cắt bớt vì khớp quá nhiều */
  truncated: boolean
  query: string
}

/** Response của GET /api/trash */
export interface TrashResponse {
  files: FileItem[]
}

/** Response của GET /api/shares */
export interface SharesResponse {
  files: FileItem[]
}

/** Request body cho POST /api/actions/paste */
export interface PasteRequest {
  action: 'copy' | 'move'
  item_ids: number[]
  destination: string
}
