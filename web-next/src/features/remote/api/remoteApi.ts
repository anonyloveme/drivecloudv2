/**
 * remoteApi — API module cho remote upload, yt-dlp, torrent, gdrive.
 */
import { api } from '@/shared/api/apiClient'

// ── Remote URL Upload ──

export interface RemoteCheckResult {
  content_type: string
  content_length: number
  filename: string
  range_support: boolean
}

export function remoteUploadCheck(url: string): Promise<RemoteCheckResult> {
  return api.postForm('/api/remote-upload/check', { url })
}

export function remoteUpload(
  url: string,
  path: string,
  overwrite = false,
): Promise<{ status: string; task_id: string }> {
  return api.postForm('/api/remote-upload', { url, path, overwrite: String(overwrite) })
}

// ── yt-dlp ──

export interface YTDLPFormat {
  format_id: string
  format_note: string
  ext: string
  resolution: string
  filesize: number
  filesize_approx: number
  vcodec: string
  acodec: string
  format: string
  height: number
}

export interface YTDLPInfo {
  id: string
  title: string
  description: string
  thumbnail: string
  uploader: string
  duration: number
  upload_date: string
  ext: string
  formats: YTDLPFormat[]
}

export function ytdlpStatus(): Promise<{ enabled: boolean }> {
  return api.get('/api/ytdlp/status')
}

export function ytdlpCookiesStatus(): Promise<{ has_cookie: boolean }> {
  return api.get('/api/ytdlp/cookies/status')
}

export function ytdlpUploadCookies(file: File): Promise<{ status: string }> {
  const fd = new FormData()
  fd.set('cookie_file', file)
  return api.postMultipart('/api/ytdlp/cookies', fd)
}

export function ytdlpDeleteCookies(): Promise<{ status: string }> {
  return api.del('/api/ytdlp/cookies')
}

export function ytdlpFormats(url: string): Promise<YTDLPInfo> {
  return api.postForm('/api/ytdlp/formats', { url })
}

export function ytdlpDownload(
  url: string,
  formatId: string,
  downloadType: string,
  path: string,
): Promise<{ status: string; task_id: string }> {
  return api.postForm('/api/ytdlp/download', {
    url,
    format_id: formatId,
    download_type: downloadType,
    path,
  })
}

// ── Torrent ──

export function torrentStatus(): Promise<{ enabled: boolean }> {
  return api.get('/api/torrent/status')
}

export function torrentAdd(
  input: string,
  path: string,
): Promise<{ status: string; task_id: string }> {
  return api.postForm('/api/torrent/add', { input, path })
}

export function torrentUpload(
  file: File,
  path: string,
): Promise<{ status: string; task_id: string }> {
  const fd = new FormData()
  fd.set('file', file)
  fd.set('path', path)
  return api.postMultipart('/api/torrent/upload', fd)
}

// ── Google Drive ──

export interface GDriveStatus {
  configured: boolean
  api_key_set: boolean
  oauth_connected: boolean
  oauth_client_id: boolean
}

export interface GDriveOAuthStatus {
  connected: boolean
  client_id: boolean
  client_secret: boolean
  redirect_uri: boolean
  config_complete: boolean
}

export function gdriveStatus(): Promise<GDriveStatus> {
  return api.get('/api/gdrive/status')
}

export function gdriveOAuthStatus(): Promise<GDriveOAuthStatus> {
  return api.get('/api/gdrive/oauth/status')
}

/** Chế độ xử lý khi file trùng tên trong thư mục đích. */
export type ConflictMode = 'rename' | 'overwrite' | 'skip'

export function gdriveImport(
  folderUrl: string,
  path: string,
  conflictMode: ConflictMode = 'rename',
): Promise<{ task_id: string }> {
  return api.post('/api/gdrive/import', {
    folder_url: folderUrl,
    path,
    conflict_mode: conflictMode,
  })
}

export function gdriveOAuthStart(): string {
  return '/api/gdrive/oauth/start'
}

export function gdriveSetOAuthConfig(
  clientId: string,
  clientSecret: string,
  redirectUri: string,
): Promise<{ status: string }> {
  return api.post('/api/gdrive/oauth/config', {
    client_id: clientId,
    client_secret: clientSecret,
    redirect_uri: redirectUri,
  })
}

export function gdriveDisconnect(): Promise<{ status: string }> {
  return api.post('/api/gdrive/oauth/disconnect', {})
}

export function gdriveSetApiKey(apiKey: string): Promise<{ status: string }> {
  // Backend dùng c.PostForm("api_key") — phải gửi urlencoded, không phải JSON.
  return api.postForm('/api/gdrive/api-key', { api_key: apiKey })
}
