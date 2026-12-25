/**
 * apiClient — thin wrapper around fetch cho mọi API call.
 *
 * Trách nhiệm:
 * - Gửi credentials (cookie) với mọi request
 * - Tự động bootstrap CSRF token cookie trước mutation đầu tiên
 * - Tự động attach CSRF token header cho mutation methods
 * - Xử lý 401 → redirect /v2/login
 * - Xử lý 403 CSRF → refresh token + retry 1 lần
 * - Parse JSON response
 */
import { API_BASE } from '@/shared/config'

const CSRF_COOKIE_NAME = 'csrf_token'
const CSRF_HEADER_NAME = 'X-CSRF-Token'

/** Đọc cookie theo tên */
function getCookie(name: string): string | null {
  const match = document.cookie.match(new RegExp(`(?:^|; )${name}=([^;]*)`))
  return match ? decodeURIComponent(match[1]!) : null
}

/** Lấy CSRF token từ cookie */
function getCsrfToken(): string | null {
  return getCookie(CSRF_COOKIE_NAME)
}

/** Kiểm tra method là mutation (cần CSRF) */
function isMutationMethod(method: string): boolean {
  return ['POST', 'PUT', 'PATCH', 'DELETE'].includes(method.toUpperCase())
}

/**
 * Các endpoint KHÔNG cần CSRF header.
 * - /api/upload-api/*: dùng Bearer token auth (public API)
 * - /api/passkey/login/*: public passkey flow
 * - /s/:token/verify: public share password verify
 */
function isCsrfExempt(path: string): boolean {
  if (path.startsWith('/api/upload-api/')) return true
  if (path.startsWith('/api/passkey/login/')) return true
  if (/^\/s\/[^/]+\/verify$/.test(path)) return true
  return false
}

export interface ApiError extends Error {
  status: number
  body: unknown
}

function createApiError(status: number, body: unknown): ApiError {
  const err = new Error(`API error ${status}`) as ApiError
  err.status = status
  err.body = body
  return err
}

export interface RequestOptions extends Omit<RequestInit, 'method' | 'body'> {
  /** Nếu true, không parse JSON mà trả raw Response (dùng cho stream/download) */
  raw?: boolean
  /** Nếu true, bỏ qua CSRF retry logic (dùng bên trong chính hàm retry để tránh loop) */
  _csrfRetried?: boolean
}

type QueryParams = Record<string, string | number | boolean | undefined | null>

// ──────────────────────────────────────────────
// CSRF Bootstrap
// ──────────────────────────────────────────────

/** Promise để tránh gọi bootstrap nhiều lần cùng lúc */
let csrfBootstrapPromise: Promise<boolean> | null = null

/**
 * Bootstrap CSRF token bằng cách gọi GET request tới backend.
 *
 * Phải xử lý 2 trường hợp:
 * 1. User ĐÃ login:  GET / → SPA index → setCSRFCookie(c) ✅
 * 2. User CHƯA login: GET / → 302 redirect về /v2/setup (fresh install)
 *                     hoặc GET /v2/login → SPA index → setCSRFCookie(c) ✅
 *
 * Dùng redirect:'follow' để browser xử lý Set-Cookie trên redirect chain.
 * Phải đọc body (rồi discard) để connection không bị treng.
 *
 * Lưu ý: redirect:'manual' KHÔNG hoạt động vì browser trả opaque-redirect
 * response — headers bị ẩn, Set-Cookie từ 302 không được lưu vào document.cookie.
 */
async function ensureCsrfToken(): Promise<boolean> {
  // Nếu cookie đã có, không cần gọi nữa
  if (getCsrfToken()) return true

  // Nếu đang có một bootstrap request chạy, chờ nó
  if (csrfBootstrapPromise) return csrfBootstrapPromise

  csrfBootstrapPromise = (async () => {
    // Bước 1: GET / — route SPA luôn gọi setCSRFCookie.
    // Fresh install có thể redirect → /v2/setup, trang này cũng set cookie.
    try {
      const resp = await fetch(`${API_BASE}/`, {
        method: 'GET',
        credentials: 'same-origin',
        redirect: 'follow',
      })
      // Đọc body để giải phóng connection, nhưng không dùng
      await resp.text().catch(() => {})
    } catch {
      // Bỏ qua lỗi network
    }

    // Bước 2: Fallback — nếu cookie vẫn chưa có (trường hợp edge),
    // thử trực tiếp GET /v2/login
    if (!getCsrfToken()) {
      try {
        const resp = await fetch(`${API_BASE}/v2/login`, {
          method: 'GET',
          credentials: 'same-origin',
          redirect: 'follow',
        })
        await resp.text().catch(() => {})
      } catch {
        // Bỏ qua lỗi network
      }
    }

    const token = getCsrfToken()
    csrfBootstrapPromise = null
    return !!token
  })()

  return csrfBootstrapPromise
}

// ──────────────────────────────────────────────
// Core request
// ──────────────────────────────────────────────

/**
 * Core fetch wrapper.
 * @param path - API path (VD: '/api/files')
 * @param method - HTTP method
 * @param body - Request body (object → JSON, FormData → multipart, string → raw)
 * @param opts - Additional options
 */
