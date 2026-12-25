import { detectFileType } from '@/features/media/utils/fileType'

/** Never navigate from raw database paths, user-entered text or URL query paths. */
export function isShareFolderName(name: string) {
  return !!name && name !== '.' && name !== '..' && !/[\\/\u0000-\u001f\u007f]/.test(name)
}
export function virtualFolderPath(segments: readonly string[]) {
  return segments.every(isShareFolderName) ? '/' + segments.join('/') : null
}
export function foldSearch(value: string) {
  return value.normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase().replace(/đ/g, 'd').trim()
}
export function formatSharedBytes(bytes: number, locale: string) {
  if (!Number.isFinite(bytes) || bytes < 0) return '—'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']
  const index = bytes ? Math.max(0, Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024)))) : 0
  return new Intl.NumberFormat(locale, { maximumFractionDigits: index ? 1 : 0 }).format(bytes / 1024 ** index) + ' ' + units[index]
}
export function formatSharedDate(date: string, locale: string) {
  const value = new Date(date)
  return Number.isNaN(value.getTime()) ? '' : new Intl.DateTimeFormat(locale, { dateStyle: 'medium' }).format(value)
}
export type PublicPreviewKind = 'image' | 'video' | 'audio' | 'pdf' | 'office' | 'text'
export function previewKind(mimeType: string | null | undefined, filename: string): PublicPreviewKind | null {
  const type = detectFileType(mimeType, filename)
  return ['image', 'video', 'audio', 'pdf', 'office', 'text'].includes(type) ? type as PublicPreviewKind : null
}

export type ShareFailure = 'expired' | 'unavailable' | 'access_denied' | 'rate_limited' | 'load_error'
export function statusOf(error: unknown) {
  return error && typeof error === 'object' && 'status' in error && typeof error.status === 'number' ? error.status : 0
}
export function failureFor(status: number): ShareFailure {
  if (status === 410) return 'expired'
  if (status === 404) return 'unavailable'
  if (status === 403) return 'access_denied'
  if (status === 429) return 'rate_limited'
  return 'load_error'
}
