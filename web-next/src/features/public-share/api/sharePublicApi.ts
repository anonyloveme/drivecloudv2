/**
 * sharePublicApi — API module cho public share page.
 * KHÔNG dùng shared apiClient (không cần CSRF/session).
 * Dùng plain fetch vì đây là public endpoint.
 */

const BASE = ''

export interface SharedFile {
  id: number
  filename: string
  path: string
  size: number
  created_at: string
  is_folder: boolean
  mime_type?: string | null
  has_thumb?: boolean
}

export interface SharedFolderFiles {
  name?: string
  files: SharedFile[]
  total_size: number
}

export interface SingleFileMeta {
  filename: string
  size: number
  mimeType: string | null
}

/** GET /s/:token/api/files?path= — danh sách file trong shared folder */
export async function fetchSharedFolderFiles(
  token: string,
  path: string = '/',
): Promise<SharedFolderFiles> {
  const resp = await fetch(`${BASE}/s/${token}/api/files?path=${encodeURIComponent(path)}`, {
    credentials: 'same-origin',
  })
  if (resp.status === 401) throw { status: 401, error: 'password_required' }
  if (!resp.ok) throw { status: resp.status, error: 'not_found' }
  return resp.json()
}

/**
 * GET /s/:token/meta — lấy metadata JSON cho single file share.
 */
export async function getSingleFileShareMeta(token: string): Promise<SingleFileMeta> {
  const resp = await fetch(`${BASE}/s/${token}/meta`, {
    credentials: 'same-origin',
  })
  if (resp.status === 401) throw { status: 401, error: 'password_required' }
  if (resp.status === 403) throw { status: 403, error: 'password_required' }
  if (!resp.ok) throw { status: resp.status, error: 'not_found' }

  const data = (await resp.json()) as {
    filename?: string
    size?: number
    mime_type?: string | null
  }

  return {
    filename: data.filename || 'Shared File',
    size: data.size ?? 0,
    mimeType: data.mime_type ?? null,
  }
}

/** POST /s/:token/verify — xác thực password cho shared link */
export async function verifySharePassword(
  token: string,
  password: string,
): Promise<{ status: string }> {
  const fd = new URLSearchParams()
  fd.set('password', password)
  const resp = await fetch(`${BASE}/s/${token}/verify`, {
    method: 'POST',
    body: fd,
    credentials: 'same-origin',
  })
  if (resp.status === 401) throw { status: 401, error: 'incorrect_password' }
  if (!resp.ok) throw { status: resp.status, error: 'verify_failed' }
  return resp.json()
}

/** URL helpers cho public share */
export function shareDownloadUrl(token: string): string {
  return `/s/${token}/download`
}

export function shareStreamUrl(token: string): string {
  return `/s/${token}/stream`
}

export function shareThumbUrl(token: string): string {
  return `/s/${token}/thumb`
}

export function shareFolderDownloadUrl(token: string, path?: string): string {
  const qs = path ? `?path=${encodeURIComponent(path)}` : ''
  return `/s/${token}/zip${qs}`
}

export function shareFileDownloadUrl(token: string, fileId: number): string {
  return `/s/${token}/file/${fileId}/dl`
}

export function shareFileStreamUrl(token: string, fileId: number): string {
  return `/s/${token}/file/${fileId}/stream`
}

export function shareFileThumbUrl(token: string, fileId: number): string {
  return `/s/${token}/file/${fileId}/thumb`
}
