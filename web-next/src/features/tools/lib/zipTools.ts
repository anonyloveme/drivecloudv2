import { crc32 } from './storedZip.ts'

const MiB = 1024 * 1024
export const ZIP_LIMITS = { archive: 52 * MiB, file: 32 * MiB, total: 48 * MiB, count: 512, ratio: 200, depth: 20, path: 512 }
export type ZipProblem = 'format' | 'encrypted' | 'method' | 'path' | 'duplicate' | 'limit' | 'integrity' | 'empty' | 'codec' | 'read'
export class ZipError extends Error {
  code: ZipProblem
  constructor(code: ZipProblem) { super(code); this.code = code }
}
const fail = (code: ZipProblem): never => { throw new ZipError(code) }
const enc = new TextEncoder()
const utf = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true })
export interface ZipEntry { path: string; directory: boolean; size: number; packed: number; method: number; crc: number; offset: number }
export interface ZipSource { path: string; file: Blob; lastModified?: number }
type Progress = (done: number, total: number) => void

// Never pass an unvalidated filename to the browser or storage provider.
export function safeZipPath(s: string, directory = false): string {
  if (typeof s !== 'string' || !s || enc.encode(s).length > ZIP_LIMITS.path) fail('path')
  const body = directory && s.endsWith('/') ? s.slice(0, -1) : s
  const parts = body.split('/')
  if (parts.length > ZIP_LIMITS.depth) fail('path')
  for (const p of parts) {
    if (!p || p === '.' || p === '..' || /[. ]$/.test(p) || /[<>:"\\|?*\p{Cc}\p{Cf}\p{Surrogate}]/u.test(p) ||
        enc.encode(p).length > 255 || /^(?:con|prn|aux|nul|conin\$|conout\$|(?:com|lpt)[1-9¹²³])(?:\.|$)/i.test(p)) fail('path')
  }
  return body.normalize('NFC')
}
function registry() {
  const names = new Map<string, { path: string; dir: boolean; explicit: boolean }>()
  return (path: string, dir: boolean) => {
    let prefix = ''
    const segments = path.split('/')
    for (const [i, seg] of segments.entries()) {
      prefix += (i ? '/' : '') + seg
      const end = i === segments.length - 1, wantDir = !end || dir
      const key = prefix.toLowerCase(), record = names.get(key)
      if (record && (record.path !== prefix || record.dir !== wantDir || (end && record.explicit))) fail('duplicate')
      names.set(key, { path: prefix, dir: wantDir, explicit: !!record?.explicit || end })
    }
  }
}
export function checkSizes(size: number, packed: number, total: number) {
  if (![size, packed, total].every(x => Number.isSafeInteger(x) && x >= 0) ||
      size > ZIP_LIMITS.file || packed > ZIP_LIMITS.archive || total > ZIP_LIMITS.total ||
      (size > 0 && (!packed || size > packed * ZIP_LIMITS.ratio))) fail('limit')
}
const view = (bytes: Uint8Array) => new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength)
function fieldReader(a: Uint8Array) {
  const d = view(a)
  const range = (at: number, len: number) => { if (at < 0 || len < 0 || at + len > a.length) fail('format') }
  const u16 = (p: number) => { range(p, 2); return d.getUint16(p, true) }
  const u32 = (p: number) => { range(p, 4); return d.getUint32(p, true) }
  function extra(offset: number, length: number, rawName: Uint8Array) {
    range(offset, length)
    const end = offset + length
    while (offset < end) {
      if (offset + 4 > end) fail('format')
      const type = u16(offset), len = u16(offset + 2)
      if (type === 1 || type === 0x000d || type === 0x756e) fail('method')
      if (type === 0x7075) {
        // Common writers repeat the UTF-8 name as an Info-ZIP field.
        // Permit exact duplicates only: never accept an alternate filesystem path.
        if (len !== 5 + rawName.length || offset + 4 + len > end ||
            a[offset + 4] !== 1 || u32(offset + 5) !== crc32(rawName) ||
            !rawName.every((b, i) => b === a[offset + 9 + i])) fail('method')
      }
      if (type === 0x9901 || type === 0x0017) fail('encrypted')
      offset += 4 + len
      if (offset > end) fail('format')
    }
  }
  return { range, u16, u32, extra }
}
function entryName(bytes: Uint8Array, flags: number) {
  if (!(flags & 0x800) && bytes.some(c => c >= 128)) fail('method') // no lossy legacy-codepage guesses
  try { return utf.decode(bytes) } catch { return fail('path') }
}

