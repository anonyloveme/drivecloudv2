export const VAULT_ROOT = '/api/tools/base64/vault'
export const MAX_VAULT_BYTES = 50 * 1024 * 1024
export const VAULT_STATES = [
  'reserved',
  'receiving',
  'storing',
  'ready',
  'failed',
  'cancelled',
  'uncertain',
  'delete_pending',
] as const
export type VaultState = (typeof VAULT_STATES)[number]
export type VaultFormat = 'packet' | 'raw' | 'dataurl'
export interface VaultAsset {
  id: string
  name: string
  mime: string
  size: number
  sha256: string
  state: VaultState
  received: number
  stored: number
  created_unix: number
  updated_unix: number
  deletion_blocked: boolean
}
export interface VaultInventory {
  items: VaultAsset[]
  max_bytes: number
  owner_quota: number
  max_assets: number
  retention: 'until_deleted'
}
export const VAULT_ERRORS = [
  'asset_not_found',
  'invalid_input',
  'vault_limit',
  'vault_busy',
  'vault_rate_limit',
  'vault_state_conflict',
  'storage_unavailable',
  'integrity_mismatch',
  'staging_capacity',
  'reconciliation_required',
  'recovered_filename_deletion_blocked',
  'vault_unavailable',
  'vault_cancelled',
  'unauthorized',
  'csrf',
  'network',
  'invalid_response',
  'vault_failed',
] as const
export type VaultErrorCode = (typeof VAULT_ERRORS)[number]
export class VaultClientError extends Error {
  readonly code: VaultErrorCode
  constructor(code: VaultErrorCode) {
    super(code)
    this.code = code
    this.name = 'VaultClientError'
  }
}
function record(input: unknown): Record<string, unknown> {
  if (!input || typeof input !== 'object' || Array.isArray(input))
    throw new VaultClientError('invalid_response')
  return input as Record<string, unknown>
}
function integer(value: unknown, min: number, max: number): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= min && value <= max
}
export function validVaultID(id: unknown): id is string {
  return (
    typeof id === 'string' &&
    /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(id)
  )
}
export function parseVaultAsset(input: unknown): VaultAsset {
  const a = record(input)
  if (
    !validVaultID(a.id) ||
    typeof a.name !== 'string' ||
    !a.name ||
    a.name.length > 600 ||
    typeof a.mime !== 'string' ||
    a.mime.length > 256 ||
    !integer(a.size, 0, MAX_VAULT_BYTES) ||
    !integer(a.received, 0, a.size) ||
    !integer(a.stored, 0, a.size) ||
    !integer(a.created_unix, 0, Number.MAX_SAFE_INTEGER) ||
    !integer(a.updated_unix, 0, Number.MAX_SAFE_INTEGER) ||
    (a.deletion_blocked !== undefined && typeof a.deletion_blocked !== 'boolean') ||
    typeof a.state !== 'string' ||
    !(VAULT_STATES as readonly string[]).includes(a.state) ||
    typeof a.sha256 !== 'string' ||
    (a.sha256 !== '' && !/^[0-9a-f]{64}$/.test(a.sha256)) ||
    (a.state === 'ready' &&
      (a.sha256.length !== 64 || a.size !== a.received || a.size !== a.stored))
  ) {
    throw new VaultClientError('invalid_response')
  }
  // Project allowed public fields only: never retain any unrecognized remote ref.
  return {
    id: a.id,
    name: a.name,
    mime: a.mime,
    size: a.size,
    sha256: a.sha256,
    state: a.state as VaultState,
    received: a.received,
    stored: a.stored,
    created_unix: a.created_unix,
    updated_unix: a.updated_unix,
    deletion_blocked: a.deletion_blocked === true,
  }
}
export function parseVaultInventory(input: unknown): VaultInventory {
  const v = record(input)
  if (
    !Array.isArray(v.items) ||
    !integer(v.max_bytes, 1, MAX_VAULT_BYTES) ||
    !integer(v.owner_quota, v.max_bytes, Number.MAX_SAFE_INTEGER) ||
    !integer(v.max_assets, 1, 100) ||
    v.items.length > v.max_assets ||
    v.retention !== 'until_deleted'
  )
    throw new VaultClientError('invalid_response')
  const items = v.items.map(parseVaultAsset)
  if (new Set(items.map((a) => a.id)).size !== items.length)
    throw new VaultClientError('invalid_response')
  return {
    items,
    max_bytes: v.max_bytes,
    owner_quota: v.owner_quota,
    max_assets: v.max_assets,
    retention: v.retention,
  }
}
export function vaultErrorCode(error: unknown): VaultErrorCode {
  if (error instanceof VaultClientError) return error.code
  if (error && typeof error === 'object') {
    const e = error as Record<string, unknown>
    if (e.status === 401) return 'unauthorized'
    const body = e.body
    if (body && typeof body === 'object') {
      const code = (body as Record<string, unknown>).error
      if (code === 'csrf token invalid' || code === 'csrf token missing') return 'csrf'
      if (typeof code === 'string' && (VAULT_ERRORS as readonly string[]).includes(code))
        return code as VaultErrorCode
    }
  }
  return 'vault_failed'
}
export const VAULT_DIAGNOSTICS = ["scope_unavailable","scope_mismatch","scope_changed","peer_resolve_failed","peer_type_unsupported","rpc_peer_invalid","rpc_access_denied","rpc_message_invalid","rpc_auth_unavailable","rpc_rate_limited","rpc_timeout","rpc_cancelled","rpc_channel_read_failed","rpc_message_read_failed","rpc_response_type","message_missing","message_empty","message_wrong_type","message_ambiguous","message_id_mismatch","peer_mismatch","marker_mismatch","media_not_document","document_missing","document_id_invalid","document_id_mismatch","size_mismatch","mime_normalized","mime_mismatch","filename_missing","filename_normalized","filename_mismatch","recovery_author_mismatch","recovery_date_mismatch","recovery_filename_ambiguous","recovery_filename_changed","download_failed","hash_mismatch","downloaded_size_mismatch","invalid_reference","reconcile_lookup_failed"] as const
export type VaultDiagnostic = (typeof VAULT_DIAGNOSTICS)[number]
export function vaultDiagnosticCode(error: unknown): VaultDiagnostic | null {
  if (!error || typeof error !== 'object') return null
  const body = (error as Record<string, unknown>).body
  if (!body || typeof body !== 'object') return null
  const r = body as Record<string, unknown>
  return r.error === 'reconciliation_required' && typeof r.diagnostic === 'string' &&
    (VAULT_DIAGNOSTICS as readonly string[]).includes(r.diagnostic)
    ? r.diagnostic as VaultDiagnostic : null
}
export function assetPath(id: string): string {
  if (!validVaultID(id)) throw new VaultClientError('invalid_input')
  return VAULT_ROOT + '/' + id
}
export function downloadPath(id: string, format: VaultFormat): string {
  if (!validVaultID(id) || !['packet', 'raw', 'dataurl'].includes(format))
    throw new VaultClientError('invalid_input')
  return VAULT_ROOT + '/download/' + id + '?format=' + format
}
export function readCsrfCookie(cookie: string): string | null {
  const match = cookie.match(/(?:^|;\s*)csrf_token=([^;]*)/)
  if (!match?.[1]) return null
  try {
    const token = decodeURIComponent(match[1])
    return token && !/[\r\n]/.test(token) ? token : null
  } catch {
    return null
  }
}
export function sameOriginPath(path: string, origin: string): string {
  const url = new URL(path, origin)
  if (url.origin !== origin || !url.pathname.startsWith(VAULT_ROOT + '/'))
    throw new VaultClientError('invalid_input')
  return url.pathname + url.search
}
export const isPending = (state: VaultState) =>
  state === 'reserved' || state === 'receiving' || state === 'storing'
