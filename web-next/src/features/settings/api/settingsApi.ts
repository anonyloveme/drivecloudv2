/**
 * settingsApi — API module cho settings operations.
 */
import { api } from '@/shared/api/apiClient'
import type { AdminSettings, UserSettings } from '@/shared/types'

// ── Account ──
export function getUserSettings(): Promise<UserSettings> {
  return api.get('/api/settings/user')
}

// ── Global (admin) settings ──
export function getAdminSettings(): Promise<AdminSettings> {
  return api.get('/api/settings/admin')
}

export function changePassword(
  oldPassword: string,
  newPassword: string,
): Promise<{ status: string }> {
  return api.postForm('/api/settings/password', {
    old_password: oldPassword,
    new_password: newPassword,
  })
}

export function setTheme(theme: string): Promise<{ status: string }> {
  return api.postForm('/api/settings/user/theme', { theme })
}

// ── WebDAV ──
export function setWebDAV(enabled: boolean): Promise<{ status: string }> {
  return api.postForm('/api/settings/webdav', { enabled: String(enabled) })
}

// ── S3 ──
export function setS3(enabled: boolean): Promise<{ status: string }> {
  return api.postForm('/api/settings/s3', { enabled: String(enabled) })
}

export function setS3Credentials(
  accessKey: string,
  secretKey: string,
): Promise<{ status: string }> {
  return api.postForm('/api/settings/s3/credentials', {
    access_key: accessKey,
    secret_key: secretKey,
  })
}

// ── Upload API ──
export function setUploadAPI(enabled: boolean): Promise<{ status: string }> {
  return api.postForm('/api/settings/upload-api', { enabled: String(enabled) })
}

export function regenerateAPIKey(): Promise<{ status: string; api_key: string }> {
  return api.post('/api/settings/upload-api/regenerate-key')
}

export function deleteAPIKey(): Promise<{ status: string }> {
  return api.del('/api/settings/upload-api/key')
}

// ── Bot pool ──
export function getBotUserSettings(): Promise<{
  telegram_user_id: string
  bot_pool_upload_folder: string
}> {
  return api.get('/api/settings/bot-user')
}

export function setBotUserSettings(data: {
  telegram_user_id: string
  bot_pool_upload_folder: string
}): Promise<{ status: string }> {
  return api.post('/api/settings/bot-user', data)
}

export function setBotPool(data: {
  tokens: string[]
  admin_ids: string
  upload_folder: string
}): Promise<{ results: Array<{ token: string; status: string; error?: string }> }> {
  return api.post('/api/settings/bot-pool', data)
}

// ── Backup ──
export function getBackupStatus(): Promise<Record<string, unknown>> {
  return api.get('/api/settings/backup')
}

export function startBackup(): Promise<{ status: string }> {
  return api.post('/api/settings/backup')
}

export function toggleBackup(enabled: boolean): Promise<{ status: string }> {
  return api.postForm('/api/settings/backup/toggle', { enabled: String(enabled) })
}

export function restoreBackup(file: File): Promise<{ status: string; message: string }> {
  const fd = new FormData()
  fd.set('backup_file', file)
  return api.postMultipart('/api/settings/restore', fd)
}

// ── Passkeys ──
export function listPasskeys(): Promise<
  Array<{ id: number; name: string | null; created_at: string }>
> {
  return api.get('/api/passkeys')
}

export function deletePasskey(id: number): Promise<{ status: string }> {
  return api.del(`/api/passkeys/${id}`)
}

export function renamePasskey(id: number, name: string): Promise<{ status: string }> {
  return api.postForm(`/api/passkeys/${id}/rename`, { name })
}

// ── Restart ──
export function restartApp(): Promise<{ status: string }> {
  return api.post('/api/settings/restart')
}