export function checkEntryPolicy(flags: number, method: number, attrs: number, dir: boolean) {
  if (flags & 0x2041 || method === 99) fail('encrypted')
  if (flags & ~0x080e || (method !== 0 && method !== 8)) fail('method')
  const kind = (attrs >>> 16) & 0xf000
  if ((kind && kind !== (dir ? 0x4000 : 0x8000)) || (attrs & 0x400) || ((attrs & 0x10) && !dir)) fail('method')
}

export function inspectZip(a: Uint8Array): ZipEntry[] {
  if (a.length > ZIP_LIMITS.archive) fail('limit')
  if (a.length < 22) fail('format')
  const { u16, u32, range, extra } = fieldReader(a)
  let end = -1
  for (let i = a.length - 22, min = Math.max(0, i - 65535); i >= min; i--) {
    if (u32(i) === 0x06054b50 && i + 22 + u16(i + 20) === a.length) { end = i; break }
  }
  if (end < 0) fail('format')
  const count = u16(end + 10), start = u32(end + 16)
  if (u16(end + 4) || u16(end + 6) || u16(end + 8) !== count) fail('method')
  if (count > ZIP_LIMITS.count) fail('limit')
  if (start + u32(end + 12) !== end) fail('format')
  const reg = registry(), list: ZipEntry[] = [], spans: [number, number][] = []
  let at = start, total = 0
  for (let i = 0; i < count; i++) {
    range(at, 46)
    if (at + 46 > end || u32(at) !== 0x02014b50) fail('format')
    const flags = u16(at + 8), method = u16(at + 10), crc = u32(at + 16)
    if (u16(at + 34) !== 0) fail('method')
    const packed = u32(at + 20), size = u32(at + 24), nl = u16(at + 28), xl = u16(at + 30), cl = u16(at + 32)
    if (!nl || nl > ZIP_LIMITS.path || at + 46 + nl + xl + cl > end) fail('format')
    const rawName = a.subarray(at + 46, at + 46 + nl), name = entryName(rawName, flags)
    const dir = name.endsWith('/')
    checkEntryPolicy(flags, method, u32(at + 38), dir)
    const path = safeZipPath(name, dir); reg(path, dir); total += size; checkSizes(size, packed, total)
    if ((dir && (size || crc)) || (method === 0 && size !== packed)) fail('format')
    extra(at + 46 + nl, xl, rawName)
    const local = u32(at + 42); range(local, 30)
    if (local + 30 > start || u32(local) !== 0x04034b50 || u16(local + 6) !== flags ||
        u16(local + 8) !== method || u16(local + 26) !== nl) fail('format')
    const lx = u16(local + 28), offset = local + 30 + nl + lx
    if (offset + packed > start || !rawName.every((v, p) => a[local + 30 + p] === v)) fail('format')
    extra(local + 30 + nl, lx, rawName)
    const lc = u32(local + 14), lp = u32(local + 18), ls = u32(local + 22)
    let after = offset + packed
    if (flags & 8) {
      if ((lc && lc !== crc) || (lp && lp !== packed) || (ls && ls !== size)) fail('format')
      let d = after
      if (u32(d) === 0x08074b50) d += 4
      if (d + 12 > start || u32(d) !== crc || u32(d + 4) !== packed || u32(d + 8) !== size) fail('format')
      after = d + 12
    } else if (lc !== crc || lp !== packed || ls !== size) fail('format')
    list.push({ path, directory: dir, size, packed, method, crc, offset }); spans.push([local, after]); at += 46 + nl + xl + cl
  }
  if (at !== end) fail('format')
  let previous = 0
  spans.sort((x, y) => x[0] - y[0])
  for (const [from, to] of spans) { if (from !== previous) fail('format'); previous = to }
  if (previous !== start) fail('format')
  return list
}
function exactBlob(a: Uint8Array<ArrayBuffer>) { return new Blob([a], {type: 'application/octet-stream'}) }
async function streamBytes(source: ReadableStream<Uint8Array>, cap: number) {
  const reader = source.getReader(), chunks: Uint8Array[] = []
  let length = 0
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      if (value.length > cap - length) { await reader.cancel().catch(() => {}); fail('limit') }
      length += value.length
      chunks.push(value)
    }
  } finally { reader.releaseLock() }
  const out = new Uint8Array(length)
  let p = 0
  for (const c of chunks) { out.set(c, p); p += c.length }
  return out
}
export async function extractOne(a: Uint8Array<ArrayBuffer>, path: string): Promise<Uint8Array<ArrayBuffer>> {
  const entry = inspectZip(a).find(e => e.path === path && !e.directory)
  if (!entry) return fail('format')
  const packed = a.subarray(entry.offset, entry.offset + entry.packed)
  let bytes: Uint8Array<ArrayBuffer>
  if (!entry.method) bytes = packed.slice()
  else {
    let codec: DecompressionStream
    try { codec = new DecompressionStream('deflate-raw') } catch { return fail('codec') }
    try { bytes = await streamBytes(exactBlob(packed).stream().pipeThrough(codec), entry.size) }
    catch (e) { if (e instanceof ZipError) throw e; return fail('integrity') }
  }
  if (bytes.length !== entry.size || crc32(bytes) !== entry.crc) fail('integrity')
  return bytes
}

