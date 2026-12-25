// Compatible with the user's img-base64 .b64 package; no network APIs or storage.
export const MAX_FILE_BYTES = 10 * 1024 * 1024
export const MAX_CODE_CHARS = 4 * Math.ceil(MAX_FILE_BYTES / 3)
export const MAX_INPUT_CHARS = MAX_CODE_CHARS + 512 * 1024
export const PREVIEW_CHARS = 8192
export const MAX_FOLDER_FILES = 1000
export type OutputFormat = 'packet' | 'dataurl' | 'raw'
export type ErrorCode =
  | 'fileTooLarge'
  | 'inputTooLarge'
  | 'invalidBase64'
  | 'badPackage'
  | 'sizeMismatch'
  | 'hashMismatch'
  | 'hashUnavailable'
  | 'invalidFolder'
  | 'tooManyFiles'
  | 'readFailed'
export class ConversionError extends Error {
  readonly code: ErrorCode
  constructor(code: ErrorCode) {
    super(code)
    this.code = code
    this.name = 'ConversionError'
  }
}

const ALPHABET = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/'
const OCTET = 'application/octet-stream'
const START = '-----FILE-BASE64-----'
const DATA = '-----DATA-----'
const END = '-----END FILE-BASE64-----'
const ASCII_WHITESPACE = /[\t\n\f\r ]/g
const MIME = /^[a-z0-9!#$&^_.+-]{1,127}\/[a-z0-9!#$&^_.+-]{1,127}$/i

export function safeMime(mime: string): string {
  return MIME.test(mime) ? mime.toLowerCase() : OCTET
}
export function safeDownloadName(name: string, fallback = 'restored.bin'): string {
  // Keep normal Unicode names; remove separators, Windows-invalid names and control/bidi characters.
  const cleaned = Array.from(
    name.normalize('NFC').replace(/[<>:"/\\|?*\p{Cc}\p{Bidi_Control}]/gu, '_'),
  )
    .slice(0, 180)
    .join('')
    .trim()
    .replace(/[. ]+$/, '')
  if (!cleaned || cleaned === '.' || cleaned === '..') return fallback
  if (/^(?:con|prn|aux|nul|com[1-9¹²³]|lpt[1-9¹²³])(?:\.|$)/i.test(cleaned)) return '_' + cleaned
  return cleaned
}

export function encodeChunks(chunks: Iterable<Uint8Array>): string {
  const outputs: string[] = []
  const block = 24 * 1024 // divisible by 3; padding appears ONLY after the final carry
  let carry = new Uint8Array(0)
  let total = 0
  for (const chunk of chunks) {
    total += chunk.byteLength
    if (total > MAX_FILE_BYTES) throw new ConversionError('fileTooLarge')
    let off = 0
    if (carry.length) {
      const need = 3 - carry.length
      if (chunk.length < need) {
        const next = new Uint8Array(carry.length + chunk.length)
        next.set(carry)
        next.set(chunk, carry.length)
        carry = next
        continue
      }
      const triple = new Uint8Array(3)
      triple.set(carry)
      triple.set(chunk.subarray(0, need), carry.length)
      outputs.push(btoa(String.fromCharCode(...triple)))
      carry = new Uint8Array(0)
      off = need
    }
    const end = chunk.length - ((chunk.length - off) % 3)
    for (; off < end; off += block) {
      outputs.push(btoa(String.fromCharCode(...chunk.subarray(off, Math.min(end, off + block)))))
    }
    carry = chunk.slice(end)
  }
  if (carry.length) outputs.push(btoa(String.fromCharCode(...carry)))
  return outputs.join('')
}

export function decodeBase64(input: string): Uint8Array<ArrayBuffer> {
  if (input.length > MAX_INPUT_CHARS) throw new ConversionError('inputTooLarge')
  let code = input.replace(ASCII_WHITESPACE, '')
  if (code.length > MAX_CODE_CHARS) throw new ConversionError('fileTooLarge')
  const firstPad = code.indexOf('=')
  if (/[^A-Za-z0-9+/=]/.test(code)) throw new ConversionError('invalidBase64')
  if (firstPad >= 0) {
    const count = code.length - firstPad
    if (code.length % 4 !== 0 || count > 2 || !/^={1,2}$/.test(code.slice(firstPad)))
      throw new ConversionError('invalidBase64')
  } else {
    if (code.length % 4 === 1) throw new ConversionError('invalidBase64')
    if (code.length % 4 !== 0) code += '='.repeat(4 - (code.length % 4))
  }
  const padding = code.endsWith('==') ? 2 : code.endsWith('=') ? 1 : 0
  if (
    padding &&
    (ALPHABET.indexOf(code[code.length - padding - 1] ?? '') & (padding === 2 ? 15 : 3)) !== 0
  )
    throw new ConversionError('invalidBase64')
  const size = (code.length / 4) * 3 - padding
  if (size > MAX_FILE_BYTES) throw new ConversionError('fileTooLarge')
  let binary: string
  try {
    binary = atob(code)
  } catch {
    throw new ConversionError('invalidBase64')
  }
  const decoded = new Uint8Array(size)
  for (let i = 0; i < binary.length; i++) decoded[i] = binary.charCodeAt(i)
  return decoded
}

export async function digestSHA256(bytes: Uint8Array<ArrayBuffer>): Promise<string> {
  // WebCrypto is available on HTTPS and loopback; never send data to a hashing service.
  if (!globalThis.crypto?.subtle) throw new ConversionError('hashUnavailable')
  const hash = new Uint8Array(await globalThis.crypto.subtle.digest('SHA-256', bytes))
  return Array.from(hash, (value) => value.toString(16).padStart(2, '0')).join('')
}

export interface EncodedDocument {
  name: string
  mime: string
  size: number
  sha256: string
  code: string
}
export interface DecodedDocument {
  name: string
  mime: string
  size: number
  sha256: string
  bytes: Uint8Array<ArrayBuffer>
  format: OutputFormat
  verified: boolean
}

export async function encodeDocument(
  bytes: Uint8Array<ArrayBuffer>,
  name: string,
  mime: string,
): Promise<EncodedDocument> {
  if (bytes.byteLength > MAX_FILE_BYTES) throw new ConversionError('fileTooLarge')
  return {
    name: safeDownloadName(name, 'file.bin'),
    mime: safeMime(mime),
    size: bytes.byteLength,
    sha256: await digestSHA256(bytes),
    code: encodeChunks([bytes]),
  }
}
export function renderDocument(doc: EncodedDocument, format: OutputFormat): string {
  if (format === 'raw') return doc.code
  if (format === 'dataurl') return 'data:' + doc.mime + ';base64,' + doc.code
  return [
    START,
    'name: ' + doc.name,
    'type: ' + doc.mime,
    'size: ' + doc.size,
    'sha256: ' + doc.sha256,
    DATA,
    doc.code,
    END,
  ].join('\n')
}

function inferExtension(mime: string, bytes: Uint8Array): string {
  const ext: Record<string, string> = {
    'image/png': 'png',
    'image/jpeg': 'jpg',
    'image/gif': 'gif',
    'image/webp': 'webp',
    'application/pdf': 'pdf',
    'application/zip': 'zip',
    'video/mp4': 'mp4',
    'audio/mpeg': 'mp3',
    'text/plain': 'txt',
  }
  if (ext[mime]) return ext[mime]!
  const h = Array.from(bytes.subarray(0, 12), (b) => b.toString(16).padStart(2, '0')).join('')
  if (h.startsWith('89504e47')) return 'png'
  if (h.startsWith('ffd8ff')) return 'jpg'
  if (h.startsWith('47494638')) return 'gif'
  if (h.startsWith('25504446')) return 'pdf'
  if (h.startsWith('504b0304') || h.startsWith('504b0506')) return 'zip'
  if (h.slice(8, 16) === '66747970') return 'mp4'
  if (h.startsWith('52494646') && h.slice(16, 24) === '57454250') return 'webp'
  return 'bin'
}

export async function decodeDocument(input: string): Promise<DecodedDocument> {
  if (input.length > MAX_INPUT_CHARS) throw new ConversionError('inputTooLarge')
  const raw = input.trim()
  let code = raw,
    mime = OCTET,
    name = '',
    expectedHash = '',
    expectedSize: number | undefined
  let format: OutputFormat = 'raw'
  if (raw.startsWith(START)) {
    format = 'packet'
    // Strict ordered metadata (legacy .b64 format) and end marker; tolerate LF/CRLF only.
    const headerEnd = raw.indexOf('\n' + DATA)
    if (headerEnd < 0 || headerEnd > 2048) throw new ConversionError('badPackage')
    const header = raw.slice(0, headerEnd).replace(/\r/g, '').split('\n')
    if (
      header.length !== 5 ||
      header[0] !== START ||
      !header[1]?.startsWith('name: ') ||
      !header[2]?.startsWith('type: ') ||
      !header[3]?.startsWith('size: ') ||
      !header[4]?.startsWith('sha256: ')
    )
      throw new ConversionError('badPackage')
    name = header[1].slice(6)
    const type = header[2].slice(6)
    const size = header[3].slice(6)
    expectedHash = header[4].slice(8).toLowerCase()
    if (
      !name ||
      !MIME.test(type) ||
      !/^(0|[1-9][0-9]*)$/.test(size) ||
      !/^[0-9a-f]{64}$/.test(expectedHash)
    )
      throw new ConversionError('badPackage')
    expectedSize = Number(size)
    if (!Number.isSafeInteger(expectedSize) || expectedSize > MAX_FILE_BYTES)
      throw new ConversionError('fileTooLarge')
    mime = safeMime(type)
    let start = headerEnd + 1 + DATA.length
    if (raw.slice(start, start + 2) === '\r\n') start += 2
    else if (raw[start] === '\n') start++
    else throw new ConversionError('badPackage')
    const finish = raw.length - END.length
    if (!raw.endsWith(END) || raw[finish - 1] !== '\n' || finish <= start)
      throw new ConversionError('badPackage')
    code = raw.slice(start, finish - 1)
  } else if (/^data:/i.test(raw)) {
    format = 'dataurl'
    const comma = raw.indexOf(',')
    if (comma < 0 || comma > 512) throw new ConversionError('invalidBase64')
    const header = raw.slice(5, comma)
    const m = /^([^;]*)(?:;charset=[a-z0-9._-]{1,64})?;base64$/i.exec(header)
    if (!m || (m[1] && !MIME.test(m[1]))) throw new ConversionError('invalidBase64')
    mime = safeMime(m[1] || OCTET)
    code = raw.slice(comma + 1)
  }
  const bytes = decodeBase64(code)
  if (expectedSize !== undefined && bytes.byteLength !== expectedSize)
    throw new ConversionError('sizeMismatch')
  const sha256 = await digestSHA256(bytes)
  if (expectedHash && sha256 !== expectedHash) throw new ConversionError('hashMismatch')
  return {
    name: safeDownloadName(name || 'restored.' + inferExtension(mime, bytes)),
    mime,
    size: bytes.byteLength,
    sha256,
    bytes,
    format,
    verified: Boolean(expectedHash),
  }
}
