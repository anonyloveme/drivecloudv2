/**
 * fileType — utility phân loại file theo mime/extension.
 * Trả về viewer type phù hợp.
 */

export type FileViewerType =
  | 'image'
  | 'video'
  | 'audio'
  | 'pdf'
  | 'epub'
  | 'cbz'
  | 'office'
  | 'text'
  | 'unsupported'

/** Phân loại file dựa trên mime_type và filename */
export function detectFileType(
  mimeType: string | null | undefined,
  filename: string,
): FileViewerType {
  const mime = (mimeType ?? '').toLowerCase()
  const ext = filename.split('.').pop()?.toLowerCase() ?? ''

  // Image
  if (mime.startsWith('image/')) return 'image'
  if (['jpg', 'jpeg', 'png', 'gif', 'webp', 'bmp', 'svg'].includes(ext)) return 'image'

  // Video
  if (mime.startsWith('video/')) return 'video'
  if (['mp4', 'webm', 'mkv', 'avi', 'mov', 'flv', 'wmv', 'm4v'].includes(ext)) return 'video'

  // Audio
  if (mime.startsWith('audio/')) return 'audio'
  if (['mp3', 'ogg', 'wav', 'flac', 'aac', 'm4a', 'wma'].includes(ext)) return 'audio'

  // PDF
  if (mime === 'application/pdf' || ext === 'pdf') return 'pdf'

  // EPUB
  if (ext === 'epub' || mime === 'application/epub+zip') return 'epub'

  // CBZ
  if (ext === 'cbz' || mime === 'application/x-cbz') return 'cbz'

  // Office
  if (
    ['docx', 'xlsx', 'pptx', 'doc', 'xls', 'ppt'].includes(ext) ||
    mime.includes('officedocument') ||
    mime.includes('msword') ||
    mime.includes('ms-excel') ||
    mime.includes('ms-powerpoint')
  )
    return 'office'

  // Text
  if (
    mime.startsWith('text/') ||
    ['txt', 'json', 'xml', 'csv', 'md', 'log', 'ini', 'cfg', 'yml', 'yaml'].includes(ext)
  )
    return 'text'

  return 'unsupported'
}

/** Kiểm tra file có thể preview được không */
export function isPreviewable(mimeType: string | null | undefined, filename: string): boolean {
  return detectFileType(mimeType, filename) !== 'unsupported'
}