function dateFields(ms: number) {
  const d = new Date(Number.isFinite(ms) ? ms : 0), y = Math.min(2107, Math.max(1980, d.getFullYear()))
  return [(d.getHours() << 11) | (d.getMinutes() << 5) | (d.getSeconds() >>> 1), ((y - 1980) << 9) | ((d.getMonth() + 1) << 5) | d.getDate()] as const
}
function header(len: number) {
  const bytes = new Uint8Array(len), d = view(bytes)
  return { bytes, w16: (p: number, n: number) => d.setUint16(p, n, true), w32: (p: number, n: number) => d.setUint32(p, n, true) }
}
export function planZip(sources: readonly ZipSource[]) {
  if (!sources.length) fail('empty')
  if (sources.length > ZIP_LIMITS.count) fail('limit')
  const reg = registry()
  let total = 0
  return sources.map(s => {
    const path = safeZipPath(s.path); reg(path, false)
    total += s.file.size; checkSizes(s.file.size, s.file.size, total)
    return { ...s, path }
  })
}
export async function createZip(files: readonly ZipSource[], compress = true, progress: Progress = () => {}) {
  const plan = planZip(files), chunks: BlobPart[] = [], central: BlobPart[] = []
  let start = 0, centerSize = 0, count = 0
  for (const entry of plan) {
    const { file, path } = entry, name = enc.encode(path)
    const data = new Uint8Array(await file.arrayBuffer())
    if (data.length !== file.size) fail('read')
    let method = 0, payload = data
    if (compress && data.length) {
      let codec: CompressionStream
      try { codec = new CompressionStream('deflate-raw') } catch { return fail('codec') }
      const deflated = await streamBytes(exactBlob(data).stream().pipeThrough(codec), data.length + 65536)
      // Readers enforce a maximum expansion ratio; use STORE when DEFLATE would exceed it.
      if (deflated.length < data.length && deflated.length * ZIP_LIMITS.ratio >= data.length) { method = 8; payload = deflated }
    }
    const crc = crc32(data), [t, date] = dateFields(entry.lastModified ?? 0)
    const loc = header(30), cen = header(46)
    loc.w32(0, 0x04034b50); loc.w16(4, 20); loc.w16(6, 0x800); loc.w16(8, method); loc.w16(10, t); loc.w16(12, date)
    loc.w32(14, crc); loc.w32(18, payload.length); loc.w32(22, data.length); loc.w16(26, name.length)
    cen.w32(0, 0x02014b50); cen.w16(4, 20); cen.w16(6, 20); cen.w16(8, 0x800); cen.w16(10, method); cen.w16(12, t); cen.w16(14, date)
    cen.w32(16, crc); cen.w32(20, payload.length); cen.w32(24, data.length); cen.w16(28, name.length); cen.w32(42, start)
    chunks.push(loc.bytes, name, payload); central.push(cen.bytes, name)
    start += 30 + name.length + payload.length; centerSize += 46 + name.length
    progress(++count, plan.length)
  }
  const end = header(22)
  end.w32(0, 0x06054b50); end.w16(8, count); end.w16(10, count); end.w32(12, centerSize); end.w32(16, start)
  if (start + centerSize + 22 > ZIP_LIMITS.archive) fail('limit')
  return new Blob([...chunks, ...central, end.bytes], { type: 'application/zip' })
}
