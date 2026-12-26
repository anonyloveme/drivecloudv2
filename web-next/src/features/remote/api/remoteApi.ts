/**
 * remoteApi — API module cho remote upload, yt-dlp, torrent, gdrive.
 */
import { api } from '@/shared/api/apiClient'
import { decodeDriveDestination, validDriveDestinationPath, validGoogleImportTaskID, type DriveDestinationResponse } from '../utils/gdriveDestination'
import type { UserSettings } from '@/shared/types'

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
  info_job_id: string
  id: string
  title: string
  description?: string
  thumbnail?: string
  uploader?: string
  duration?: number
  upload_date?: string
  ext?: string
  formats: YTDLPFormat[]
}

export function ytdlpStatus(): Promise<{ enabled: boolean; cookies_enabled: boolean; review_required?: boolean }> {
  return api.get('/api/ytdlp/status')
}

export function ytdlpCookiesStatus(): Promise<{ has_cookie: boolean; protected: boolean; cookies_enabled: boolean }> {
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

export function ytdlpFormats(url: string, useCookies = false): Promise<YTDLPInfo> {
  return api.postForm('/api/ytdlp/formats', { url, use_cookies: String(useCookies) })
}

export function ytdlpDownload(
  url: string,
  formatId: string,
  downloadType: string,
  path: string,
  infoJobId: string,
  useCookies = false,
): Promise<{ status: string; task_id: string }> {
  return api.postForm('/api/ytdlp/download', {
    url,
    format_id: formatId,
    info_job_id: infoJobId,
    use_cookies: String(useCookies),
    download_type: downloadType,
    path,
  })
}

// ── Torrent ──

export function torrentStatus(): Promise<{ enabled: boolean; torrent_upload: boolean; review_required?: boolean }> {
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
  can_connect: boolean
  can_configure: boolean
  needs_reconnect: boolean
}

export interface GDriveOAuthStatus {
  connected: boolean
  needs_reconnect: boolean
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
export type DriveAuthMode = 'public' | 'private'
export interface GDrivePreview { name: string; kind: string; files: number; folders: number; skipped: number; bytes: number; unknown_sizes: number; sample: string[] }
export async function gdriveDestination(path: string): Promise<DriveDestinationResponse> {
  const result: unknown = await api.post('/api/gdrive/import', { destination_only: true, path })
  return decodeDriveDestination(result, path)
}
export async function gdriveOpenTaskDestination(taskId: string, signal?: AbortSignal): Promise<string> {
  if (!validGoogleImportTaskID(taskId)) throw Error("invalid_task_id")
  const before = await api.get<UserSettings>("/api/settings/user", undefined, { cache: "no-store", signal })
  if (!before?.username) throw Error("invalid_owner")
  const result = await api.post<{ path?: unknown }>("/api/gdrive/import", { open_task_id: taskId }, { cache: "no-store", signal })
  const after = await api.get<UserSettings>("/api/settings/user", undefined, { cache: "no-store", signal })
  if (before.username !== after?.username || typeof result?.path !== "string" || !validDriveDestinationPath(result.path) || signal?.aborted) throw Error("invalid_destination")
  return result.path
}
export function gdrivePreview(source: string, path: string, authMode: DriveAuthMode, conflictMode: ConflictMode): Promise<GDrivePreview> {
  return api.post('/api/gdrive/import', { folder_url: source, path, auth_mode: authMode, conflict_mode: conflictMode, preview_only: true })
}

export function gdriveImport(
  folderUrl: string,
  path: string,
  conflictMode: ConflictMode = 'rename',
  authMode: DriveAuthMode = 'public',
): Promise<{ task_id: string }> {
  return api.post('/api/gdrive/import', {
    folder_url: folderUrl,
    path,
    conflict_mode: conflictMode,
    auth_mode: authMode,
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

export interface GDriveBrowseEntry { id: string; name: string; kind: 'folder' | 'file'; resource_key?: string; selectable: boolean }
export interface GDriveBrowsePage { entries: GDriveBrowseEntry[]; next_page: string }
export function gdriveBrowse(folder: string, page = ''): Promise<GDriveBrowsePage> {
  return api.post('/api/gdrive/import', { browse_only: true, auth_mode: 'private', browse_folder: folder, browse_page: page })
}
