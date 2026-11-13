/** Cấu hình chung cho frontend — có thể override qua env */
export const API_BASE = ''

/**
 * Tổng dung lượng lưu trữ (bytes). null = không giới hạn / không biết.
 * Set qua env VITE_STORAGE_TOTAL_BYTES nếu backend có limit.
 */
export const STORAGE_TOTAL_BYTES: number | null = (() => {
  const v = import.meta.env.VITE_STORAGE_TOTAL_BYTES
  return v ? Number(v) : null
})()

/** Kích thước chunk upload mặc định: 50 MB */
export const UPLOAD_CHUNK_SIZE = 50 * 1024 * 1024

/** Số chunk upload đồng thời tối đa */
export const UPLOAD_CONCURRENCY = 3

/** Số lần retry tối đa khi upload chunk lỗi */
export const UPLOAD_MAX_RETRIES = 3