export const isDownloadable = (state: VaultState) => state === 'ready'
export const isDeletable = (state: VaultState, deletionBlocked = false) => !deletionBlocked && !isPending(state)
export const needsReconciliation = (state: VaultState) =>
  state === 'uncertain' || state === 'delete_pending'
export function percent(bytes: number, total: number, done = false): number {
  return total <= 0
    ? done
      ? 100
      : 0
    : Math.max(0, Math.min(100, Math.floor((bytes / total) * 100)))
}
export interface UploadHandle {
  promise: Promise<VaultAsset>
  abort: () => void
}
interface RawUploadOptions {
  origin: string
  cookie: string
  file: Blob
  id: string
  onProgress: (bytes: number) => void
  makeXHR: () => XMLHttpRequest
}
export function startRawUpload(options: RawUploadOptions): UploadHandle {
  const { origin, cookie, file, id, onProgress, makeXHR } = options
  if (file.size > MAX_VAULT_BYTES) throw new VaultClientError('invalid_input')
  const csrf = readCsrfCookie(cookie)
  if (!csrf) throw new VaultClientError('csrf')
  const path = sameOriginPath(assetPath(id) + '/content', origin)
  const xhr = makeXHR()
  let settled = false
  const promise = new Promise<VaultAsset>((resolve, reject) => {
    function rejectOnce(code: VaultErrorCode) {
      if (!settled) {
        settled = true
        reject(new VaultClientError(code))
      }
    }
    xhr.open('PUT', path, true)
    xhr.responseType = 'json'
    xhr.timeout = 16 * 60 * 1000
    xhr.withCredentials = true
    xhr.setRequestHeader('Content-Type', 'application/octet-stream')
    xhr.setRequestHeader('X-CSRF-Token', csrf)
    xhr.upload.onprogress = (event) => {
      if (!settled && event.loaded >= 0) onProgress(Math.min(file.size, event.loaded))
    }
    xhr.onload = () => {
      if (settled) return
      if (xhr.status !== 200) {
        rejectOnce(vaultErrorCode({ status: xhr.status, body: xhr.response }))
        return
      }
      try {
        const a = parseVaultAsset(xhr.response)
        if (a.id !== id || a.size !== file.size || (a.state !== 'ready' && a.state !== 'cancelled'))
          throw new VaultClientError('invalid_response')
        settled = true
        resolve(a)
      } catch {
        rejectOnce('invalid_response')
      }
    }
    xhr.onerror = () => rejectOnce('network')
    xhr.ontimeout = () => rejectOnce('network')
    xhr.onabort = () => rejectOnce('vault_cancelled')
    try {
      xhr.send(file)
    } catch {
      rejectOnce('network')
    }
  })
  // Never automatically retry PUT: a Telegram send could have succeeded.
  return {
    promise,
    abort: () => {
      if (!settled) xhr.abort()
    },
  }
}