async function request<T = unknown>(
  path: string,
  method: string = 'GET',
  body?: unknown,
  opts: RequestOptions = {},
): Promise<T> {
  const url = `${API_BASE}${path}`
  const headers = new Headers(opts.headers)

  // CSRF cho mutation methods (trừ các endpoint exempt)
  const needsCsrf = isMutationMethod(method) && !isCsrfExempt(path)
  if (needsCsrf) {
    // Đảm bảo CSRF cookie đã được set trước khi gửi request
    await ensureCsrfToken()

    const csrfToken = getCsrfToken()
    if (csrfToken) {
      headers.set(CSRF_HEADER_NAME, csrfToken)
    }
  }

  let bodyInit: BodyInit | undefined
  if (body !== undefined) {
    if (body instanceof FormData) {
      // Không set Content-Type cho FormData — browser tự thêm boundary
      bodyInit = body
    } else if (typeof body === 'string') {
      if (!headers.has('Content-Type')) {
        headers.set('Content-Type', 'text/plain')
      }
      bodyInit = body
    } else {
      if (!headers.has('Content-Type')) {
        headers.set('Content-Type', 'application/json')
      }
      bodyInit = JSON.stringify(body)
    }
  }

  const resp = await fetch(url, {
    ...opts,
    method,
    headers,
    body: bodyInit,
    credentials: 'same-origin',
  })

  // 401 → redirect to login
  if (resp.status === 401) {
    // Tránh redirect loop nếu đang ở trang login
    if (!window.location.pathname.startsWith('/v2/login')) {
      window.location.href = '/v2/login'
    }
    throw createApiError(401, { error: 'unauthorized' })
  }

  // 403 → kiểm tra có phải CSRF error không
  if (resp.status === 403) {
    const text = await resp.text()
    let parsed: unknown
    try {
      parsed = JSON.parse(text)
    } catch {
      parsed = text
    }

    const errBody = parsed as Record<string, unknown>
    const isCsrfError =
      errBody?.error === 'csrf token missing' || errBody?.error === 'csrf token invalid'

    // Nếu là CSRF error VÀ chưa retry → refresh token rồi retry 1 lần
    if (isCsrfError && needsCsrf && !opts._csrfRetried) {
      // Xóa cookie cũ, bootstrap lại
      document.cookie = `${CSRF_COOKIE_NAME}=; expires=Thu, 01 Jan 1970 00:00:00 UTC; path=/;`
      csrfBootstrapPromise = null
      await ensureCsrfToken()

      // Retry request với _csrfRetried=true để tránh loop vô hạn
      return request<T>(path, method, body, { ...opts, _csrfRetried: true })
    }

    throw createApiError(403, parsed)
  }

  // Raw response (cho stream/download)
  if (opts.raw) {
    return resp as unknown as T
  }

  // No content
  if (resp.status === 204) {
    return undefined as T
  }

  // Parse the response once and reject every failed HTTP request. Previously
  // only 401/403 were rejected, so upload 503/500 responses looked successful,
  // the queue skipped the retry, and users saw a false progress update.
  const text = await resp.text()
  let parsed: unknown = undefined
  if (text) {
    try {
      parsed = JSON.parse(text)
    } catch {
      parsed = text
    }
  }
  if (!resp.ok) {
    throw createApiError(resp.status, parsed)
  }
  return parsed as T
}

/** Helper object — API client với các method tiện lợi */
export const api = {
  get: <T = unknown>(path: string, params?: QueryParams, opts: RequestOptions = {}) => {
    const qs = params ? buildQueryString(params) : ''
    return request<T>(`${path}${qs}`, 'GET', undefined, opts)
  },

  post: <T = unknown>(path: string, body?: unknown, opts: RequestOptions = {}) => request<T>(path, 'POST', body, opts),

  put: <T = unknown>(path: string, body?: unknown) => request<T>(path, 'PUT', body),

  patch: <T = unknown>(path: string, body?: unknown) => request<T>(path, 'PATCH', body),

  del: <T = unknown>(path: string) => request<T>(path, 'DELETE'),

  /** POST với form data (application/x-www-form-urlencoded) */
  postForm: <T = unknown>(path: string, data: Record<string, string | number | boolean>) => {
    const formData = new URLSearchParams()
    for (const [key, val] of Object.entries(data)) {
      formData.set(key, String(val))
    }
    return request<T>(path, 'POST', formData.toString(), {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    })
  },

  /** POST với multipart/form-data (dùng cho upload) */
  postMultipart: <T = unknown>(path: string, formData: FormData, opts: RequestOptions = {}) =>
    request<T>(path, 'POST', formData, opts),

  /** PUT với form data */
  putForm: <T = unknown>(path: string, data: Record<string, string | number | boolean>) => {
    const formData = new URLSearchParams()
    for (const [key, val] of Object.entries(data)) {
      formData.set(key, String(val))
    }
    return request<T>(path, 'PUT', formData.toString(), {
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    })
  },

  /** Raw fetch (trả Response object — dùng cho stream) */
  raw: (path: string, method: string = 'GET', body?: unknown) =>
    request<Response>(path, method, body, { raw: true }),
}

function buildQueryString(params: QueryParams): string {
  const parts: string[] = []
  for (const [key, val] of Object.entries(params)) {
    if (val !== undefined && val !== null && val !== '') {
      parts.push(`${encodeURIComponent(key)}=${encodeURIComponent(String(val))}`)
    }
  }
  if (parts.length === 0) return ''
  return `?${parts.join('&')}`
}
