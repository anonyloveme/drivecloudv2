/**
 * setupApi — API module cho Telegram setup wizard.
 */
import { api } from '@/shared/api/apiClient'

// ── Types ──

export interface SystemStatus {
  authorized: boolean
  ready: boolean
  running: boolean
  // Private host capacity is present only for admins.
  storage_total?: number
  storage_free?: number
  admin_exists: boolean
  authenticated?: boolean
  is_admin?: boolean
  setup_complete: boolean
  has_default_api: boolean
  // Admin or current anonymous setup lease only.
  log_group_id?: string
}

export interface TGStatus {
  authorized: boolean
  authState: string
  qr_url?: string
  transient_error?: string
  error?: string
}

export interface BotVerifyResult {
  token: string
  status: string
  error?: string
}

// ── API calls ──

export function getSystemStatus(signal?: AbortSignal): Promise<SystemStatus> {
  return api.get<SystemStatus>('/api/system/status', undefined, { signal, cache: 'no-store' })
}

export function setupConfig(params: {
  apiId?: string
  apiHash?: string
  siteUrl?: string
  restoreDefault?: boolean
}): Promise<{ status: string }> {
  const data: Record<string, string> = {}
  if (params.restoreDefault) {
    data.restore_default = 'true'
  } else {
    if (params.apiId) data.api_id = params.apiId
    if (params.apiHash) data.api_hash = params.apiHash
  }
  if (params.siteUrl) data.site_url = params.siteUrl
  return api.postForm('/api/setup/config', data)
}

export function setupTGPhone(phone: string): Promise<{ status: string }> {
  return api.postForm('/api/setup/tg/phone', { phone })
}

export function setupTGQR(signal?: AbortSignal): Promise<{ status: string }> {
  return api.post('/api/setup/tg/qr', undefined, { signal })
}

export function setupTGCode(code: string): Promise<{ status: string }> {
  return api.postForm('/api/setup/tg/code', { code })
}

export function setupTGPassword(password: string): Promise<{ status: string }> {
  return api.postForm('/api/setup/tg/password', { password })
}

export function setupTGCancel(): Promise<{ status: string }> {
  return api.post('/api/setup/tg/cancel', undefined, {signal:AbortSignal.timeout(5000)})
}

export function setupTGStatus(signal?: AbortSignal): Promise<TGStatus> {
  return api.get<TGStatus>('/api/setup/tg/status', undefined, {signal,cache:'no-store'})
}

export function setupVerifyBots(tokens: string[]): Promise<{ results: BotVerifyResult[] }> {
  return api.post('/api/setup/tg/verify-bots', { tokens })
}

export function setupTestLogGroup(logGroupId: string): Promise<{ status: string }> {
  return api.postForm('/api/setup/tg/test-log-group', { log_group_id: logGroupId })
}

/** Only valid while no admin exists — verifies order bot/log group → admin. */
export function setupCreateAdmin(
  username: string,
  password: string,
): Promise<{ status: string; error?: string }> {
  return api.postForm('/setup', { username, password })
}

export function setupRestart(signal?: AbortSignal): Promise<{ status: string }> {
  return api.post('/api/setup/restart', undefined, { signal })
}

/** URL for QR code image */
export function qrImageUrl(): string {
  return '/api/setup/tg/qr/image'
}
