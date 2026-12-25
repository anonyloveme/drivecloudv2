/**
 * Read-only public share endpoints. Never use owner APIs or the authenticated
 * app client here; the token and the optional share-specific cookie define scope.
 */
export interface SharedFile {
  id: number
  filename: string
  size: number
  created_at: string
  is_folder: boolean
  mime_type?: string | null
  has_thumb: boolean
}

export interface SharedFolderFiles {
  name: string
  files: SharedFile[]
  total_size: number
}

export interface ShareMeta {
  filename: string
  size: number
  mimeType: string | null
  isFolder: boolean
  hasThumb: boolean
}

export interface SharePublicError {
  status: number
  error: string
}
const root = (token: string) => '/s/' + encodeURIComponent(token)
function publicError(status: number, error: string): SharePublicError { return { status, error } }

async function readResponse<T>(response: Response): Promise<T> {
  if (response.status === 401) throw publicError(401, 'password_required')
  if (!response.ok) throw publicError(response.status, 'share_unavailable')
  try { return await response.json() as T }
  catch { throw publicError(0, 'invalid_response') }
}

function nonnegative(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0
}

/** Whitelist safe public fields; no owner, raw path, local thumb path, or internal IDs. */
export function normalizeSharedFile(value: unknown): SharedFile {
  if (!value || typeof value !== 'object') throw publicError(0, 'invalid_response')
  const file = value as Partial<SharedFile>
  if (typeof file.id !== 'number' || !Number.isSafeInteger(file.id) || file.id <= 0 ||
      typeof file.filename !== 'string' || !file.filename ||
      typeof file.is_folder !== 'boolean' || !nonnegative(file.size)) {
    throw publicError(0, 'invalid_response')
  }
  return {
    id: file.id,
    filename: file.filename,
    size: file.size,
    created_at: typeof file.created_at === 'string' ? file.created_at : '',
    is_folder: file.is_folder,
    mime_type: typeof file.mime_type === 'string' ? file.mime_type : null,
    has_thumb: file.has_thumb === true,
  }
}

/** GET /s/:token/meta for both files and folders. Always branch on metadata first. */
export async function getShareMeta(token: string, signal?: AbortSignal): Promise<ShareMeta> {
  const response = await fetch(root(token) + '/meta', {
    credentials: 'same-origin', cache: 'no-store', signal,
  })
  const data = await readResponse<{ filename?: unknown; size?: unknown; mime_type?: unknown; is_folder?: unknown; has_thumb?: unknown }>(response)
  if (!data || typeof data.filename !== 'string' || !data.filename ||
      typeof data.is_folder !== 'boolean' || !nonnegative(data.size)) throw publicError(0, 'invalid_response')
  return {
    filename: data.filename,
    size: data.size,
    mimeType: typeof data.mime_type === 'string' ? data.mime_type : null,
    isFolder: data.is_folder,
    hasThumb: data.has_thumb === true,
  }
}

/** GET the listing for a virtual path relative to this share's root. */
export async function fetchSharedFolderFiles(token: string, path = '/', signal?: AbortSignal): Promise<SharedFolderFiles> {
  const response = await fetch(root(token) + '/api/files?path=' + encodeURIComponent(path), {
    credentials: 'same-origin', cache: 'no-store', signal,
  })
  const data = await readResponse<{ name?: unknown; files?: unknown; total_size?: unknown }>(response)
  if (!data || !nonnegative(data.total_size) ||
      (data.files != null && !Array.isArray(data.files))) throw publicError(0, 'invalid_response')
  return {
    name: typeof data.name === 'string' ? data.name : '',
    files: (Array.isArray(data.files) ? data.files : []).map(normalizeSharedFile),
    total_size: data.total_size,
  }
}

export async function verifySharePassword(token: string, password: string, signal?: AbortSignal): Promise<{ status: string }> {
  const form = new URLSearchParams()
  form.set('password', password)
  const response = await fetch(root(token) + '/verify', {
    method: 'POST', body: form, credentials: 'same-origin', cache: 'no-store', signal,
  })
  if (response.status === 401) throw publicError(401, 'incorrect_password')
  return readResponse<{ status: string }>(response)
}
export function shareDownloadUrl(token: string) { return root(token) + '/download' }
export function shareStreamUrl(token: string) { return root(token) + '/stream' }
export function shareThumbUrl(token: string) { return root(token) + '/thumb' }
export function shareFolderDownloadUrl(token: string, path?: string) {
  return root(token) + '/zip' + (path && path !== '/' ? '?path=' + encodeURIComponent(path) : '')
}
export function shareFileDownloadUrl(token: string, fileId: number) { return root(token) + '/file/' + fileId + '/dl' }
export function shareFileStreamUrl(token: string, fileId: number) { return root(token) + '/file/' + fileId + '/stream' }
export function shareFileThumbUrl(token: string, fileId: number) { return root(token) + '/file/' + fileId + '/thumb' }
