/** ArtPlayer renders label and subtitle markup via innerHTML, not Vue interpolation. */
export function escapeMediaLabel(value: string): string {
  return value.replace(/[&<>'"]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', "'": '&#39;', '"': '&quot;' })[c] || c)
}

export type MediaPlaybackFailure = 'unsupported' | 'decode' | 'network' | 'unknown'

/** Classification only; never claim a codec is supported based on filename. */
export function mediaPlaybackFailure(error: { code?: number } | null | undefined): MediaPlaybackFailure {
  switch (error?.code) {
    case 4: return 'unsupported'
    case 3: return 'decode'
    case 2: return 'network'
    default: return 'unknown'
  }
}

export function mediaFailureText(locale: string, failure: MediaPlaybackFailure): string {
  const vi = locale.toLowerCase().startsWith('vi')
  switch (failure) {
    case 'unsupported':
      return vi ? 'Trình duyệt không hỗ trợ định dạng hoặc codec của tệp này. Hãy tải xuống để mở bằng ứng dụng khác.' : 'This browser does not support the container or codec. Download the file to open it in another player.'
    case 'decode':
      return vi ? 'Không giải mã được tệp. Tệp có thể bị lỗi hoặc sử dụng codec chưa được hỗ trợ.' : 'The file could not be decoded. It may be damaged or use an unsupported codec.'
    case 'network':
      return vi ? 'Kết nối đến bộ lưu trữ bị gián đoạn. Hãy thử lại.' : 'The connection to storage was interrupted. Try again.'
    default:
      return vi ? 'Không thể phát tệp này. Hãy thử lại hoặc tải xuống.' : 'This file could not be played. Retry or download it.'
  }
}
