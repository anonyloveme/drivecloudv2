/** Response của GET /api/settings/user */
export interface UserSettings {
  theme: string
  username?: string
  is_admin?: boolean
}

/** Response của GET /api/settings/admin (admin only) */
export interface AdminSettings {
  webdav_enabled: boolean
  /** URL đầy đủ để dán vào WebDAV client. */
  webdav_url: string
  /** Tên đăng nhập admin (dùng chung cho WebDAV). */
  admin_username: string
  s3_enabled: boolean
  /** Endpoint S3 đầy đủ. */
  s3_endpoint: string
  s3_access_key: string
  s3_secret_key: string
  upload_api_enabled: boolean
  /** Base URL của Upload API. */
  upload_api_url: string
  upload_api_key: string
  bot_tokens: string
  /** Danh sách bot đã thêm (id + token đã che, không lộ secret) */
  bots: Array<{ id: string; masked: string }>
  bot_count: number
  log_group_id: string
}

/** Response của GET /api/settings/bot-user */
export interface BotUserSettings {
  telegram_user_id: string
  bot_pool_upload_folder: string
}

/** Remote upload check response */
export interface RemoteUploadCheck {
  content_type: string
  content_length: number
  filename: string
  range_support: boolean
}

/** Shared folder files response */
export interface SharedFolderFiles {
  files: import('./file').FileItem[]
  total_size: number
}
