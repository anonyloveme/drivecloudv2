export type FileKind =
  | 'folder'
  | 'image'
  | 'video'
  | 'audio'
  | 'pdf'
  | 'epub'
  | 'comic'
  | 'archive'
  | 'code'
  | 'sheet'
  | 'doc'
  | 'text'
  | 'other'

const EXT_KINDS: Record<string, FileKind> = {
  jpg: 'image',
  jpeg: 'image',
  png: 'image',
  gif: 'image',
  webp: 'image',
  bmp: 'image',
  svg: 'image',
  avif: 'image',
  heic: 'image',
  mp4: 'video',
  webm: 'video',
  mkv: 'video',
  avi: 'video',
  mov: 'video',
  m4v: 'video',
  mp3: 'audio',
  ogg: 'audio',
  wav: 'audio',
  flac: 'audio',
  aac: 'audio',
  m4a: 'audio',
  pdf: 'pdf',
  epub: 'epub',
  cbz: 'comic',
  cbr: 'comic',
  zip: 'archive',
  rar: 'archive',
  '7z': 'archive',
  tar: 'archive',
  gz: 'archive',
  bz2: 'archive',
  xz: 'archive',
  doc: 'doc',
  docx: 'doc',
  rtf: 'doc',
  odt: 'doc',
  xls: 'sheet',
  xlsx: 'sheet',
  csv: 'sheet',
  ods: 'sheet',
  ppt: 'doc',
  pptx: 'doc',
  odt2: 'doc',
  js: 'code',
  ts: 'code',
  jsx: 'code',
  tsx: 'code',
  vue: 'code',
  go: 'code',
  py: 'code',
  rb: 'code',
  php: 'code',
  java: 'code',
  c: 'code',
  cpp: 'code',
  cs: 'code',
  rs: 'code',
  sh: 'code',
  json: 'code',
  xml: 'code',
  yml: 'code',
  yaml: 'code',
  html: 'code',
  css: 'code',
  txt: 'text',
  md: 'text',
  log: 'text',
  ini: 'text',
  cfg: 'text',
  srt: 'text',
  vtt: 'text',
  ass: 'text',
}

export function kindOf(
  mimeType: string | null | undefined,
  filename = '',
  isFolder = false,
): FileKind {
  if (isFolder) return 'folder'

  const mime = (mimeType ?? '').toLowerCase()
  if (mime.startsWith('image/')) return 'image'
  if (mime.startsWith('video/')) return 'video'
  if (mime.startsWith('audio/')) return 'audio'
  if (mime === 'application/pdf') return 'pdf'
  if (mime === 'application/epub+zip') return 'epub'
  if (mime.includes('zip')) return 'archive'

  const ext = filename.split('.').pop()?.toLowerCase() ?? ''
  return EXT_KINDS[ext] ?? 'other'
}
