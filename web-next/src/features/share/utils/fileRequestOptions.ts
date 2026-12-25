// File Request limits are independent of the account/storage/Telegram capacity.
export const DEFAULT_REQUEST_HOURS = 72
export const DEFAULT_TOTAL_MIB = 0
export const MAX_FILE_MIB = 50
export const MAX_TOTAL_MIB = 8796093022207
export const DURATION_PRESETS = [
  { value: 24, key: 'hours_24' },
  { value: 72, key: 'days_3' },
  { value: 168, key: 'days_7' },
  { value: 720, key: 'days_30' },
  { value: 0, key: 'never' },
] as const
export const QUOTA_PRESETS = [1024, 2048, 5120] as const
export type QuotaOption = number | 'custom'

export interface RequestLifetime {
  expires_unix?: number
  never_expires?: boolean
}
export interface RequestTotal {
  max_total_bytes: number
  unlimited_total?: boolean
}
export interface CreateOptions {
  hours: number
  quota: QuotaOption
  customMiB: number
  maxFileMiB: number
  password: string
}
export type RequestOptionError = 'invalid_duration' | 'invalid_quota' | 'invalid_file_limit' | 'password_too_long'

export function neverExpires(item: RequestLifetime) {
  return item.never_expires === true || item.expires_unix === 0
}
export function unlimitedTotal(item: RequestTotal) {
  return item.unlimited_total === true || item.max_total_bytes === 0
}
export function quotaMiB(value: QuotaOption, customMiB: number): number {
  return value === 'custom' ? customMiB : value
}
export function maxAllowedFileMiB(totalMiB: number) {
  return totalMiB > 0 ? Math.min(MAX_FILE_MIB, totalMiB) : MAX_FILE_MIB
}
export function isAllowedDuration(hours: number | null): hours is number {
  return DURATION_PRESETS.some((choice) => choice.value === hours)
}
export function validQuota(value: QuotaOption, customMiB: number) {
  if (value === 'custom') return Number.isSafeInteger(customMiB) && customMiB >= 1 && customMiB <= MAX_TOTAL_MIB
  return value === DEFAULT_TOTAL_MIB || QUOTA_PRESETS.some((preset) => preset === value)
}
export function validateCreate(options: CreateOptions): RequestOptionError | null {
  if (!isAllowedDuration(options.hours)) return 'invalid_duration'
  if (!validQuota(options.quota, options.customMiB)) return 'invalid_quota'
  if (!Number.isSafeInteger(options.maxFileMiB) || options.maxFileMiB < 1 || options.maxFileMiB > MAX_FILE_MIB) return 'invalid_file_limit'
  if (new TextEncoder().encode(options.password).length > 72) return 'password_too_long'
  return null
}
export function buildCreatePayload(options: CreateOptions) {
  const error = validateCreate(options)
  if (error) throw new Error(error)
  const total = quotaMiB(options.quota, options.customMiB)
  return {
    hours: options.hours,
    max_mib: total,
    max_file_mib: Math.min(options.maxFileMiB, maxAllowedFileMiB(total)),
    password: options.password,
  }
}
export function buildExpiryPayload(hours: number | null) {
  if (!isAllowedDuration(hours)) throw new Error('invalid_duration')
  return { hours }
}

export function requestSize(bytes: number) {
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']
  if (!Number.isFinite(bytes) || bytes < 0) return { value: 0, unit: 'B', invalid: true }
  const index = bytes === 0 ? 0 : Math.max(0, Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024))))
  return { value: bytes / 1024 ** index, unit: units[index]!, invalid: false }
}
