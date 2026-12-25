// ZIP STORE format adapted from the user's original converter.
// Bounded preflight, UTF-8 filenames, CRC32, and no path traversal/duplicate paths.
import { ConversionError, MAX_FILE_BYTES, MAX_FOLDER_FILES, safeDownloadName } from './base64.ts'

export interface FolderEntry {
  name: string
  webkitRelativePath: string
  size: number
  lastModified: number
  arrayBuffer(): Promise<ArrayBuffer>
}
interface PlannedEntry {
  file: FolderEntry
  path: string
  pathBytes: Uint8Array<ArrayBuffer>
}
const table = Array.from({ length: 256 }, (_, n) => {
  let crc = n
  for (let k = 0; k < 8; k++) crc = crc & 1 ? 0xedb88320 ^ (crc >>> 1) : crc >>> 1
  return crc >>> 0
})
export function crc32(bytes: Uint8Array): number {
  let crc = 0xffffffff
  for (let i = 0; i < bytes.length; i++) crc = table[(crc ^ bytes[i]!) & 255]! ^ (crc >>> 8)
  return (crc ^ 0xffffffff) >>> 0
}
function dateFields(timestamp: number): [number, number] {
  const d = new Date(Number.isFinite(timestamp) ? timestamp : 0)
  const year = Math.min(2107, Math.max(1980, d.getFullYear()))
  return [
    (d.getHours() << 11) | (d.getMinutes() << 5) | (d.getSeconds() >>> 1),
    ((year - 1980) << 9) | ((d.getMonth() + 1) << 5) | d.getDate(),
  ]
}
function validSegment(segment: string): boolean {
  return Boolean(
    segment &&
    segment !== '.' &&
    segment !== '..' &&
    segment.length <= 255 &&
    !/[<>:"\\|?*\p{Cc}\p{Bidi_Control}]/u.test(segment) &&
    !/[. ]$/.test(segment) &&
    !/^(?:con|prn|aux|nul|com[1-9¹²³]|lpt[1-9¹²³])(?:\.|$)/i.test(segment),
  )
}
export function planFolder(files: readonly FolderEntry[]) {
  if (!files.length) throw new ConversionError('invalidFolder')
  if (files.length > MAX_FOLDER_FILES) throw new ConversionError('tooManyFiles')
  const encoder = new TextEncoder(),
    seen = new Set<string>(),
    directories = new Set<string>()
  const entries: PlannedEntry[] = []
  let size = 22,
    root = ''
  for (const file of files) {
    const path = file.webkitRelativePath
    const segments = path.split('/')
    if (segments.length < 2 || segments.some((segment) => !validSegment(segment)))
      throw new ConversionError('invalidFolder')
    if (!root) root = segments[0]!
    if (root !== segments[0]) throw new ConversionError('invalidFolder')
    const key = path.normalize('NFC').toLowerCase()
    if (seen.has(key) || directories.has(key)) throw new ConversionError('invalidFolder')
    for (let i = 1; i < segments.length; i++) {
      const prefix = segments.slice(0, i).join('/').normalize('NFC').toLowerCase()
      if (seen.has(prefix)) throw new ConversionError('invalidFolder')
      directories.add(prefix)
    }
    seen.add(key)
    const pathBytes = encoder.encode(path)
    if (pathBytes.length > 65535 || !Number.isSafeInteger(file.size) || file.size < 0)
      throw new ConversionError('invalidFolder')
    size += 76 + 2 * pathBytes.length + file.size // local 30, central 46
    if (size > MAX_FILE_BYTES) throw new ConversionError('fileTooLarge')
    entries.push({ file, path, pathBytes })
  }
  return { entries, name: safeDownloadName(root + '.zip', 'folder.zip'), size }
}

export async function storedZip(
  files: readonly FolderEntry[],
  cancelled: () => boolean = () => false,
) {
  const plan = planFolder(files)
  const out = new Uint8Array(plan.size)
  const view = new DataView(out.buffer)
  let local = 0
  const centerStart = plan.entries.reduce((n, e) => n + 30 + e.pathBytes.length + e.file.size, 0)
  let center = centerStart
  const u16 = (at: number, n: number) => view.setUint16(at, n, true)
  const u32 = (at: number, n: number) => view.setUint32(at, n, true)
  for (const { file, pathBytes } of plan.entries) {
    if (cancelled()) throw new ConversionError('readFailed')
    const bytes = new Uint8Array(await file.arrayBuffer())
    if (cancelled() || bytes.length !== file.size) throw new ConversionError('readFailed')
    const [time, date] = dateFields(file.lastModified)
    const crc = crc32(bytes),
      length = bytes.length,
      nameLength = pathBytes.length
    u32(local, 0x04034b50)
    u16(local + 4, 20)
    u16(local + 6, 0x0800)
    u16(local + 10, time)
    u16(local + 12, date)
    u32(local + 14, crc)
    u32(local + 18, length)
    u32(local + 22, length)
    u16(local + 26, nameLength)
    out.set(pathBytes, local + 30)
    out.set(bytes, local + 30 + nameLength)
    u32(center, 0x02014b50)
    u16(center + 4, 20)
    u16(center + 6, 20)
    u16(center + 8, 0x0800)
    u16(center + 12, time)
    u16(center + 14, date)
    u32(center + 16, crc)
    u32(center + 20, length)
    u32(center + 24, length)
    u16(center + 28, nameLength)
    u32(center + 42, local)
    out.set(pathBytes, center + 46)
    local += 30 + nameLength + length
    center += 46 + nameLength
  }
  u32(center, 0x06054b50)
  u16(center + 8, plan.entries.length)
  u16(center + 10, plan.entries.length)
  u32(center + 12, center - centerStart)
  u32(center + 16, centerStart)
  return { bytes: out, name: plan.name, mime: 'application/zip' }
}
